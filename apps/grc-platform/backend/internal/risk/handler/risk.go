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
	"strconv"
	"strings"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/apierror"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/response"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/auth"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/emailer"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

// handleNextSequenceID serves GET /api/v1/risks/next-sequence-id.
// Required query params: source_register_id, year, quarter; customer_id too
// for a Managed Services register.
// Returns a preview of the next available sequence number for the risk code.
// This does not reserve the number — the actual code is assigned atomically on POST.
func (d *Deps) handleNextSequenceID(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	sourceRegisterIDStr := q.Get("source_register_id")
	yearStr := q.Get("year")
	quarter := q.Get("quarter")

	if sourceRegisterIDStr == "" || yearStr == "" || quarter == "" {
		response.WriteError(w, http.StatusBadRequest, "source_register_id, year, and quarter are required")
		return
	}

	sourceRegisterID, err := strconv.Atoi(sourceRegisterIDStr)
	if err != nil || sourceRegisterID <= 0 {
		response.WriteError(w, http.StatusBadRequest, "source_register_id must be a positive integer")
		return
	}

	// Scoped to the register being previewed, so this cannot be used to probe
	// the sequence position of a register the caller may not create in. Like
	// handleCreateRisk, the check has to follow parsing rather than lead the
	// handler, because the register arrives as a parameter.
	if !auth.RequirePrivilegeIn(r.Context(), w, privilege.CreateRisk, sourceRegisterID) {
		return
	}

	year, err := strconv.Atoi(yearStr)
	if err != nil || year < 2000 {
		response.WriteError(w, http.StatusBadRequest, "year must be a valid 4-digit year")
		return
	}

	// customer_id is required for a Managed Services register, whose risk
	// codes count per customer, and rejected for any other — by the entity,
	// whose 400 passes through. Here it only has to be a positive integer.
	var customerID *int
	if raw := q.Get("customer_id"); raw != "" {
		c, err := strconv.Atoi(raw)
		if err != nil || c <= 0 {
			response.WriteError(w, http.StatusBadRequest, "customer_id must be a positive integer")
			return
		}
		customerID = &c
	}

	nextID, err := d.Risk.NextSequenceID(r.Context(), sourceRegisterID, customerID)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}

	response.WriteJSONValue(w, http.StatusOK, model.NextSequenceIDResponse{NextSequenceID: nextID})
}

// handleCreateRisk serves POST /api/v1/risks.
// Atomically generates a risk code, creates the risk, action plan, steps,
// compliance references, and change log entry inside a single DB transaction.
func (d *Deps) handleCreateRisk(w http.ResponseWriter, r *http.Request) {
	user := auth.FromContext(r.Context())
	if user == nil {
		response.WriteError(w, http.StatusUnauthorized, response.ErrMsgUnauthorized)
		return
	}
	var req model.CreateRiskRequest
	if err := response.DecodeJSON(w, r, &req); err != nil {
		return
	}

	if err := validateCreateRiskRequest(req); err != nil {
		response.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	// The scoped check runs AFTER decoding, unavoidably: the register being
	// created in is a body field, so it is not known any earlier. This is the
	// one handler whose authorisation cannot sit at the top with the others,
	// which makes it the easiest place to leave an unscoped check by habit.
	if !auth.RequirePrivilegeIn(r.Context(), w, privilege.CreateRisk, req.SourceRegisterID) {
		return
	}

	if req.IdentifiedByType == model.IdentifiedByEmployee {
		name, err := d.resolveIdentifiedByEmployee(r.Context(), *req.IdentifiedByEmail)
		if err != nil {
			response.MapServiceError(r.Context(), w, err, "Unable to verify the identifying employee. Please try again.")
			return
		}
		req.IdentifiedByName = &name
	} else if req.IdentifiedByType == model.IdentifiedByExternalPerson || req.IdentifiedByType == model.IdentifiedByTool {
		trimmed := strings.TrimSpace(*req.IdentifiedByName)
		req.IdentifiedByName = &trimmed
	}

	createdBy := user.Subject
	result, err := d.Risk.Create(r.Context(), req, createdBy)
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}

	// Advisory only — the risk is already saved successfully at this point,
	// so a failure here is logged, never returned to the caller as an error.
	if err := d.CategorySuggestion.RecordDecision(r.Context(), result.ID, req.AICategorySuggestion, req.RiskCategoryIDs, createdBy); err != nil {
		slog.Error("record category suggestion decision", "risk_id", result.ID, "err", err)
	}
	// Skipped when the feature is off: nothing was suggested, and the pending
	// lookup inside RecordDecision would only add an entity call to every save.
	if d.LikelihoodSuggestionEnabled {
		if err := d.LikelihoodSuggestion.RecordDecision(r.Context(), result.ID, req.AILikelihoodSuggestion, req.Likelihood, createdBy); err != nil {
			slog.Error("record likelihood suggestion decision", "risk_id", result.ID, "err", err)
		}
	}
	if err := d.ActionPlanSuggestion.RecordDecision(r.Context(), result.ID, req.AIActionPlanSuggestion, createdBy); err != nil {
		slog.Error("record action plan suggestion decision", "risk_id", result.ID, "err", err)
	}

	// The entity already writes a bare CREATE row inside the same transaction
	// that creates the risk; this adds the SUBMIT that follows it, since a risk
	// is born already awaiting owner approval.
	d.recordEvent(r.Context(), result.ID, createdBy, model.HistorySubmit, model.HistoryDetails{
		To: model.StatusPendingOwnerApproval,
	})
	// The risk owner is notified by name; compliance admins are a role,
	// resolved separately — see notifyComplianceAdmins.
	d.notifyRiskEvent(emailer.EventCreated, result.ID, []int{req.OwnerID}, createdBy, "")
	d.notifyComplianceAdmins(emailer.EventCreated, result.ID, req.SourceRegisterID, createdBy, "")

	w.Header().Set("Location", fmt.Sprintf("/api/v1/risks/%d", result.ID))
	response.WriteJSONValue(w, http.StatusCreated, result)
}

