// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/directory"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/response"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/reviewreport"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/auth"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/emailer"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/grant"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

// riskAssignerRole is the role that may complete a register's quarterly review.
// This feature is limited to one NAMED role rather than to a privilege several
// roles share (RISK_UPDATE and RISK_ASSESS are also held by the Compliance
// Admin, who must not be able to complete a review on an assigner's behalf), so
// it asks about the role — which is what grant.Set.HasRole is documented for.
const riskAssignerRole = "grc-platform-risk-assigner"

// reviewEvent labels this email in the recipient-resolution log lines.
const reviewEvent emailer.RiskEvent = "REVIEW_COMPLETED"

// reviewNow is the clock, replaceable in tests.
var reviewNow = func() time.Time { return time.Now().UTC() }

// reviewReleaseTimeout bounds the release of a claim after a failed send. The
// request context may already be cancelled by then (the client gave up), and
// leaving the claim behind would strand the quarter as completed with no email.
const reviewReleaseTimeout = 15 * time.Second

// reviewWriteTimeout replaces the server-wide write deadline for the completion
// route: the email send (up to 60s) plus time to write the response.
const reviewWriteTimeout = 90 * time.Second

// reviewReportMaxRows caps the report. The attachment travels as a JSON array of
// integers — roughly three times the file's size — through a service with a 10s
// client timeout, so an unbounded report would fail unpredictably instead of
// clearly.
const reviewReportMaxRows = 2000

// ---- response shapes --------------------------------------------------------

