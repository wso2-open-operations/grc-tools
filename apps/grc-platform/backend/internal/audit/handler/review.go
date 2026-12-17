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
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/service"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/response"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/auth"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

// maxRejectionCommentLength caps a rejection reason (characters). Far below
// the TEXT column's byte limit even at 4 bytes per character.
const maxRejectionCommentLength = 2000

// isAuditorOrManager reports whether actor is the control's assigned auditor
// (auditorID is control.auditor_id) or an External Auditor Admin who manages
// that auditor. The single place the managed-auditor rule lives: every gate
// that used to compare auditorID to actor.UserID alone goes through here, so
// an admin sees and acts on exactly the controls the entity's scope SQL
// returns for them. With no managed auditors this is the old equality check.
func isAuditorOrManager(actor *auth.UserInfo, auditorID *int) bool {
	if actor == nil || auditorID == nil {
		return false
	}
	return *auditorID == actor.UserID || managesAuditor(actor, *auditorID)
}

// managesAuditor reports whether actor administers auditorID — the
// managed-auditor half of isAuditorOrManager, also what marks an action as
// taken on that auditor's behalf.
func managesAuditor(actor *auth.UserInfo, auditorID int) bool {
	if actor == nil {
		return false
	}
	return slices.Contains(actor.ManagedAuditorIDs, auditorID)
}

// onBehalfOfContext returns ctx marked so every audit_trail row written
// through it records that actor acted on behalf of control's auditor — only
// when actor is not that auditor, does not bypass via ManageControls, and
// manages them. Otherwise ctx is returned unchanged, so a normal auditor, a
// ManageControls admin, or a deployment with no managed auditors writes
// exactly the rows it did before.
//
// Call it after the assigned-auditor gate has passed, on the ctx handed to
// the service calls that write the trail.
func onBehalfOfContext(ctx context.Context, control *model.AuditControl) context.Context {
	if control == nil || control.AuditorID == nil || auth.HasPrivilege(ctx, privilege.ManageControls) {
		return ctx
	}
	actor := auth.FromContext(ctx)
	if actor == nil || *control.AuditorID == actor.UserID {
		return ctx
	}
	for i, id := range actor.ManagedAuditorIDs {
		if id != *control.AuditorID {
			continue
		}
		uuid := ""
		if i < len(actor.ManagedAuditorUUIDs) {
			uuid = actor.ManagedAuditorUUIDs[i]
		}
		return service.WithOnBehalfOf(ctx, service.OnBehalfOf{UserID: id, UUID: uuid})
	}
	return ctx
}

// requireAssignedAuditor authorizes population-validation, sample-selection, and
// evidence-validation actions to the control's assigned auditor POC only —
// matched by the caller's own resolved user.id against control.AuditorID (or,
// for an External Auditor Admin, one of the auditors they manage) —
// since those are external-auditor decisions, not internal-reviewer ones.
//
// requiredPriv is the auditor privilege for the action — AUDIT_VALIDATE_EVIDENCE
// for the validate endpoints, AUDIT_SELECT_SAMPLE for the sample endpoints. It
// layers on top of the assigned-auditor scope: the caller must both
// hold the privilege AND be the control's assigned auditor. Requiring the
// specific privilege (stronger than the old baseline ViewAudits check) also
// stops a token with zero auditor grants from acting by an auditor_id coincidence.
//
// ManageControls holders bypass the scope check, consistent with requireAssignment
// elsewhere: they already have full read/write over all audit data.
func requireAssignedAuditor(w http.ResponseWriter, r *http.Request, control *model.AuditControl, requiredPriv string) bool {
	if auth.HasPrivilege(r.Context(), privilege.ManageControls) {
		return true
	}
	if !auth.RequirePrivilege(r.Context(), w, requiredPriv) {
		return false
	}
	actor := auth.FromContext(r.Context())
	if !isAuditorOrManager(actor, control.AuditorID) {
		response.WriteError(w, http.StatusForbidden, response.ErrMsgForbidden)
		return false
	}
	return true
}

// assignedAuditorGate adapts requireAssignedAuditor to the decideRound postGate
// signature, binding the auditor privilege the action requires.
func assignedAuditorGate(requiredPriv string) func(http.ResponseWriter, *http.Request, *model.AuditControl) bool {
	return func(w http.ResponseWriter, r *http.Request, control *model.AuditControl) bool {
		return requireAssignedAuditor(w, r, control, requiredPriv)
	}
}

// decideRoundParams configures decideRound for one of the four review/validate
// endpoints (evidence or population, at either the internal-review or the
// auditor-validation stage). The four handlers differ only in these fields —
// everything else (fetch control, guard status, decode the decision, fetch
// the round, commit round status then control status in that order) lives
// once in decideRound, so that order can't silently diverge between evidence
// and population again. A rejected round's files are never auto-cleared —
// they stay on record (visible/deletable, same as evidence) so the team can
// see what was rejected and clean it up themselves before resubmitting.
type decideRoundParams struct {
	// preGate runs before the control is fetched — for checks that don't need
	// it (the internal reviewer's plain privilege check). nil to skip.
	preGate func(w http.ResponseWriter, r *http.Request) bool
	// postGate runs after the control is fetched — for checks that need it
	// (requireAssignedAuditor, keyed on control.AuditorID). nil to skip.
	postGate func(w http.ResponseWriter, r *http.Request, control *model.AuditControl) bool
	// auditorAction marks the endpoint as an auditor-gated decision, so a
	// managed-auditor admin's trail rows carry the on-behalf-of auditor. Left
	// false for the internal-reviewer endpoints, where the actor is never
	// acting for an auditor even if they also manage one.
	auditorAction bool

	requiredStatus    string // the control.Status this action is only valid from
	statusConflictMsg string

	latestRoundID     func(ctx context.Context, auditID, controlID int) (int, error)
	updateRoundStatus func(ctx context.Context, roundID int, status, updatedBy string) error

	approveRoundStatus, approveControlStatus string
	rejectRoundStatus, rejectControlStatus   string
}

