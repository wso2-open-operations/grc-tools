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
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/response"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/auth"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

// Web-app population submission routes. These mirror the evidence submission
// flow (upload-link → upload → submit) but write POPULATION files against the
// control's active population round, then advance the control to
// POPULATION_INTERNAL_REVIEW.

// activePopulationID resolves the active population round for an OE control.
// Writes 409 and returns ok=false when there is none (e.g. DESIGN control).
func (h *evidenceHandler) activePopulationID(w http.ResponseWriter, r *http.Request, controlID int) (int, bool) {
	populationID, found, err := h.controlSvc.ActivePopulationID(r.Context(), controlID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return 0, false
	}
	if !found {
		response.WriteError(w, http.StatusConflict, "this control has no active population phase; use the evidence endpoints")
		return 0, false
	}
	return populationID, true
}

// getPopulationUploadLink handles
// GET /api/v1/audits/{id}/controls/{controlId}/population/upload-link.
func (h *evidenceHandler) getPopulationUploadLink(w http.ResponseWriter, r *http.Request) {
	if !auth.RequirePrivilege(r.Context(), w, privilege.SubmitEvidence) {
		return
	}
	auditID, ok := parseIntParam(w, r, "id")
	if !ok {
		return
	}
	controlID, ok := parseIntParam(w, r, "controlId")
	if !ok {
		return
	}
	if !h.requireAssignment(w, r, auditID, controlID) {
		return
	}
	if _, ok := h.activePopulationID(w, r, controlID); !ok {
		return
	}
	link, err := h.svc.PopulationUploadLink(r.Context(), auditID, controlID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	response.WriteJSONValue(w, http.StatusOK, link)
}

// uploadPopulation handles
// POST /api/v1/audits/{id}/controls/{controlId}/population/upload.
//
// Like uploadEvidence, the client sends multipart/form-data (folderPath, file)
// and the backend proxies the bytes to Azure — no SAS reaches the client.
func (h *evidenceHandler) uploadPopulation(w http.ResponseWriter, r *http.Request) {
	if !auth.RequirePrivilege(r.Context(), w, privilege.SubmitEvidence) {
		return
	}
	auditID, ok := parseIntParam(w, r, "id")
	if !ok {
		return
	}
	controlID, ok := parseIntParam(w, r, "controlId")
	if !ok {
		return
	}
	if !h.requireAssignment(w, r, auditID, controlID) {
		return
	}
	if _, ok := h.activePopulationID(w, r, controlID); !ok {
		return
	}
	folderPath, fileName, contentType, data, ok := readUpload(w, r)
	if !ok {
		return
	}
	if err := h.svc.ValidatePopulationFolderPath(r.Context(), auditID, controlID, folderPath); err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	blobName, err := h.svc.UploadFile(r.Context(), folderPath, fileName, contentType, data)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	response.WriteJSONValue(w, http.StatusCreated, map[string]any{"fileName": fileName, "blobName": blobName, "size": len(data)})
}

// submitPopulation handles
// POST /api/v1/audits/{id}/controls/{controlId}/population/submit.
//
// Records the blobs at folderPath that no round has recorded yet as POPULATION
// files (on a new round if the active one was rejected) and advances the control
// to POPULATION_INTERNAL_REVIEW.
func (h *evidenceHandler) submitPopulation(w http.ResponseWriter, r *http.Request) {
	if !auth.RequirePrivilege(r.Context(), w, privilege.SubmitEvidence) {
		return
	}
	auditID, ok := parseIntParam(w, r, "id")
	if !ok {
		return
	}
	controlID, ok := parseIntParam(w, r, "controlId")
	if !ok {
		return
	}
	if !h.requireAssignment(w, r, auditID, controlID) {
		return
	}
	if h.requireControlNotComplete(w, r, auditID, controlID) == nil {
		return
	}
	populationID, ok := h.activePopulationID(w, r, controlID)
	if !ok {
		return
	}
	var req model.PopulationSubmitRequest
	if err := response.DecodeJSON(w, r, &req); err != nil {
		return
	}
	if err := h.svc.ValidatePopulationFolderPath(r.Context(), auditID, controlID, req.FolderPath); err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}

	user := auth.FromContext(r.Context())
	actor := user.Subject

	result, err := h.popSvc.SubmitPopulation(r.Context(), auditID, controlID, populationID, req.FolderPath, req.Attestation, actor)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	statusReq := model.UpdateStatusRequest{Status: "POPULATION_INTERNAL_REVIEW"}
	if err := h.controlSvc.UpdateStatus(r.Context(), auditID, controlID, statusReq, actor); err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	if control, err := h.controlSvc.GetByID(r.Context(), auditID, controlID); err == nil && control != nil {
		h.notify.notifyControlStatusReached(r.Context(), control, "POPULATION_INTERNAL_REVIEW", actor)
	}

	// Best-effort audit-trail attribution: this submission came through the web app.
	recordEvidenceTrail(r.Context(), h.trailSvc, auditID, controlID, 0, actor, channelWebApp, user.Issuer, nil)

	// Fire AI validation — population phase, same fire-and-forget semantics
	// as the evidence submit path (finalizeEvidenceSubmission).
	h.aiValidation.TriggerPopulation(auditID, controlID, populationID, actor, skipAiValidationAllowed(r.Context(), req.SkipAiValidation))

	response.WriteJSONValue(w, http.StatusCreated, result)
}

