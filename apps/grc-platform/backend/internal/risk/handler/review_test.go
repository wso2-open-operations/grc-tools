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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/directory"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/middleware"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/emailer"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/grant"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/user"
)

// ---- fakes ------------------------------------------------------------------

type fakeReview struct {
	status    []model.ReviewQuarterStatus
	rows      []model.QuarterlyReassessment
	claimOK   bool
	existing  *model.ReviewCompletion
	claimID   int64
	claimErr  error
	releaseEr error

	// completion is what Completion returns (a row that may exist although Claim errored).
	completion *model.ReviewCompletion

	claimCalls int
	gotBy      string
	gotQ       model.ReviewQuarter
	released   []int64
}

func (f *fakeReview) Status(context.Context, int, time.Time) ([]model.ReviewQuarterStatus, error) {
	return f.status, nil
}
func (f *fakeReview) Reassessed(context.Context, int, model.ReviewQuarter) ([]model.QuarterlyReassessment, error) {
	return f.rows, nil
}
func (f *fakeReview) Claim(_ context.Context, _ int, q model.ReviewQuarter, by string, _ time.Time) (bool, int64, *model.ReviewCompletion, error) {
	f.claimCalls++
	f.gotBy, f.gotQ = by, q
	return f.claimOK, f.claimID, f.existing, f.claimErr
}
func (f *fakeReview) Completion(context.Context, int, model.ReviewQuarter) (*model.ReviewCompletion, error) {
	return f.completion, nil
}
func (f *fakeReview) Release(_ context.Context, id int64) error {
	f.released = append(f.released, id)
	return f.releaseEr
}

// emailServer stands in for the email-service: it serves the token endpoint and
// /send-email, recording every send. failSend makes /send-email answer 500.
type emailServer struct {
	mu       sync.Mutex
	sends    []map[string]any
	failSend bool
	// dropSend closes the connection without answering: the email-service "never
	// responded", so whether it sent anything is unknown.
	dropSend bool
}