// decideRound implements the shared shape of an internal-review or
// auditor-validation decision: gate → fetch control → guard status → decode
// APPROVE/REJECT → fetch the latest round → commit round status → commit
// control status → (reject only) best-effort file cleanup → respond.
func (h *evidenceHandler) decideRound(w http.ResponseWriter, r *http.Request, p decideRoundParams) {
	if p.preGate != nil && !p.preGate(w, r) {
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
	control, err := h.controlSvc.GetByID(r.Context(), auditID, controlID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	if control == nil {
		response.WriteError(w, http.StatusNotFound, response.ErrMsgNotFound)
		return
	}
	if p.postGate != nil && !p.postGate(w, r, control) {
		return
	}
	if control.Status != p.requiredStatus {
		response.WriteError(w, http.StatusConflict, p.statusConflictMsg)
		return
	}
	req, ok := decodeReviewDecision(w, r)
	if !ok {
		return
	}
	// Every rejection — internal review or auditor validation, evidence or
	// population — must say why, so the team knows what to fix. Checked before
	// any state is written.
	if req.Decision == "REJECT" &&
		(req.Comment == nil || strings.TrimSpace(*req.Comment) == "") {
		response.WriteError(w, http.StatusBadRequest, "a comment is required when rejecting")
		return
	}
	// Bounded so an over-long reason is a clean 400 up front, not a failed
	// control update after the round status was already written.
	if req.Comment != nil && utf8.RuneCountInString(*req.Comment) > maxRejectionCommentLength {
		response.WriteError(w, http.StatusBadRequest,
			fmt.Sprintf("comment must be at most %d characters", maxRejectionCommentLength))
		return
	}
	// ctx carries the on-behalf-of marker for the trail rows below; everything
	// else about the request context is unchanged.
	ctx := r.Context()
	if p.auditorAction {
		ctx = onBehalfOfContext(ctx, control)
	}

	roundID, err := p.latestRoundID(r.Context(), auditID, controlID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}

	actor := auth.FromContext(r.Context()).Subject
	roundStatus, controlStatus := p.approveRoundStatus, p.approveControlStatus
	reject := req.Decision == "REJECT"
	if reject {
		roundStatus, controlStatus = p.rejectRoundStatus, p.rejectControlStatus
	}
	if err := p.updateRoundStatus(r.Context(), roundID, roundStatus, actor); err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	statusReq := model.UpdateStatusRequest{Status: controlStatus, Comment: req.Comment}
	if err := h.controlSvc.UpdateStatus(ctx, auditID, controlID, statusReq, actor); err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}
	if reject {
		h.recordRejectionComment(r.Context(), auditID, controlID, req.Comment, !p.auditorAction, actor)
		h.notify.notifyResubmission(r.Context(), control, controlStatus, req.Comment, actor)
	} else {
		h.notify.notifyControlStatusReached(r.Context(), control, controlStatus, actor)
	}
	response.WriteJSONValue(w, http.StatusOK, map[string]any{"status": controlStatus})
}

// recordRejectionComment copies a rejection's reason into the control's comment
// thread, authored by the person who rejected. An internal reviewer's reason is
// internal-only (internal reviewers' comments must never reach an external
// auditor); an auditor's is visible to the team, who must act on it.
//
// Best-effort, like the audit-trail row: the status change is already committed
// and the reason is also on the trail and in the resubmission email, so a
// failure here is logged rather than reported as a failed rejection. Calls the
// service directly rather than the comment endpoint, so it sends no separate
// comment-added email on top of the resubmission one.
func (h *evidenceHandler) recordRejectionComment(ctx context.Context, auditID, controlID int, comment *string, internal bool, actor string) {
	if h.commentSvc == nil || comment == nil {
		return
	}
	text := strings.TrimSpace(*comment)
	if text == "" {
		return
	}
	if _, err := h.commentSvc.Add(ctx, auditID, controlID, model.AddCommentRequest{Content: text}, internal, actor); err != nil {
		slog.ErrorContext(ctx, "failed to record rejection comment", "auditId", auditID, "controlId", controlID, "err", err)
	}
}

// decodeReviewDecision reads {"decision":"APPROVE"|"REJECT","comment":"..."} and
// normalizes decision to upper case. Writes a 400 and returns ok=false on a
// missing body or an unrecognized decision value.
func decodeReviewDecision(w http.ResponseWriter, r *http.Request) (model.ReviewDecisionRequest, bool) {
	var req model.ReviewDecisionRequest
	if err := response.DecodeJSON(w, r, &req); err != nil {
		return req, false
	}
	req.Decision = strings.ToUpper(req.Decision)
	if req.Decision != "APPROVE" && req.Decision != "REJECT" {
		response.WriteError(w, http.StatusBadRequest, `decision must be "APPROVE" or "REJECT"`)
		return req, false
	}
	return req, true
}