// canViewPopulation allows: the team (SubmitEvidence), an internal reviewer
// (ReviewEvidence), an org-wide reader (ViewAllAudits, e.g. management),
// the control's assigned auditor (by user id), or ManageControls.
// Unlike the write routes there is no team-assignment (IDOR) check here — this
// mirrors listEvidence/downloadEvidenceFile, which are privilege-gated only.
// Each privilege is checked against control's own team (HasPrivilegeIn), since
// all four can be granted scoped to a single team (module=AUDIT) — the
// unscoped HasPrivilege would let a team-scoped grant view every other team's
// population too.
func canViewPopulation(r *http.Request, control *model.AuditControl) bool {
	ctx := r.Context()
	teamID := 0
	if control.TeamID != nil {
		teamID = *control.TeamID
	}
	if auth.HasPrivilegeIn(ctx, privilege.ManageControls, teamID) ||
		auth.HasPrivilegeIn(ctx, privilege.SubmitEvidence, teamID) ||
		auth.HasPrivilegeIn(ctx, privilege.ReviewEvidence, teamID) ||
		auth.HasPrivilegeIn(ctx, privilege.ViewAllAudits, teamID) {
		return true
	}
	actor := auth.FromContext(ctx)
	return isAuditorOrManager(actor, control.AuditorID)
}

// resolvePopulationUploaders batch-resolves each file's CreatedByName from
// CreatedBy (the uploader's raw uuid), routed to the right identity org via
// CreatedByUserType — a SAMPLE file is uploaded by the auditor, who may be an
// external user, so this cannot use the internal-only LookupAll that
// resolveEvidenceSubmitters gets away with. See resolveCommentAuthors for the
// same batched, typed pattern.
func (h *evidenceHandler) resolvePopulationUploaders(ctx context.Context, files []*model.PopulationFile) {
	uuidTypes := make(map[string]string, len(files))
	for _, f := range files {
		if f.CreatedBy != "" {
			uuidTypes[f.CreatedBy] = f.CreatedByUserType
		}
	}
	if len(uuidTypes) == 0 {
		return
	}
	people := h.directory.LookupAllTyped(ctx, uuidTypes)
	for _, f := range files {
		if f.CreatedBy == "" {
			continue
		}
		p, ok := people[f.CreatedBy]
		switch {
		case ok && strings.TrimSpace(p.DisplayName) != "":
			f.CreatedByName = strings.TrimSpace(p.DisplayName)
		case ok && p.Email != "":
			f.CreatedByName = p.Email
		default:
			f.CreatedByName = f.CreatedBy
		}
	}
}