// validateCreateRiskRequest performs business validation on the incoming payload.
func validateCreateRiskRequest(req model.CreateRiskRequest) error {
	if req.RiskTitle == "" {
		return errorf("risk_title is required")
	}
	if req.RiskDescription == "" {
		return errorf("risk_description is required")
	}
	if req.RiskIdentifiedDate == "" {
		return errorf("risk_identified_date is required")
	}
	if req.ImpactDescription == "" {
		return errorf("impact_description is required")
	}
	if req.ImplementationDate == "" {
		return errorf("implementation_date is required")
	}
	if req.ReassessmentDate == "" {
		return errorf("reassessment_date is required")
	}
	if req.SourceRegisterID <= 0 {
		return errorf("source_register_id is required")
	}
	if req.AssignmentTeamID <= 0 {
		return errorf("assignment_team_id is required")
	}
	if req.AssignerID <= 0 {
		return errorf("assigner_id is required")
	}
	if req.OwnerID <= 0 {
		return errorf("owner_id is required")
	}
	// management_approver_id is required only for a HIGH risk. The level comes
	// from the likelihood/impact lookup, so the entity service enforces it.
	if req.ActionOwnerID <= 0 {
		return errorf("action_owner_id is required")
	}
	if req.Year < 2000 || req.Year > 2100 {
		return errorf("year must be a 4-digit year between 2000 and 2100")
	}
	switch req.Quarter {
	case "Q1", "Q2", "Q3", "Q4":
	default:
		return errorf("quarter must be Q1, Q2, Q3, or Q4")
	}
	if req.Likelihood < 1 || req.Likelihood > 3 {
		return errorf("likelihood must be 1, 2, or 3")
	}
	if req.Impact < 1 || req.Impact > 3 {
		return errorf("impact must be 1, 2, or 3")
	}
	if req.EmailSubject == "" {
		return errorf("email_subject is required")
	}
	if req.TreatmentStrategy == "" {
		return errorf("treatment_strategy is required")
	}
	if req.RiskAcceptor != "" && !model.IsValidRiskAcceptor(req.RiskAcceptor) {
		return errorf("risk_acceptor must be %s or %s", model.RiskAcceptorCustomer, model.RiskAcceptorWSO2)
	}
	if len(req.ActionSteps) == 0 {
		return errorf("at least one action step is required")
	}
	for i, step := range req.ActionSteps {
		if step.Description == "" {
			return errorf("action step %d description is required", i+1)
		}
	}
	switch req.IdentifiedByType {
	case model.IdentifiedByEmployee:
		// IdentifiedByName is deliberately not checked here: it is never
		// trusted for EMPLOYEE and gets overwritten from hr_entity once this
		// validation passes — see handleCreateRisk.
		if req.IdentifiedByEmail == nil || strings.TrimSpace(*req.IdentifiedByEmail) == "" {
			return errorf("identified_by_email is required when identified_by_type is %s", model.IdentifiedByEmployee)
		}
	case model.IdentifiedByExternalPerson, model.IdentifiedByTool:
		if req.IdentifiedByName == nil || strings.TrimSpace(*req.IdentifiedByName) == "" {
			return errorf("identified_by_name is required when identified_by_type is %s", req.IdentifiedByType)
		}
	default:
		return errorf("identified_by_type must be %s, %s, or %s", model.IdentifiedByEmployee, model.IdentifiedByExternalPerson, model.IdentifiedByTool)
	}
	return nil
}

// resolveIdentifiedByEmployee verifies email against hr_entity and returns
// their canonical display name. Used by both handleCreateRisk and
// handleUpdateRisk so identified_by_name is always derived server-side for
// identified_by_type=EMPLOYEE, never taken from the request body — a client
// cannot attribute a risk to an employee it hasn't proven exists.
func (d *Deps) resolveIdentifiedByEmployee(ctx context.Context, email string) (string, error) {
	opt, err := d.Employee.Resolve(ctx, strings.TrimSpace(email))
	if err != nil {
		return "", err
	}
	if opt == nil {
		return "", &apierror.Error{
			StatusCode: http.StatusUnprocessableEntity,
			Body:       "identified_by_email does not match an active WSO2 employee",
		}
	}
	return opt.Name, nil
}