func newEmailServer(t *testing.T) (*emailServer, *emailer.Client) {
	t.Helper()
	es := &emailServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"t","expires_in":3600}`))
	})
	mux.HandleFunc("/send-email", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		es.mu.Lock()
		defer es.mu.Unlock()
		if es.dropSend {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		if es.failSend {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"boom"}`))
			return
		}
		es.sends = append(es.sends, body)
		_, _ = w.Write([]byte(`{"message":"Email sent successfully"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return es, emailer.New(srv.URL, "noreply@example.com", srv.URL+"/token", "id", "secret", true)
}

// ---- helpers ----------------------------------------------------------------

const (
	assignerRole = "grc-platform-risk-assigner"
	adminRole    = "grc-platform-risk-compliance-admin"
	regID        = 3
)

func fixedNow(t *testing.T, at time.Time) {
	t.Helper()
	old := reviewNow
	reviewNow = func() time.Time { return at }
	t.Cleanup(func() { reviewNow = old })
}

var dec8 = time.Date(2026, time.December, 8, 10, 0, 0, 0, time.UTC)

func sampleRows() []model.QuarterlyReassessment {
	mgr, mgrUUID, prev, prevLvl := 8, "m-uuid", 9, "HIGH"
	return []model.QuarterlyReassessment{{
		RiskID: 11, RiskCode: "2026-ASG-Q1-001", RiskTitle: "Open S3", OwnerID: 5, OwnerUUID: "o-uuid",
		AssignerID: 6, AssignerUUID: "a-uuid", ManagementApproverID: &mgr, ManagementApproverUUID: &mgrUUID,
		AssessedOn: dec8, NextReassessmentDate: "2027-03-01", Progress: "ok", AssessedBy: "a-uuid",
		PreviousRating: &prev, PreviousLevel: &prevLvl, NewRating: 4, NewLevel: "MEDIUM",
	}}
}

func reviewDeps(t *testing.T, rev *fakeReview, email *emailer.Client) *Deps {
	t.Helper()
	return &Deps{
		Review: rev, ReviewCompletionEnabled: true, Email: email, FrontendBaseURL: "https://one.example/security",
		reviewEmails: func(context.Context, []int) []string { return []string{"a@x.com", "o@x.com"} },
		reviewPeopleLookup: func(context.Context, []string) map[string]directory.Person {
			return map[string]directory.Person{"o-uuid": {DisplayName: "Owen"}, "a-uuid": {DisplayName: "Asha"}, "m-uuid": {DisplayName: "Mia"}}
		},
	}
}

func assignerOf(registerID int) context.Context {
	return ctxFor(teamGrant(assignerRole, registerID))
}

func call(h http.HandlerFunc, method string, ctx context.Context, registerID, year, quarter string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/x", nil).WithContext(ctx)
	r.SetPathValue("registerId", registerID)
	r.SetPathValue("year", year)
	r.SetPathValue("quarter", quarter)
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}

func complete(d *Deps, ctx context.Context) *httptest.ResponseRecorder {
	return call(d.handleCompleteReview, http.MethodPost, ctx, "3", "2026", "Q4")
}

// ---- guards -----------------------------------------------------------------

func TestReview_DisabledAnswers404(t *testing.T) {
	d := reviewDeps(t, &fakeReview{}, nil)
	d.ReviewCompletionEnabled = false
	ctx := assignerOf(regID)
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"status":   call(d.handleReviewStatus, http.MethodGet, ctx, "", "", ""),
		"preview":  call(d.handleReviewPreview, http.MethodGet, ctx, "3", "2026", "Q4"),
		"complete": complete(d, ctx),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", name, rec.Code)
		}
	}
}

// Only a Risk Assigner OF THIS REGISTER may preview or complete. The Compliance
// Admin holds the same RISK_UPDATE / RISK_ASSESS privileges as an assigner but
// is not an assigner, and a GLOBAL assigner grant is not "assigner for this
// register".
func TestReview_OnlyThisRegistersAssignerMayAct(t *testing.T) {
	cases := []struct {
		name string
		ctx  context.Context
		want int
	}{
		{"assigner of this register", assignerOf(regID), http.StatusOK},
		{"assigner of another register", assignerOf(99), http.StatusForbidden},
		{"compliance admin of this register", ctxFor(teamGrant(adminRole, regID)), http.StatusForbidden},
		{"global assigner grant", ctxFor(grant.Grant{RoleName: assignerRole, ScopeType: grant.ScopeGlobal}), http.StatusForbidden},
		{"no grants at all", ctxFor(), http.StatusForbidden},
	}
	for _, c := range cases {
		rev := &fakeReview{rows: sampleRows(), claimOK: true, claimID: 1}
		es, em := newEmailServer(t)
		d := reviewDeps(t, rev, em)
		fixedNow(t, dec8)

		if got := complete(d, c.ctx).Code; got != c.want {
			t.Errorf("%s: complete = %d, want %d", c.name, got, c.want)
		}
		if got := call(d.handleReviewPreview, http.MethodGet, c.ctx, "3", "2026", "Q4").Code; got != c.want {
			t.Errorf("%s: preview = %d, want %d", c.name, got, c.want)
		}
		if c.want == http.StatusForbidden && (rev.claimCalls != 0 || len(es.sends) != 0) {
			t.Errorf("%s: refused caller still claimed (%d) or emailed (%d)", c.name, rev.claimCalls, len(es.sends))
		}
	}
}

func TestReview_BadPathParams(t *testing.T) {
	d := reviewDeps(t, &fakeReview{}, nil)
	ctx := assignerOf(regID)
	for name, args := range map[string][3]string{
		"register not a number": {"x", "2026", "Q4"},
		"register zero":         {"0", "2026", "Q4"},
		"year not a number":     {"3", "twenty", "Q4"},
		"quarter Q5":            {"3", "2026", "Q5"},
		"lowercase quarter":     {"3", "2026", "q4"},
	} {
		if got := call(d.handleCompleteReview, http.MethodPost, ctx, args[0], args[1], args[2]).Code; got != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, got)
		}
	}
}

// ---- the happy path ---------------------------------------------------------

func TestComplete_SendsOneEmailWithTheReport(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimOK: true, claimID: 42}
	es, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	fixedNow(t, dec8)

	rec := complete(d, assignerOf(regID))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if rev.claimCalls != 1 || rev.gotBy != "test-caller-uuid" || rev.gotQ != (model.ReviewQuarter{Year: 2026, Number: 4}) {
		t.Fatalf("claim = %d calls by %q for %v", rev.claimCalls, rev.gotBy, rev.gotQ)
	}
	if len(rev.released) != 0 {
		t.Fatalf("a successful send released the claim: %v", rev.released)
	}
	if len(es.sends) != 1 {
		t.Fatalf("%d emails sent, want exactly 1", len(es.sends))
	}

	send := es.sends[0]
	to, _ := send["to"].([]any)
	if len(to) != 2 || to[0] != "a@x.com" || to[1] != "o@x.com" {
		t.Fatalf("to = %v", send["to"])
	}
	if !strings.Contains(send["subject"].(string), "Q4 2026") {
		t.Fatalf("subject = %v", send["subject"])
	}
	atts, _ := send["attachments"].([]any)
	if len(atts) != 1 {
		t.Fatalf("attachments = %v, want one", send["attachments"])
	}
	att := atts[0].(map[string]any)
	if !strings.HasSuffix(att["contentName"].(string), ".xlsx") || !strings.Contains(att["contentName"].(string), "q4-2026") {
		t.Fatalf("attachment name = %v", att["contentName"])
	}
	bytes, ok := att["attachment"].([]any)
	if !ok || len(bytes) < 4 || bytes[0].(float64) != 80 || bytes[1].(float64) != 75 {
		t.Fatalf("attachment is not an integer array starting with the zip magic 'PK': %v", att["attachment"])
	}

	var resp reviewCompleteResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.ReassessedCount != 1 || resp.RecipientCount != 2 || resp.Quarter != "Q4" || resp.Year != 2026 {
		t.Fatalf("response = %+v, want a completed review", resp)
	}
}

// The review IS the email: with notifications off it must be refused BEFORE
// anything is claimed, or the quarter would be locked (final, no resend) with
// nobody told.
func TestComplete_RefusedWhenEmailIsOff(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimOK: true, claimID: 42}
	d := reviewDeps(t, rev, emailer.New("http://unused.invalid", "noreply@example.com", "http://unused.invalid/token", "id", "secret", false))
	fixedNow(t, dec8)

	rec := complete(d, assignerOf(regID))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "nothing was recorded") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if rev.claimCalls != 0 || len(rev.released) != 0 {
		t.Fatalf("a refused review must record nothing: claims=%d released=%v", rev.claimCalls, rev.released)
	}
}

// ---- the refusals -----------------------------------------------------------

func TestComplete_NothingReassessed(t *testing.T) {
	rev := &fakeReview{claimOK: true}
	es, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	fixedNow(t, dec8)

	if got := complete(d, assignerOf(regID)).Code; got != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", got)
	}
	if rev.claimCalls != 0 || len(es.sends) != 0 {
		t.Fatalf("claimed %d times and sent %d emails for an empty report", rev.claimCalls, len(es.sends))
	}
}

func TestComplete_WindowClosed(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimOK: true}
	es, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	// Q4 2026's grace period ends 2027-01-15.
	fixedNow(t, time.Date(2027, time.January, 15, 0, 0, 0, 0, time.UTC))

	if got := complete(d, assignerOf(regID)).Code; got != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", got)
	}
	if rev.claimCalls != 0 || len(es.sends) != 0 {
		t.Fatal("a closed window still claimed or sent")
	}
}

func TestComplete_QuarterNotStarted(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimOK: true}
	_, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	fixedNow(t, dec8)

	rec := call(d.handleCompleteReview, http.MethodPost, assignerOf(regID), "3", "2027", "Q1")
	if rec.Code != http.StatusUnprocessableEntity || rev.claimCalls != 0 {
		t.Fatalf("a future quarter: status %d, claims %d", rec.Code, rev.claimCalls)
	}
}

// Nobody with a deliverable address: refuse BEFORE claiming, so the quarter is
// not recorded as completed for an email that cannot go anywhere.
func TestComplete_NoDeliverableRecipients(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimOK: true}
	es, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	d.reviewEmails = func(context.Context, []int) []string { return nil }
	fixedNow(t, dec8)

	if got := complete(d, assignerOf(regID)).Code; got != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422", got)
	}
	if rev.claimCalls != 0 || len(es.sends) != 0 {
		t.Fatal("claimed or sent with nobody to email")
	}
}

// The second click: 409, no second email, and the winner's claim is untouched.
func TestComplete_AlreadyCompleted(t *testing.T) {
	rev := &fakeReview{
		rows: sampleRows(), claimOK: false,
		existing: &model.ReviewCompletion{ID: 9, CreatedBy: "first-uuid", CreatedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)},
	}
	es, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	fixedNow(t, dec8)

	rec := complete(d, assignerOf(regID))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "already been completed") || !strings.Contains(rec.Body.String(), "1 Dec 2026") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if len(es.sends) != 0 || len(rev.released) != 0 {
		t.Fatalf("a lost claim sent %d emails and released %v", len(es.sends), rev.released)
	}
}

// A failed send must hand the claim back, or the quarter reads as completed
// though nobody was emailed — and the assigner could never retry.
func TestComplete_FailedSendReleasesTheClaim(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimOK: true, claimID: 42}
	es, em := newEmailServer(t)
	es.failSend = true
	d := reviewDeps(t, rev, em)
	fixedNow(t, dec8)

	rec := complete(d, assignerOf(regID))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", rec.Code)
	}
	if len(rev.released) != 1 || rev.released[0] != 42 {
		t.Fatalf("released = %v, want [42]", rev.released)
	}
}

// The email-service never answering is NOT a refusal: it may have sent the
// email. The claim must be KEPT — releasing it would let a second click mail
// every recipient again — and the user told plainly.
func TestComplete_NoAnswerKeepsTheClaim(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimOK: true, claimID: 42}
	es, em := newEmailServer(t)
	es.dropSend = true
	d := reviewDeps(t, rev, em)
	fixedNow(t, dec8)

	rec := complete(d, assignerOf(regID))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", rec.Code)
	}
	if len(rev.released) != 0 {
		t.Fatalf("an unknown outcome released the claim %v: a retry could mail everyone twice", rev.released)
	}
	if !strings.Contains(rec.Body.String(), "not known whether") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if len(es.sends) != 0 {
		t.Fatalf("the test server recorded %d sends", len(es.sends))
	}
}

// Claim errored, but the entity had committed the row by this same user moments
// ago: give it back, or the retry is told "already completed" by the very person
// who clicked and nobody is ever emailed.
func TestComplete_LostClaimResponseIsReleased(t *testing.T) {
	justNow := &model.ReviewCompletion{ID: 77, CreatedBy: "test-caller-uuid", CreatedAt: dec8.Add(-5 * time.Second)}
	rev := &fakeReview{rows: sampleRows(), claimErr: errors.New("timeout"), completion: justNow}
	es, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	fixedNow(t, dec8)

	if got := complete(d, assignerOf(regID)).Code; got < 500 {
		t.Fatalf("status %d, want a 5xx", got)
	}
	if len(rev.released) != 1 || rev.released[0] != 77 {
		t.Fatalf("released = %v, want [77]", rev.released)
	}
	if len(es.sends) != 0 {
		t.Fatal("emailed after a failed claim")
	}
}

// ...but never somebody else's completion, nor an old one.
func TestComplete_ClaimErrorDoesNotReleaseOthersOrOldRows(t *testing.T) {
	for name, c := range map[string]*model.ReviewCompletion{
		"another user's":   {ID: 1, CreatedBy: "someone-else", CreatedAt: dec8.Add(-5 * time.Second)},
		"this user's, old": {ID: 2, CreatedBy: "test-caller-uuid", CreatedAt: dec8.Add(-3 * time.Hour)},
		"no row at all":    nil,
	} {
		rev := &fakeReview{rows: sampleRows(), claimErr: errors.New("timeout"), completion: c}
		_, em := newEmailServer(t)
		d := reviewDeps(t, rev, em)
		fixedNow(t, dec8)
		complete(d, assignerOf(regID))
		if len(rev.released) != 0 {
			t.Errorf("%s: released %v, want nothing", name, rev.released)
		}
	}
}

func TestComplete_ClaimErrorSendsNothing(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimErr: errors.New("entity down")}
	es, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	fixedNow(t, dec8)

	if got := complete(d, assignerOf(regID)).Code; got < 500 {
		t.Fatalf("status %d, want a 5xx", got)
	}
	if len(es.sends) != 0 {
		t.Fatal("emailed although the claim could not be recorded")
	}
}

// A failed Compliance Admin lookup must stop the completion before the claim:
// the claim is final, so sending without the admins would leave them out for good.
func TestComplete_AdminLookupFailureStopsBeforeClaim(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimOK: true, claimID: 7}
	es, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	d.reviewEmails = nil // use the real recipient path, which does the lookup
	d.Grants = &stubGrants{err: errors.New("grants down")}
	fixedNow(t, dec8)

	if got := complete(d, assignerOf(regID)).Code; got < 500 {
		t.Fatalf("status %d, want a 5xx", got)
	}
	if rev.claimCalls != 0 {
		t.Errorf("claimed %d time(s) although the recipient lookup failed", rev.claimCalls)
	}
	if len(es.sends) != 0 {
		t.Error("emailed although the recipient lookup failed")
	}
}

func TestPreview_AdminLookupFailureIsAnError(t *testing.T) {
	d := reviewDeps(t, &fakeReview{rows: sampleRows()}, nil)
	d.reviewEmails = nil
	d.Grants = &stubGrants{err: errors.New("grants down")}
	fixedNow(t, dec8)

	if got := call(d.handleReviewPreview, http.MethodGet, assignerOf(regID), "3", "2026", "Q4").Code; got < 500 {
		t.Fatalf("status %d, want a 5xx", got)
	}
}

// ---- preview and status -----------------------------------------------------

func TestPreview_Counts(t *testing.T) {
	fixedNow(t, dec8)
	d := reviewDeps(t, &fakeReview{rows: sampleRows()}, nil)
	rec := call(d.handleReviewPreview, http.MethodGet, assignerOf(regID), "3", "2026", "Q4")
	var resp reviewPreviewResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != 200 || resp.ReassessedCount != 1 || resp.RecipientCount != 2 {
		t.Fatalf("status %d resp %+v", rec.Code, resp)
	}
}

// The preview runs the same window and size checks as the completion, so the
// dialog says so up front instead of letting the user confirm into a 422.
func TestPreview_RefusesWhatCompleteWouldRefuse(t *testing.T) {
	_, em := newEmailServer(t)

	d := reviewDeps(t, &fakeReview{rows: sampleRows()}, em)
	fixedNow(t, time.Date(2027, time.January, 15, 0, 0, 0, 0, time.UTC)) // Q4 2026's grace period just ended
	if got := call(d.handleReviewPreview, http.MethodGet, assignerOf(regID), "3", "2026", "Q4").Code; got != http.StatusUnprocessableEntity {
		t.Errorf("closed window: %d, want 422", got)
	}

	fixedNow(t, dec8)
	tooMany := make([]model.QuarterlyReassessment, reviewReportMaxRows+1)
	d = reviewDeps(t, &fakeReview{rows: tooMany}, em)
	if got := call(d.handleReviewPreview, http.MethodGet, assignerOf(regID), "3", "2026", "Q4").Code; got != http.StatusUnprocessableEntity {
		t.Errorf("oversize report: %d, want 422", got)
	}
}

// Only a UUID-shaped assessed_by is worth a directory lookup; an email or a
// migration marker is displayed as recorded.
func TestReviewReportRows_OnlyLooksUpUUIDs(t *testing.T) {
	var asked []string
	d := reviewDeps(t, &fakeReview{}, nil)
	d.reviewPeopleLookup = func(_ context.Context, uuids []string) map[string]directory.Person {
		asked = uuids
		return nil
	}
	rows := sampleRows()
	rows[0].AssessedBy = "risk-sheet-migration"
	d.reviewReportRows(context.Background(), rows)
	for _, u := range asked {
		if u == "risk-sheet-migration" {
			t.Fatalf("the migration marker was sent to the directory: %v", asked)
		}
	}
	rows[0].AssessedBy = "11111111-2222-3333-4444-555555555555"
	d.reviewReportRows(context.Background(), rows)
	found := false
	for _, u := range asked {
		found = found || u == "11111111-2222-3333-4444-555555555555"
	}
	if !found {
		t.Fatalf("a UUID assessed_by was not looked up: %v", asked)
	}
}

func TestPreview_ReportsWhetherEmailIsEnabled(t *testing.T) {
	_, on := newEmailServer(t)
	off := emailer.New("http://unused.invalid", "n@example.com", "http://unused.invalid/token", "id", "secret", false)
	fixedNow(t, dec8)
	for name, c := range map[string]struct {
		em   *emailer.Client
		want bool
	}{"on": {on, true}, "off": {off, false}} {
		d := reviewDeps(t, &fakeReview{rows: sampleRows()}, c.em)
		rec := call(d.handleReviewPreview, http.MethodGet, assignerOf(regID), "3", "2026", "Q4")
		var resp reviewPreviewResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp.EmailEnabled != c.want {
			t.Errorf("email %s: email_enabled = %v, want %v", name, resp.EmailEnabled, c.want)
		}
	}
}

func TestStatus_OnlyRegistersTheCallerAssigns(t *testing.T) {
	rev := &fakeReview{status: []model.ReviewQuarterStatus{
		{Year: 2026, Quarter: "Q3", State: model.ReviewStateMissed, CompleteBy: "2026-10-14"},
		{Year: 2026, Quarter: "Q4", State: model.ReviewStateCompleted, CompleteBy: "2027-01-14",
			Completion: &model.ReviewCompletion{CreatedBy: "u", CreatedAt: dec8}},
	}}
	d := reviewDeps(t, rev, nil)
	fixedNow(t, dec8)

	ctx := ctxFor(
		grant.Grant{RoleName: assignerRole, ScopeType: grant.ScopeRiskTeam, ScopeID: 3, ScopeName: "Asgardeo", ScopeTeamType: grant.TeamBoth},
		grant.Grant{RoleName: assignerRole, ScopeType: grant.ScopeRiskTeam, ScopeID: 3, ScopeName: "Asgardeo", ScopeTeamType: grant.TeamBoth}, // duplicate grant
		grant.Grant{RoleName: adminRole, ScopeType: grant.ScopeRiskTeam, ScopeID: 5, ScopeName: "Choreo", ScopeTeamType: grant.TeamBoth},      // not an assigner
		grant.Grant{RoleName: assignerRole, ScopeType: grant.ScopeGlobal},                                                                     // global: not "for" a register
	)
	rec := call(d.handleReviewStatus, http.MethodGet, ctx, "", "", "")
	var resp reviewStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if len(resp.Registers) != 1 || resp.Registers[0].RegisterID != 3 || resp.Registers[0].RegisterName != "Asgardeo" {
		t.Fatalf("registers = %+v, want only Asgardeo once", resp.Registers)
	}
	qs := resp.Registers[0].Quarters
	if len(qs) != 2 || qs[1].State != model.ReviewStateCompleted || qs[1].CompletedAt == nil || qs[1].CompletedBy == "" {
		t.Fatalf("quarters = %+v", qs)
	}
}

// Someone who assigns no register gets an empty list — not an error — so the
// button just is not drawn for them.
func TestStatus_NonAssignerGetsAnEmptyList(t *testing.T) {
	d := reviewDeps(t, &fakeReview{}, nil)
	rec := call(d.handleReviewStatus, http.MethodGet, ctxFor(), "", "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"registers":[]`) {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestStatus_RequiresACaller(t *testing.T) {
	d := reviewDeps(t, &fakeReview{}, nil)
	r := httptest.NewRequest(http.MethodGet, "/x", nil) // no user in context
	rec := httptest.NewRecorder()
	d.handleReviewStatus(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", rec.Code)
	}
	_ = middleware.UserInfo{}
}

// ---- pure helpers -----------------------------------------------------------

func TestReviewRecipientIDs(t *testing.T) {
	mgr := 8
	rows := []model.QuarterlyReassessment{
		{AssignerID: 6, OwnerID: 5, ManagementApproverID: &mgr},
		{AssignerID: 6, OwnerID: 7, ManagementApproverID: nil},  // same assigner again, no approver
		{AssignerID: 0, OwnerID: 5, ManagementApproverID: &mgr}, // bad id dropped, repeats collapse
	}
	got := reviewRecipientIDs(rows, []int{50, 5, 51})
	want := []int{6, 5, 8, 7, 50, 51}
	if len(got) != len(want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ids = %v, want %v", got, want)
		}
	}
}

func TestBuildReviewReportRows(t *testing.T) {
	prev, prevLvl, mgrUUID := 9, "HIGH", "m-uuid"
	people := map[string]directory.Person{"o-uuid": {DisplayName: "Owen"}, "m-uuid": {DisplayName: "Mia"}}
	rows := buildReviewReportRows([]model.QuarterlyReassessment{
		{RiskCode: "R1", OwnerUUID: "o-uuid", AssignerUUID: "ghost", ManagementApproverUUID: &mgrUUID, AssessedBy: "99999999-0000-0000-0000-000000000000",
			AssessedOn: dec8, NextReassessmentDate: "2027-03-01", PreviousRating: &prev, PreviousLevel: &prevLvl, NewRating: 4, NewLevel: "MEDIUM"},
		{RiskCode: "R2", OwnerUUID: "o-uuid", NewRating: 2, NewLevel: "LOW"},
	}, people)

	a, b := rows[0], rows[1]
	if a.Owner != "Owen" || a.ManagementApprover != "Mia" || a.PreviousResidual != "9 (HIGH)" || a.NewResidual != "4 (MEDIUM)" || a.AssessedOn != "2026-12-08" {
		t.Fatalf("row 0 = %+v", a)
	}
	if a.Assigner != unknownPerson || a.AssessedBy != unknownPerson {
		t.Fatalf("an unresolvable person must read %q, got %q / %q", unknownPerson, a.Assigner, a.AssessedBy)
	}
	if b.ManagementApprover != "—" || b.PreviousResidual != "—" || b.NewResidual != "2 (LOW)" {
		t.Fatalf("row 1 = %+v", b)
	}
}

func TestAssessorName(t *testing.T) {
	people := map[string]directory.Person{"11111111-2222-3333-4444-555555555555": {DisplayName: "Asha"}}
	for name, c := range map[string]struct{ stored, want string }{
		"resolved uuid":                 {"11111111-2222-3333-4444-555555555555", "Asha"},
		"unresolvable uuid":             {"99999999-2222-3333-4444-555555555555", unknownPerson},
		"migrated row holding an email": {"someone@wso2.com", "someone@wso2.com"},
		"migrated row holding a name":   {"  Legacy Import  ", "Legacy Import"},
		"empty":                         {"", unknownPerson},
	} {
		if got := assessorName(people, c.stored); got != c.want {
			t.Errorf("%s: assessorName(%q) = %q, want %q", name, c.stored, got, c.want)
		}
	}
}

// When the directory cannot resolve the person who clicked, the email names them
// by the verified email on their login token, not by a raw id.
func TestReviewActorLabel_FallsBackToTheTokensEmail(t *testing.T) {
	d := &Deps{}
	ctx := middleware.WithUserInfo(context.Background(), &middleware.UserInfo{Subject: "uuid-1", Email: " dev@wso2.com "})
	if got := d.reviewActorLabel(ctx, "uuid-1"); got != "dev@wso2.com" {
		t.Fatalf("label = %q, want the token email", got)
	}
	noEmail := middleware.WithUserInfo(context.Background(), &middleware.UserInfo{Subject: "uuid-1"})
	if got := d.reviewActorLabel(noEmail, "uuid-1"); got != "a Risk Assigner of this register" {
		t.Fatalf("label = %q, want the generic fallback, never the raw id", got)
	}
}

func TestSlugForFile(t *testing.T) {
	for in, want := range map[string]string{
		"Asgardeo": "asgardeo", "Choreo Cloud / EU": "choreo-cloud-eu", "  --  ": "register", "": "register", "Ünï": "n",
	} {
		if got := slugForFile(in); got != want {
			t.Errorf("slugForFile(%q) = %q, want %q", in, got, want)
		}
	}
	_ = privilege.ViewRisks
}

// A definite refusal from the entity (a 4xx) inserted nothing, so a row by the
// same user is another request's live claim and must not be released.
func TestComplete_RefusedClaimDoesNotReleaseAnotherRequestsClaim(t *testing.T) {
	live := &model.ReviewCompletion{ID: 12, CreatedBy: "test-caller-uuid", CreatedAt: dec8.Add(-5 * time.Second)}
	rev := &fakeReview{rows: sampleRows(), claimErr: &apierror.Error{StatusCode: http.StatusConflict, Body: "busy"}, completion: live}
	_, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	fixedNow(t, dec8)

	if got := complete(d, assignerOf(regID)).Code; got != http.StatusConflict {
		t.Fatalf("status %d, want 409", got)
	}
	if len(rev.released) != 0 {
		t.Fatalf("released %v: that row belongs to a request still sending", rev.released)
	}
}

// reviewUsers resolves user rows for the recipient tests: a user absent from
// the map is a failed lookup, one with a status is returned with it.
type reviewUsers struct {
	user.Repository
	byID map[int]string
}

func (u reviewUsers) GetByID(_ context.Context, id int) (*user.User, error) {
	status, ok := u.byID[id]
	if !ok {
		return nil, errors.New("entity hiccup")
	}
	return &user.User{ID: id, UUID: "uuid", Status: status}, nil
}

// The real recipient path asks for Compliance Admins by RISK_COMPLIANCE_APPROVE
// (not RISK_VIEW_ALL_RISKS, which the view-only team also holds), scoped to the
// register, and drops inactive people.
func TestReviewRecipients_ComplianceAdminsByApprovePrivilege(t *testing.T) {
	grants := &stubGrants{candidates: []grant.Candidate{{ID: 20}}}
	d := &Deps{Grants: grants, Users: reviewUsers{byID: map[int]string{5: "ACTIVE", 6: "INACTIVE", 8: "ACTIVE", 20: "ACTIVE"}}}

	if _, err := d.reviewRecipientEmails(context.Background(), regID, sampleRows()); err != nil {
		t.Fatalf("err = %v", err)
	}
	if grants.gotPrivilege != privilege.ComplianceApproveRisk {
		t.Errorf("admins looked up by %q, want %q", grants.gotPrivilege, privilege.ComplianceApproveRisk)
	}
	if len(grants.gotTeamIDs) != 1 || grants.gotTeamIDs[0] != regID {
		t.Errorf("admins looked up in %v, want only register %d", grants.gotTeamIDs, regID)
	}
}

// One failed user lookup must fail the whole resolution: the completion cannot
// be redone, so a recipient dropped here would be dropped for good.
func TestReviewRecipients_FailedUserLookupIsAnError(t *testing.T) {
	d := &Deps{Users: reviewUsers{byID: map[int]string{5: "ACTIVE", 8: "ACTIVE"}}} // assigner 6 fails
	if _, err := d.reviewRecipientEmails(context.Background(), regID, sampleRows()); err == nil {
		t.Fatal("a failed lookup was swallowed; the recipient would be left out for good")
	}
}

func TestComplete_RecipientLookupFailureStopsBeforeClaim(t *testing.T) {
	rev := &fakeReview{rows: sampleRows(), claimOK: true, claimID: 7}
	es, em := newEmailServer(t)
	d := reviewDeps(t, rev, em)
	d.reviewEmails = nil
	d.Users = reviewUsers{byID: map[int]string{5: "ACTIVE"}}
	fixedNow(t, dec8)

	if got := complete(d, assignerOf(regID)).Code; got < 500 {
		t.Fatalf("status %d, want a 5xx", got)
	}
	if rev.claimCalls != 0 || len(es.sends) != 0 {
		t.Fatalf("claimed %d time(s), %d sends, although a recipient lookup failed", rev.claimCalls, len(es.sends))
	}
}