// withReadURLs computes the backend proxy download URL for each population file.
func withReadURLs(auditID, controlID int, files []*model.PopulationFile) []*model.PopulationFile {
	for _, f := range files {
		url := fmt.Sprintf("/api/v1/audits/%d/controls/%d/population/files/%d/download", auditID, controlID, f.ID)
		f.ReadURL = &url
	}
	return files
}

// listPopulation handles GET /api/v1/audits/{id}/controls/{controlId}/population.
//
// Returns the control's current (latest) population round plus its files split
// into population[] (team-submitted) and sample[] (auditor-selected), the
// auditor's sample note, and the rounds before it with their population files.
// Rejected rounds stay on record but are internal-audience only, like evidence
// (see internalEvidenceViewer): an external auditor gets them stripped, and the
// current round's own files and note too while it is rejected.
func (h *evidenceHandler) listPopulation(w http.ResponseWriter, r *http.Request) {
	auditID, ok := parseIntParam(w, r, "id")
	if !ok {
		return
	}
	controlID, ok := parseIntParam(w, r, "controlId")
	if !ok {
		return
	}
	control, err := h.controlSvc.GetByID(r.Context(), auditID, controlID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	if control == nil {
		response.WriteError(w, http.StatusNotFound, response.ErrMsgNotFound)
		return
	}
	if !canViewPopulation(r, control) {
		response.WriteError(w, http.StatusForbidden, response.ErrMsgForbidden)
		return
	}

	rounds, err := h.popSvc.ListRounds(r.Context(), auditID, controlID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	if len(rounds) == 0 {
		response.WriteError(w, http.StatusNotFound, "no population round found for this control")
		return
	}
	round := rounds[len(rounds)-1]
	includeRejected := internalEvidenceViewer(r, control)

	files, err := h.popSvc.ListFiles(r.Context(), round.ID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}

	view := &model.PopulationView{
		Round:           round,
		PopulationFiles: []*model.PopulationFile{},
		SampleFiles:     []*model.PopulationFile{},
		SampleReference: control.SampleReference,
		EarlierRounds:   []*model.PopulationRoundView{},
	}
	hideCurrent := !includeRejected && model.IsRejectedPopulationStatus(round.Status)
	if hideCurrent {
		masked := *round
		masked.Attestation = nil
		// Status stays masked too, alongside the attestation and files below —
		// otherwise an external auditor reads COMPLIANCE_REJECTED/AUDITOR_REJECTED
		// off the round itself and learns of the internal rejection anyway.
		masked.Status = "PENDING"
		view.Round = &masked
	}
	for _, f := range files {
		switch {
		case strings.EqualFold(f.FileKind, "SAMPLE"):
			view.SampleFiles = append(view.SampleFiles, f)
		case !hideCurrent:
			view.PopulationFiles = append(view.PopulationFiles, f)
		}
	}
	for _, earlier := range rounds[:len(rounds)-1] {
		if !includeRejected && model.IsRejectedPopulationStatus(earlier.Status) {
			continue
		}
		earlierFiles, err := h.popSvc.ListFiles(r.Context(), earlier.ID)
		if err != nil {
			response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
			return
		}
		rv := &model.PopulationRoundView{Round: earlier, PopulationFiles: []*model.PopulationFile{}}
		for _, f := range earlierFiles {
			// An earlier round's sample files belong to a population that was
			// since replaced, so only the team's files are listed.
			if !strings.EqualFold(f.FileKind, "SAMPLE") {
				rv.PopulationFiles = append(rv.PopulationFiles, f)
			}
		}
		view.EarlierRounds = append(view.EarlierRounds, rv)
	}

	// One resolve over every slice, so a person who uploaded in more than one
	// place is looked up once.
	all := append(append([]*model.PopulationFile{}, view.PopulationFiles...), view.SampleFiles...)
	withReadURLs(auditID, controlID, view.PopulationFiles)
	withReadURLs(auditID, controlID, view.SampleFiles)
	for _, rv := range view.EarlierRounds {
		withReadURLs(auditID, controlID, rv.PopulationFiles)
		all = append(all, rv.PopulationFiles...)
	}
	h.resolvePopulationUploaders(r.Context(), all)

	response.WriteJSONValue(w, http.StatusOK, view)
}

// downloadPopulationFile handles
// GET /api/v1/audits/{id}/controls/{controlId}/population/files/{fileId}/download.
// It proxies the file bytes the same way downloadEvidenceFile does — the
// backend reads the blob directly from Azure using its own storage credential.
//
// SubmitEvidence, ReviewEvidence, ManageControls, and ViewAllAudits gate
// access, checked against the file's owning control's own team
// (HasPrivilegeIn) since all four can be granted scoped to a single team
// (module=AUDIT) — the unscoped RequireAnyPrivilege this replaced would let a
// team-scoped grant download every other team's population files too.
// Anyone else falls back to the id-matched auditor of the file's owning
// control (same rule as requireEvidenceFileAccess) — an external auditor holds
// none of the four privileges.
func (h *evidenceHandler) downloadPopulationFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fileID, ok := parseIntParam(w, r, "fileId")
	if !ok {
		return
	}
	f, err := h.popSvc.GetFileByID(ctx, fileID)
	if err != nil {
		response.MapServiceError(ctx, w, err, response.ErrMsgInternal)
		return
	}
	teamID := 0
	if f.TeamID != nil {
		teamID = *f.TeamID
	}
	if !auth.HasPrivilegeIn(ctx, privilege.SubmitEvidence, teamID) &&
		!auth.HasPrivilegeIn(ctx, privilege.ReviewEvidence, teamID) &&
		!auth.HasPrivilegeIn(ctx, privilege.ManageControls, teamID) &&
		!auth.HasPrivilegeIn(ctx, privilege.ViewAllAudits, teamID) {
		actor := auth.FromContext(ctx)
		if !isAuditorOrManager(actor, f.AuditorID) {
			response.WriteError(w, http.StatusForbidden, response.ErrMsgForbidden)
			return
		}
		// External-only path — a rejected round's team files are off limits
		// (see listPopulation). SAMPLE files are the auditor's own upload.
		if !strings.EqualFold(f.FileKind, "SAMPLE") && !h.externalMayReadRoundFile(w, r, f) {
			return
		}
	}
	data, fileName, contentType, err := h.popSvc.DownloadFile(r.Context(), fileID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": fileName})
	if disposition == "" {
		disposition = `attachment; filename="file"`
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", disposition)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) // #nosec G705 -- file served with nosniff + attachment disposition, browser won't execute it inline
}

// externalMayReadRoundFile reports whether an external auditor may read f, a
// POPULATION-kind file: its round must belong to the route's control and not be
// rejected. Writes the 403/error response and returns false otherwise, failing
// closed when the round can't be matched to the route's control.
func (h *evidenceHandler) externalMayReadRoundFile(w http.ResponseWriter, r *http.Request, f *model.PopulationFile) bool {
	auditID, ok := parseIntParam(w, r, "id")
	if !ok {
		return false
	}
	controlID, ok := parseIntParam(w, r, "controlId")
	if !ok {
		return false
	}
	rounds, err := h.popSvc.ListRounds(r.Context(), auditID, controlID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return false
	}
	for _, round := range rounds {
		if round.ID == f.PopulationID {
			if model.IsRejectedPopulationStatus(round.Status) {
				break
			}
			return true
		}
	}
	response.WriteError(w, http.StatusForbidden, response.ErrMsgForbidden)
	return false
}

// teamEditablePopulationStatuses are the round states from which the team may
// still add/remove POPULATION-kind files — before submission, sent back from
// review, or still under internal review (mirrors EVIDENCE_INTERNAL_REVIEW,
// where the team can likewise still add/remove files up until the reviewer
// decides). It locks at COMPLIANCE_APPROVED/AUDITOR-validation stage onward.
var teamEditablePopulationStatuses = map[string]bool{
	"PENDING":             true,
	"SUBMITTED":           true,
	"COMPLIANCE_REJECTED": true,
	"AUDITOR_REJECTED":    true,
}

// requireControlNotComplete loads the control and rejects the request with 409
// if it is COMPLETE — a hard lock on population/evidence file and note
// deletion for everyone, including ManageControls. An admin who needs to
// touch a completed control's records must override its status backward
// first (see useOverrideControlStatus on the frontend); that naturally
// re-opens this gate on whatever earlier status the control lands on, since
// only COMPLETE itself is checked here. Returns the fetched control, or nil
// after writing the error response.
func (h *evidenceHandler) requireControlNotComplete(w http.ResponseWriter, r *http.Request, auditID, controlID int) *model.AuditControl {
	control, err := h.controlSvc.GetByID(r.Context(), auditID, controlID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return nil
	}
	if control == nil {
		response.WriteError(w, http.StatusNotFound, response.ErrMsgNotFound)
		return nil
	}
	if control.Status == "COMPLETE" {
		response.WriteError(w, http.StatusConflict, "records cannot be edited once the control is complete; override the status first")
		return nil
	}
	return control
}

// deletePopulationFile handles
// DELETE /api/v1/audits/{id}/controls/{controlId}/population/files/{fileId}.
//
// Scoped to POPULATION-kind files the team is still actively editing (round not
// yet submitted, or sent back for changes). SAMPLE-kind files are editable by the
// control's assigned auditor while the round is in sampleEligibleStatuses (i.e.
// through SUBMITTED_SAMPLE — it locks once evidence review starts); ManageControls
// can always remove one for an admin correction — except once the control is
// COMPLETE (see requireControlNotComplete), which locks even that.
func (h *evidenceHandler) deletePopulationFile(w http.ResponseWriter, r *http.Request) {
	auditID, ok := parseIntParam(w, r, "id")
	if !ok {
		return
	}
	controlID, ok := parseIntParam(w, r, "controlId")
	if !ok {
		return
	}
	fileID, ok := parseIntParam(w, r, "fileId")
	if !ok {
		return
	}

	file, err := h.popSvc.GetFileByID(r.Context(), fileID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}

	control := h.requireControlNotComplete(w, r, auditID, controlID)
	if control == nil {
		return
	}

	isAdmin := auth.HasPrivilege(r.Context(), privilege.ManageControls)
	if strings.EqualFold(file.FileKind, "SAMPLE") {
		if !isAdmin {
			if !requireAssignedAuditor(w, r, control, privilege.SelectSample) {
				return
			}
			if !sampleEligibleStatuses[control.Status] {
				response.WriteError(w, http.StatusConflict, "sample files can only be edited while the sample is being selected or has just been submitted")
				return
			}
			round, err := h.popSvc.LatestRound(r.Context(), auditID, controlID)
			if err != nil {
				response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
				return
			}
			if round.ID != file.PopulationID {
				response.WriteError(w, http.StatusNotFound, response.ErrMsgNotFound)
				return
			}
		}
	} else {
		if !auth.RequirePrivilege(r.Context(), w, privilege.SubmitEvidence) {
			return
		}
		if !h.requireAssignment(w, r, auditID, controlID) {
			return
		}
		if !isAdmin {
			round, err := h.popSvc.LatestRound(r.Context(), auditID, controlID)
			if err != nil {
				response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
				return
			}
			if round.ID != file.PopulationID {
				response.WriteError(w, http.StatusConflict, "files from an earlier submission can't be changed")
				return
			}
			if !teamEditablePopulationStatuses[round.Status] {
				response.WriteError(w, http.StatusConflict, "population files can only be edited before or after being sent back for changes")
				return
			}
		}
	}

	if err := h.popSvc.DeleteFile(r.Context(), fileID); err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deletePopulationAttestation handles
// DELETE /api/v1/audits/{id}/controls/{controlId}/population/attestation.
//
// Blanks the current round's population-submission note (the "Completed without
// files"/alongside-files attestation shown on the persistent Population
// Submission card) without touching the round's files or status — the same
// team-editable gate as deletePopulationFile's POPULATION-kind branch, since
// this note is written by the same submitPopulation call. Unlike evidence's
// fileless rounds (deleteEvidenceRound), a population round is never deleted
// outright, so there is no whole-round-delete counterpart here, only this
// narrower field clear.
func (h *evidenceHandler) deletePopulationAttestation(w http.ResponseWriter, r *http.Request) {
	auditID, ok := parseIntParam(w, r, "id")
	if !ok {
		return
	}
	controlID, ok := parseIntParam(w, r, "controlId")
	if !ok {
		return
	}

	if h.requireControlNotComplete(w, r, auditID, controlID) == nil {
		return
	}

	isAdmin := auth.HasPrivilege(r.Context(), privilege.ManageControls)
	if !isAdmin {
		if !auth.RequirePrivilege(r.Context(), w, privilege.SubmitEvidence) {
			return
		}
		if !h.requireAssignment(w, r, auditID, controlID) {
			return
		}
	}

	round, err := h.popSvc.LatestRound(r.Context(), auditID, controlID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	if !isAdmin && !teamEditablePopulationStatuses[round.Status] {
		response.WriteError(w, http.StatusConflict, "the population note can only be edited before or after being sent back for changes")
		return
	}

	actor := auth.FromContext(r.Context()).Subject
	if err := h.popSvc.ClearAttestation(r.Context(), round.ID, actor); err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// reviewPopulation handles
// POST /api/v1/audits/{id}/controls/{controlId}/population/review.
//
// Internal reviewer decision on a submitted population: approve advances it to
// auditor validation; reject sends it back to the team, and their resubmission
// starts a new round (see PopulationService.SubmitPopulation).
func (h *evidenceHandler) reviewPopulation(w http.ResponseWriter, r *http.Request) {
	h.decideRound(w, r, decideRoundParams{
		preGate: func(w http.ResponseWriter, r *http.Request) bool {
			return auth.RequireAnyPrivilege(r.Context(), w, privilege.ReviewEvidence, privilege.ManageControls)
		},
		requiredStatus:    "POPULATION_INTERNAL_REVIEW",
		statusConflictMsg: "population can only be reviewed while it is under internal review",
		latestRoundID: func(ctx context.Context, auditID, controlID int) (int, error) {
			round, err := h.popSvc.LatestRound(ctx, auditID, controlID)
			if err != nil {
				return 0, err
			}
			return round.ID, nil
		},
		updateRoundStatus:  h.popSvc.UpdateRoundStatus,
		approveRoundStatus: "COMPLIANCE_APPROVED",
		// Internal-review reject sends the team back to POPULATION_PENDING (the
		// same "team edits and submits" state as the first round), mirroring how
		// EVIDENCE_INTERNAL_REVIEW reject targets EVIDENCE_PENDING rather than a
		// separate clarification state. Only the auditor's validate-stage reject
		// (see validatePopulation below) uses POPULATION_NEED_CLARIFICATION.
		approveControlStatus: "POPULATION_UNDER_VALIDATION",
		rejectRoundStatus:    "COMPLIANCE_REJECTED",
		rejectControlStatus:  "POPULATION_PENDING",
	})
}

// validatePopulation handles
// POST /api/v1/audits/{id}/controls/{controlId}/population/validate.
//
// The assigned auditor's decision on a population that passed internal review:
// approve moves it to the sample phase; reject sends it back to the team, and
// their resubmission starts a new round.
func (h *evidenceHandler) validatePopulation(w http.ResponseWriter, r *http.Request) {
	h.decideRound(w, r, decideRoundParams{
		postGate:          assignedAuditorGate(privilege.ValidateEvidence),
		auditorAction:     true,
		requiredStatus:    "POPULATION_UNDER_VALIDATION",
		statusConflictMsg: "population can only be validated while it is under auditor validation",
		latestRoundID: func(ctx context.Context, auditID, controlID int) (int, error) {
			round, err := h.popSvc.LatestRound(ctx, auditID, controlID)
			if err != nil {
				return 0, err
			}
			return round.ID, nil
		},
		updateRoundStatus:    h.popSvc.UpdateRoundStatus,
		approveRoundStatus:   "APPROVED",
		approveControlStatus: "POPULATION_COMPLETE",
		rejectRoundStatus:    "AUDITOR_REJECTED",
		rejectControlStatus:  "POPULATION_NEED_CLARIFICATION",
	})
}