type reviewQuarterResponse struct {
	Year            int        `json:"year"`
	Quarter         string     `json:"quarter"`
	State           string     `json:"state"`
	ReassessedCount int        `json:"reassessed_count"`
	CompleteBy      string     `json:"complete_by"`
	CompletedBy     string     `json:"completed_by,omitempty"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
}

type reviewRegisterResponse struct {
	RegisterID   int                     `json:"register_id"`
	RegisterName string                  `json:"register_name"`
	Quarters     []reviewQuarterResponse `json:"quarters"`
}

type reviewStatusResponse struct {
	Registers []reviewRegisterResponse `json:"registers"`
}

type reviewPreviewResponse struct {
	ReassessedCount int `json:"reassessed_count"`
	RecipientCount  int `json:"recipient_count"`
	// EmailEnabled is false when email notifications are switched off. The review
	// is an email, so it cannot be completed then; the dialog says so up front.
	EmailEnabled bool `json:"email_enabled"`
}

type reviewCompleteResponse struct {
	RegisterID      int       `json:"register_id"`
	Year            int       `json:"year"`
	Quarter         string    `json:"quarter"`
	ReassessedCount int       `json:"reassessed_count"`
	RecipientCount  int       `json:"recipient_count"`
	CompletedAt     time.Time `json:"completed_at"`
}

// ---- guards -----------------------------------------------------------------

// reviewEnabled answers 404 when the feature is switched off, so a disabled
// environment looks like the route does not exist.
func (d *Deps) reviewEnabled(w http.ResponseWriter) bool {
	if !d.ReviewCompletionEnabled || d.Review == nil {
		response.WriteError(w, http.StatusNotFound, "not found")
		return false
	}
	return true
}

// requireReviewAssigner allows only a Risk Assigner OF THIS REGISTER: a global
// holder of the role, or an assigner of another register, is refused. Local dev
// (no privilege store) allows everything, like every other check.
func (d *Deps) requireReviewAssigner(w http.ResponseWriter, r *http.Request, registerID int) (string, bool) {
	by, ok := requireCallerUUID(w, r)
	if !ok {
		return "", false
	}
	if auth.AllowAll(r.Context()) {
		return by, true
	}
	if !grant.FromContext(r.Context()).HasRoleIn(riskAssignerRole, registerID) {
		response.WriteError(w, http.StatusForbidden, "only a Risk Assigner of this register may complete its quarterly review")
		return "", false
	}
	return by, true
}

// parseReviewTarget reads {registerId}, {year} and {quarter} from the path.
func parseReviewTarget(w http.ResponseWriter, r *http.Request) (int, model.ReviewQuarter, bool) {
	registerID, err := strconv.Atoi(r.PathValue("registerId"))
	if err != nil || registerID <= 0 {
		response.WriteError(w, http.StatusBadRequest, "invalid register id")
		return 0, model.ReviewQuarter{}, false
	}
	year, err := strconv.Atoi(r.PathValue("year"))
	if err != nil {
		response.WriteError(w, http.StatusBadRequest, "invalid year")
		return 0, model.ReviewQuarter{}, false
	}
	q, err := model.ParseReviewQuarter(year, r.PathValue("quarter"))
	if err != nil {
		response.WriteError(w, http.StatusBadRequest, err.Error())
		return 0, model.ReviewQuarter{}, false
	}
	return registerID, q, true
}

// ---- GET /api/v1/risks/quarterly-reviews ------------------------------------

// handleReviewStatus returns, for every register the caller is a Risk Assigner
// of, that register's review state for the current and previous quarter. The
// register comes from the caller's grants, so the page needs no register
// selection; a caller who is no register's assigner gets an empty list, and the
// button simply is not drawn.
func (d *Deps) handleReviewStatus(w http.ResponseWriter, r *http.Request) {
	if !d.reviewEnabled(w) {
		return
	}
	if _, ok := requireCallerUUID(w, r); !ok {
		return
	}
	ctx := r.Context()
	now := reviewNow()

	out := reviewStatusResponse{Registers: []reviewRegisterResponse{}}
	seen := map[int]bool{}
	for _, g := range grant.FromContext(ctx).ScopedGrantsForRole(riskAssignerRole) {
		if g.ScopeType != grant.ScopeRiskTeam || seen[g.ScopeID] {
			continue
		}
		seen[g.ScopeID] = true

		quarters, err := d.Review.Status(ctx, g.ScopeID, now)
		if err != nil {
			response.MapServiceError(ctx, w, err, response.ErrMsgInternal)
			return
		}
		out.Registers = append(out.Registers, d.reviewRegisterResponse(ctx, g.ScopeID, g.ScopeName, quarters))
	}
	sort.Slice(out.Registers, func(i, j int) bool { return out.Registers[i].RegisterName < out.Registers[j].RegisterName })
	response.WriteJSONValue(w, http.StatusOK, out)
}

func (d *Deps) reviewRegisterResponse(ctx context.Context, registerID int, name string, quarters []model.ReviewQuarterStatus) reviewRegisterResponse {
	resp := reviewRegisterResponse{RegisterID: registerID, RegisterName: name, Quarters: make([]reviewQuarterResponse, 0, len(quarters))}
	for _, q := range quarters {
		item := reviewQuarterResponse{
			Year: q.Year, Quarter: q.Quarter, State: q.State,
			ReassessedCount: q.ReassessedCount, CompleteBy: q.CompleteBy,
		}
		if q.Completion != nil {
			item.CompletedBy = d.reviewPersonName(ctx, q.Completion.CreatedBy)
			at := q.Completion.CreatedAt
			item.CompletedAt = &at
		}
		resp.Quarters = append(resp.Quarters, item)
	}
	return resp
}

// reviewPrecondition is the check shared by the preview and the completion: the
// quarter's window must be open and the report small enough to send. It returns
// the refusal message, or "" when the review may proceed. The preview runs it so
// the dialog says so up front, instead of letting the user confirm into a 422.
func reviewPrecondition(q model.ReviewQuarter, now time.Time, reassessed int) string {
	if !q.WindowOpenAt(now) {
		return fmt.Sprintf("the %s review cannot be completed now; it can be completed from the start of the quarter until %s", q, q.LastCompletionDate())
	}
	if reassessed > reviewReportMaxRows {
		return fmt.Sprintf("%d risks were reassessed in %s, which is more than the %d a review email can carry; contact the platform team", reassessed, q, reviewReportMaxRows)
	}
	return ""
}

// ---- GET .../{registerId}/{year}/{quarter}/preview --------------------------

// handleReviewPreview tells the confirmation dialog how many risks the report
// will hold and how many people will be emailed, so the assigner sees what a
// click does before making it. It resolves recipients exactly as the send does.
func (d *Deps) handleReviewPreview(w http.ResponseWriter, r *http.Request) {
	if !d.reviewEnabled(w) {
		return
	}
	registerID, q, ok := parseReviewTarget(w, r)
	if !ok {
		return
	}
	if _, ok := d.requireReviewAssigner(w, r, registerID); !ok {
		return
	}
	ctx := r.Context()
	if msg := reviewPrecondition(q, reviewNow(), 0); msg != "" {
		response.WriteError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	rows, err := d.Review.Reassessed(ctx, registerID, q)
	if err != nil {
		response.MapServiceError(ctx, w, err, response.ErrMsgInternal)
		return
	}
	if msg := reviewPrecondition(q, reviewNow(), len(rows)); msg != "" {
		response.WriteError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	recipients, err := d.reviewRecipientEmails(ctx, registerID, rows)
	if err != nil {
		response.MapServiceError(ctx, w, err, response.ErrMsgInternal)
		return
	}
	response.WriteJSONValue(w, http.StatusOK, reviewPreviewResponse{
		ReassessedCount: len(rows),
		RecipientCount:  len(recipients),
		EmailEnabled:    d.Email.Enabled(),
	})
}

// ---- POST .../{registerId}/{year}/{quarter}/complete ------------------------

// handleCompleteReview completes a register's quarterly review: it reports the
// risks reassessed in the quarter and emails that report, as an Excel file, to
// the register's Risk Assigners, Risk Owners, Management Approvers and
// Compliance Admins.
//
// One confirmed click is final — the completion row is the lock, so a second
// click (the same assigner, or another) is refused with 409 and no second
// email. Everything that can fail cheaply is done BEFORE the claim (the data,
// the recipients, the workbook), so the claim is taken only when the send is the
// next and last step, and a failed send gives the claim back.
func (d *Deps) handleCompleteReview(w http.ResponseWriter, r *http.Request) {
	if !d.reviewEnabled(w) {
		return
	}
	registerID, q, ok := parseReviewTarget(w, r)
	if !ok {
		return
	}
	by, ok := d.requireReviewAssigner(w, r, registerID)
	if !ok {
		return
	}
	ctx := r.Context()
	now := reviewNow()

	// The review IS the email. With notifications switched off nothing can be
	// sent, and recording a completion anyway would lock the quarter — final, no
	// resend — with nobody told. So refuse, before anything is read or claimed.
	if !d.Email.Enabled() {
		response.WriteError(w, http.StatusServiceUnavailable,
			"email notifications are switched off, so the review cannot be sent; nothing was recorded")
		return
	}

	if msg := reviewPrecondition(q, now, 0); msg != "" {
		response.WriteError(w, http.StatusUnprocessableEntity, msg)
		return
	}

	rows, err := d.Review.Reassessed(ctx, registerID, q)
	if err != nil {
		response.MapServiceError(ctx, w, err, response.ErrMsgInternal)
		return
	}
	if len(rows) == 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, fmt.Sprintf("no risks were reassessed in %s, so there is nothing to report", q))
		return
	}
	if msg := reviewPrecondition(q, now, len(rows)); msg != "" {
		response.WriteError(w, http.StatusUnprocessableEntity, msg)
		return
	}

	// A failed Compliance Admin lookup stops here, before the claim: the claim is
	// final, so going on would leave those admins out of the email for good.
	recipients, err := d.reviewRecipientEmails(ctx, registerID, rows)
	if err != nil {
		response.MapServiceError(ctx, w, err, response.ErrMsgInternal)
		return
	}
	if len(recipients) == 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "there is nobody to email: none of the review's recipients has a deliverable address")
		return
	}

	registerName := d.reviewRegisterName(r, registerID)
	reportRows := d.reviewReportRows(ctx, rows)
	file, err := reviewreport.Build(q.Label()+" "+strconv.Itoa(q.Year)+" Risk Review", reportRows)
	if err != nil {
		slog.ErrorContext(ctx, "risk review: build report failed", "registerId", registerID, "quarter", q.String(), "err", err)
		response.WriteError(w, http.StatusInternalServerError, response.ErrMsgInternal)
		return
	}

	// The send can take up to the emailer's timeout, longer than the server-wide
	// 30s write deadline; without this the response would be lost after a send
	// that succeeded, and a retry would get a 409.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(reviewWriteTimeout))

	claimed, claimID, existing, err := d.Review.Claim(ctx, registerID, q, by, now)
	if err != nil {
		// The entity may have committed the claim and the ANSWER been lost (a
		// timeout, a reset). Without the claim id nothing can be released, and the
		// retry would be told "already completed" by the very user who clicked —
		// the quarter locked with nobody emailed. So look for a row this user just
		// made and give it back.
		//
		// A 4xx is a definite refusal: nothing was inserted, and any row found
		// belongs to another request. Only a transport error or a 5xx can hide a
		// commit, so only those look for one.
		var ae *apierror.Error
		if !errors.As(err, &ae) || ae.StatusCode >= http.StatusInternalServerError {
			d.releaseLostReviewClaim(ctx, registerID, q, by, reviewNow())
		}
		response.MapServiceError(ctx, w, err, response.ErrMsgInternal)
		return
	}
	if !claimed {
		msg := "the " + q.String() + " review for this register has already been completed"
		if existing != nil {
			msg += " by " + d.reviewPersonName(ctx, existing.CreatedBy) + " on " + existing.CreatedAt.UTC().Format("2 Jan 2006")
		}
		response.WriteError(w, http.StatusConflict, msg)
		return
	}

	info := emailer.RiskReviewInfo{
		Register:    registerName,
		Quarter:     q.String(),
		CompletedBy: d.reviewActorLabel(ctx, by),
		CompletedOn: now.Format("2 Jan 2006"),
		RiskCount:   len(rows),
		DetailURL:   d.FrontendBaseURL + "/risk/registers",
	}
	attachment := emailer.Attachment{
		Name:        fmt.Sprintf("risk-review-%s-%s-%d.xlsx", slugForFile(registerName), strings.ToLower(q.Label()), q.Year),
		ContentType: reviewreport.ContentType,
		Data:        file,
	}
	// The claim is taken, so the send must finish even if the browser goes away
	// (a closed tab cancels ctx). It has its own timeout.
	if err := d.Email.SendRiskReviewCompleted(context.WithoutCancel(ctx), recipients, info, attachment); err != nil {
		if errors.Is(err, emailer.ErrNoResponse) {
			// The email-service never answered, so it may well have sent the
			// email. Releasing would let a second click mail every recipient again,
			// so the completion is KEPT and the user told plainly.
			slog.ErrorContext(ctx, "risk review: no answer from the email-service; the email may or may not have been sent, claim KEPT to avoid a duplicate send",
				"claimId", claimID, "registerId", registerID, "quarter", q.String(), "recipients", len(recipients), "err", err)
			response.WriteError(w, http.StatusBadGateway,
				"the email service did not answer, so it is not known whether the review email was sent. The review has been recorded so recipients are not emailed twice; please check with a recipient before doing anything else")
			return
		}
		slog.ErrorContext(ctx, "risk review: send refused, releasing the claim",
			"registerId", registerID, "quarter", q.String(), "recipients", len(recipients), "err", err)
		d.releaseReviewClaim(claimID, registerID, q)
		response.WriteError(w, http.StatusBadGateway, "the review email could not be sent; nothing was recorded, so you can try again")
		return
	}

	slog.InfoContext(ctx, "risk review completed",
		"registerId", registerID, "quarter", q.String(), "risks", len(rows), "recipients", len(recipients))
	response.WriteJSONValue(w, http.StatusOK, reviewCompleteResponse{
		RegisterID: registerID, Year: q.Year, Quarter: q.Label(),
		ReassessedCount: len(rows), RecipientCount: len(recipients), CompletedAt: now,
	})
}

// releaseReviewClaim gives the completion back after a failed send, on a
// context of its own: the request's may already be cancelled, and a claim left
// behind marks the quarter completed when no email went out. If the release
// itself fails the row stays and needs removing by hand, so that case is logged
// loudly with the id.
func (d *Deps) releaseReviewClaim(claimID int64, registerID int, q model.ReviewQuarter) {
	ctx, cancel := context.WithTimeout(context.Background(), reviewReleaseTimeout)
	defer cancel()
	if err := d.Review.Release(ctx, claimID); err != nil {
		slog.Error("risk review: FAILED TO RELEASE the claim after a failed send; the quarter now reads as completed with no email sent — delete risk_review_completion row by id",
			"claimId", claimID, "registerId", registerID, "quarter", q.String(), "err", err)
	}
}

// reviewLostClaimWindow is how recent a completion by the same user must be to
// be taken for the claim whose answer was lost.
const reviewLostClaimWindow = 2 * time.Minute

// releaseLostReviewClaim looks for a completion of this quarter made by this very
// user moments ago and, if there is one, gives it back. Best effort, and logged:
// it runs after a failure, on a context of its own.
func (d *Deps) releaseLostReviewClaim(parent context.Context, registerID int, q model.ReviewQuarter, by string, now time.Time) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), reviewReleaseTimeout)
	defer cancel()
	c, err := d.Review.Completion(ctx, registerID, q)
	if err != nil {
		slog.Error("risk review: the claim call failed and the lookup for a stranded claim failed too; check risk_review_completion by hand",
			"registerId", registerID, "quarter", q.String(), "user", by, "err", err)
		return
	}
	if c == nil || c.CreatedBy != by || now.Sub(c.CreatedAt.UTC()) > reviewLostClaimWindow || c.CreatedAt.UTC().After(now.Add(reviewLostClaimWindow)) {
		return
	}
	slog.Warn("risk review: the claim call failed but its row exists; releasing it so the review can be retried",
		"claimId", c.ID, "registerId", registerID, "quarter", q.String())
	if err := d.Review.Release(ctx, c.ID); err != nil {
		slog.Error("risk review: FAILED TO RELEASE a lost claim; the quarter now reads as completed with no email sent — delete risk_review_completion row by id",
			"claimId", c.ID, "registerId", registerID, "quarter", q.String(), "err", err)
	}
}

// ---- recipients -------------------------------------------------------------

// reviewRecipientIDs is the set of platform user ids the review email goes to:
// the Risk Assigner, Risk Owner and Management Approver of every reassessed
// risk, plus the register's Compliance Admins. Nobody else — in particular not
// the view-only Compliance Team. De-duplicated, in first-seen order.
func reviewRecipientIDs(rows []model.QuarterlyReassessment, complianceAdminIDs []int) []int {
	seen := map[int]bool{}
	var ids []int
	add := func(id int) {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, row := range rows {
		add(row.AssignerID)
		add(row.OwnerID)
		if row.ManagementApproverID != nil {
			add(*row.ManagementApproverID)
		}
	}
	for _, id := range complianceAdminIDs {
		add(id)
	}
	return ids
}

// reviewRecipientEmails resolves those ids to deliverable addresses with the
// same rule every other risk email uses: inactive people and people with no
// address on file are dropped, and a person who fills two roles is emailed once.
func (d *Deps) reviewRecipientEmails(ctx context.Context, registerID int, rows []model.QuarterlyReassessment) ([]string, error) {
	adminIDs, err := d.reviewComplianceAdminIDs(ctx, registerID)
	if err != nil {
		return nil, err
	}
	ids := reviewRecipientIDs(rows, adminIDs)
	if d.reviewEmails != nil {
		return d.reviewEmails(ctx, ids), nil
	}
	return d.resolveReviewEmails(ctx, ids)
}

// resolveReviewEmails is resolveRecipientEmails with one difference: a failed
// user lookup is an error, not a skipped person. The completion is final, so a
// recipient dropped here is dropped for good. Inactive users and users with no
// address are still skipped, as for every risk email.
func (d *Deps) resolveReviewEmails(ctx context.Context, ids []int) ([]string, error) {
	seen := map[int]bool{}
	var emails []string
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		u, err := d.Users.GetByID(ctx, id)
		if err != nil {
			slog.ErrorContext(ctx, "risk review: recipient lookup failed", "userId", id, "err", err)
			return nil, fmt.Errorf("look up recipient %d: %w", id, err)
		}
		if u == nil || (u.Status != "" && u.Status != "ACTIVE") {
			continue
		}
		if _, email := d.resolvePerson(ctx, u.UUID); email != "" {
			emails = append(emails, email)
		}
	}
	return emails, nil
}

// reviewComplianceAdminIDs finds the register's Compliance Admins by
// RISK_COMPLIANCE_APPROVE, which only the Compliance Admin role holds. NOT
// RISK_VIEW_ALL_RISKS: that one is shared with the view-only Compliance Team,
// who are not among this email's recipients.
//
// Scoped to the register, so a Compliance Admin of another register is not
// emailed (a GLOBAL grant matches every register). A failed lookup is returned,
// not treated as "none": the completion is final, so sending without the admins
// would leave them out for good. No admins found is not an error.
func (d *Deps) reviewComplianceAdminIDs(ctx context.Context, registerID int) ([]int, error) {
	if d.Grants == nil {
		return nil, nil
	}
	candidates, err := d.Grants.Candidates(ctx, privilege.ComplianceApproveRisk, []int{registerID})
	if err != nil {
		slog.ErrorContext(ctx, "risk review: failed to resolve compliance admins",
			"registerId", registerID, "err", err)
		return nil, err
	}
	ids := make([]int, 0, len(candidates))
	for _, c := range candidates {
		ids = append(ids, c.ID)
	}
	return ids, nil
}

// ---- report rows ------------------------------------------------------------

// reviewReportRows renders the entity's rows for the workbook: people by name,
// ratings as "9 (HIGH)", dates as YYYY-MM-DD.
func (d *Deps) reviewReportRows(ctx context.Context, rows []model.QuarterlyReassessment) []reviewreport.Row {
	var uuids []string
	for _, r := range rows {
		uuids = append(uuids, r.OwnerUUID, r.AssignerUUID)
		// assessed_by is a UUID for an assessment made in the platform, but an
		// email or a marker on a migrated one — only a UUID is worth a directory call.
		if uuidShape.MatchString(strings.TrimSpace(r.AssessedBy)) {
			uuids = append(uuids, strings.TrimSpace(r.AssessedBy))
		}
		if r.ManagementApproverUUID != nil {
			uuids = append(uuids, *r.ManagementApproverUUID)
		}
	}
	return buildReviewReportRows(rows, d.reviewPeople(ctx, uuids))
}

func (d *Deps) reviewPeople(ctx context.Context, uuids []string) map[string]directory.Person {
	if d.reviewPeopleLookup != nil {
		return d.reviewPeopleLookup(ctx, uuids)
	}
	if d.Directory == nil || len(uuids) == 0 {
		return map[string]directory.Person{}
	}
	return d.Directory.LookupAll(ctx, uuids)
}

// unknownPerson stands in for someone the directory cannot resolve, rather than
// leaking a raw uuid into a report that is emailed around.
const unknownPerson = "Unknown user"

func personName(people map[string]directory.Person, uuid string) string {
	if p, ok := people[uuid]; ok && strings.TrimSpace(p.DisplayName) != "" {
		return p.DisplayName
	}
	return unknownPerson
}

// uuidShape matches a canonical UUID. assessed_by holds the assessor's UUID for
// assessments made in the platform, but a risk migrated from the legacy register
// can carry something else there (an email or a name).
var uuidShape = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// assessorName is the assessor's name: the directory's if it knows them;
// otherwise, if the stored value is not a UUID, the value itself — a migrated
// assessment's "who" is better shown as recorded than as "Unknown user" — and
// "Unknown user" only for a UUID nobody can resolve.
func assessorName(people map[string]directory.Person, stored string) string {
	if p, ok := people[stored]; ok && strings.TrimSpace(p.DisplayName) != "" {
		return p.DisplayName
	}
	if v := strings.TrimSpace(stored); v != "" && !uuidShape.MatchString(v) {
		return v
	}
	return unknownPerson
}

func ratingLabel(rating *int, level *string) string {
	if rating == nil {
		return "—"
	}
	if level == nil || *level == "" {
		return strconv.Itoa(*rating)
	}
	return fmt.Sprintf("%d (%s)", *rating, *level)
}

// buildReviewReportRows is the pure part of reviewReportRows.
func buildReviewReportRows(rows []model.QuarterlyReassessment, people map[string]directory.Person) []reviewreport.Row {
	out := make([]reviewreport.Row, 0, len(rows))
	for _, r := range rows {
		approver := "—"
		if r.ManagementApproverUUID != nil {
			approver = personName(people, *r.ManagementApproverUUID)
		}
		newRating := r.NewRating
		out = append(out, reviewreport.Row{
			RiskCode:           r.RiskCode,
			Title:              r.RiskTitle,
			Description:        r.RiskDescription,
			ImpactDescription:  r.ImpactDescription,
			Owner:              personName(people, r.OwnerUUID),
			Assigner:           personName(people, r.AssignerUUID),
			ManagementApprover: approver,
			PreviousResidual:   ratingLabel(r.PreviousRating, r.PreviousLevel),
			NewResidual:        ratingLabel(&newRating, &r.NewLevel),
			AssessedOn:         r.AssessedOn.UTC().Format("2006-01-02"),
			NextReassessment:   r.NextReassessmentDate,
			Progress:           r.Progress,
			AssessedBy:         assessorName(people, r.AssessedBy),
		})
	}
	return out
}

// reviewActorLabel is who completed the review, for the email. The directory
// gives "Name (email)"; when it cannot resolve them describeActor falls back to
// the raw id, which is meaningless in an email. The caller's own verified email,
// from their login token, is a far better second choice.
func (d *Deps) reviewActorLabel(ctx context.Context, by string) string {
	label := d.describeActor(ctx, by)
	if label != by {
		return label
	}
	if u := auth.FromContext(ctx); u != nil && strings.TrimSpace(u.Email) != "" {
		return strings.TrimSpace(u.Email)
	}
	return "a Risk Assigner of this register"
}

// reviewPersonName is a completer's display name for the UI and the 409 text.
func (d *Deps) reviewPersonName(ctx context.Context, uuid string) string {
	if name, _ := d.resolvePerson(ctx, uuid); strings.TrimSpace(name) != "" {
		return name
	}
	return "another Risk Assigner"
}

// reviewRegisterName is the register's name for the email: from the caller's own
// grant on it, which carries the team's display name. In local dev (no grants)
// it falls back to the id.
func (d *Deps) reviewRegisterName(r *http.Request, registerID int) string {
	for _, g := range grant.FromContext(r.Context()).ScopedGrantsForRole(riskAssignerRole) {
		if g.ScopeID == registerID && strings.TrimSpace(g.ScopeName) != "" {
			return g.ScopeName
		}
	}
	return fmt.Sprintf("Register %d", registerID)
}

// slugForFile makes a register name safe inside an attachment's file name.
func slugForFile(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	if out := strings.Trim(b.String(), "-"); out != "" {
		return out
	}
	return "register"
}
