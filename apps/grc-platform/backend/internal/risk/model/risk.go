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

// Package model defines the domain types for the Risk Hub module.
package model

import "time"

// Risk represents a GRC risk item, mapping to the `risk` table.
type Risk struct {
	ID                     int       `json:"id"`
	RiskYear               int       `json:"risk_year"`
	SourceRegisterID       int       `json:"source_register_id"`
	RiskQuarter            string    `json:"risk_quarter"`
	RiskCode               string    `json:"risk_code"`
	RiskTitle              string    `json:"risk_title"`
	RiskDescription        string    `json:"risk_description"`
	RiskIdentifiedDate     *string   `json:"risk_identified_date"`
	IdentifiedByType       *string   `json:"identified_by_type"`
	IdentifiedByName       *string   `json:"identified_by_name"`
	AssignerID             int       `json:"assigner_id"`
	OwnerID                int       `json:"owner_id"`
	ManagementApproverID   int       `json:"management_approver_id"`
	ImpactDescription      *string   `json:"impact_description"`
	GrossScoreID           *int      `json:"gross_score_id"`
	TreatmentStrategy      *string   `json:"treatment_strategy"`
	ActionPlanID           *int      `json:"action_plan_id"`
	AssignmentTeamID       int       `json:"assignment_team_id"`
	Progress               *string   `json:"progress"`
	ImplementationDate     *string   `json:"implementation_date"`
	ReassessmentDate       *string   `json:"reassessment_date"`
	ComplianceApprovalBy   *int      `json:"compliance_approval_by"`
	ComplianceApprovalDate *string   `json:"compliance_approval_date"`
	GitIssueURL            *string   `json:"git_issue_url"`
	EmailSubject           *string   `json:"email_subject"`
	Remarks                *string   `json:"remarks"`
	WorkflowStatus         string    `json:"workflow_status"`
	RejectionComment       *string   `json:"rejection_comment"`
	CreatedAt              time.Time `json:"created_at"`
	CreatedBy              string    `json:"created_by"`
	UpdatedAt              time.Time `json:"updated_at"`
	UpdatedBy              string    `json:"updated_by"`
}

// CreateRiskRequest is the payload for POST /api/v1/risks.
// All FK references use integer IDs resolved from the frontend's lookup lists.
// Dates are YYYY-MM-DD strings. Evidence files are uploaded separately after creation.
type CreateRiskRequest struct {
	// Step 1: Basic Information
	Year                   int    `json:"year"`
	Quarter                string `json:"quarter"`
	SourceRegisterID       int    `json:"source_register_id"`
	RiskTitle              string `json:"risk_title"`
	RiskDescription        string `json:"risk_description"`
	ComplianceReferenceIDs []int  `json:"compliance_reference_ids"`
	IdentifiedByType       string `json:"identified_by_type"`
	// IdentifiedByName is ignored when IdentifiedByType is "EMPLOYEE": the
	// server derives it from IdentifiedByEmail via hr_entity instead, so a
	// client cannot attribute a risk to an employee by name alone. It is
	// still the source of truth for EXTERNAL_PERSON and TOOL, which have no
	// directory to verify against.
	IdentifiedByName   *string `json:"identified_by_name,omitempty"`
	IdentifiedByEmail  *string `json:"identified_by_email,omitempty"`
	AssignerID         int     `json:"assigner_id"`
	RiskIdentifiedDate string  `json:"risk_identified_date"`
	// RiskCategoryIDs writes risk_category_reference rows. The schema is
	// genuinely many-to-many (no DB constraint limits this to one row); the
	// Add Risk form only ever sends one today via a single-select dropdown.
	RiskCategoryIDs []int `json:"risk_category_ids"`

	// Step 2: Risk Assessment
	Likelihood         int    `json:"likelihood"`
	Impact             int    `json:"impact"`
	ImpactDescription  string `json:"impact_description"`
	ImplementationDate string `json:"implementation_date"`
	ReassessmentDate   string `json:"reassessment_date"`

	// Step 3: Action Plan
	AssignmentTeamID int `json:"assignment_team_id"`
	OwnerID          int `json:"owner_id"`
	// ManagementApproverID is required when the risk's gross level is HIGH,
	// whatever the treatment strategy, and optional otherwise (0 = none). It
	// names who approves PENDING_MANAGEMENT_APPROVAL, which every HIGH risk
	// passes through. The entity service enforces the HIGH rule, because the
	// level comes from the likelihood/impact lookup there.
	ManagementApproverID  int                       `json:"management_approver_id"`
	ActionOwnerID         int                       `json:"action_owner_id"`
	ActionPlanDescription string                    `json:"action_plan_description"`
	ActionSteps           []CreateActionStepRequest `json:"action_steps"`
	TreatmentStrategy     string                    `json:"treatment_strategy"`
	RiskAcceptor          string                    `json:"risk_acceptor,omitempty"` // CUSTOMER | WSO2; optional
	Progress              string                    `json:"progress,omitempty"`
	GitIssueURL           string                    `json:"git_issue_url,omitempty"`
	EmailSubject          string                    `json:"email_subject"`
	Remarks               string                    `json:"remarks,omitempty"`

	// Register-template fields (RISK_MODULE_DESIGN.md §14). Which are allowed
	// and required depends on the source register's template; the Compliance
	// Entity enforces that and its 400 reaches the client unchanged.
	//   AGGREGATED       → PlatformIDs (at least one)
	//   MANAGED_SERVICES → CustomerID, DeploymentTypeID, ProductIDs and
	//                      Environments (at least one each), and no
	//                      ComplianceReferenceIDs
	PlatformIDs      []int    `json:"platform_ids,omitempty"`
	CustomerID       *int     `json:"customer_id,omitempty"`
	DeploymentTypeID *int     `json:"deployment_type_id,omitempty"`
	ProductIDs       []int    `json:"product_ids,omitempty"`
	Environments     []string `json:"environments,omitempty"` // PRODUCTION | NON_PRODUCTION | DR

	// AICategorySuggestion is set only when the user clicked "Suggest
	// category" on this form before saving — nil if they never did. See
	// model.AICategorySuggestion's doc comment for why this is recorded at
	// save time rather than when the suggestion was generated.
	AICategorySuggestion *AICategorySuggestion `json:"ai_category_suggestion,omitempty"`
	// AILikelihoodSuggestion is the Gross Likelihood suggestion equivalent —
	// set only when the user clicked "Suggest Likelihood" before saving.
	// Creation-only: Gross is immutable once the risk exists (risk.go's
	// needsManagementSignOff comment), so this is the only moment a
	// Likelihood suggestion can ever be recorded against Gross — see
	// AILikelihoodSuggestion's doc comment for the Residual equivalent on
	// CreateAssessmentRequest.
	AILikelihoodSuggestion *AILikelihoodSuggestion `json:"ai_likelihood_suggestion,omitempty"`
	// AIActionPlanSuggestion is set only when the user clicked "Suggest
	// action plan" on the Action Plan step before saving — nil if they never
	// did. See AIActionPlanSuggestion's doc comment for why this is recorded
	// at save time rather than when the suggestion was generated.
	AIActionPlanSuggestion *AIActionPlanSuggestion `json:"ai_action_plan_suggestion,omitempty"`
}

// CreateActionStepRequest represents one step in the action plan.
type CreateActionStepRequest struct {
	Description string `json:"description"`
}

// CreateRiskResponse is returned on successful POST /api/v1/risks.
type CreateRiskResponse struct {
	ID       int    `json:"id"`
	RiskCode string `json:"risk_code"`
}

// NextSequenceIDResponse is returned by GET /api/v1/risks/next-sequence-id.
type NextSequenceIDResponse struct {
	NextSequenceID int `json:"next_sequence_id"`
}

// ListRisksFilter holds query parameters for filtering and paginating the risk
// list. Every multi-value field is OR-matched within itself and AND-matched
// against the other fields (spreadsheet-style column filtering) — an empty
// slice/string means "no restriction on this field".
type ListRisksFilter struct {
	Statuses  []string // workflow_status values to include (empty = all)
	TeamIDs   []int    // source_register_id values to include (empty = all)
	Levels    []string // LOW / MEDIUM / HIGH values to include (empty = all)
	Search    string   // matched against risk_code and risk_title
	RiskTypes []string // NEW / UPDATED values to include (empty = all)
	// TreatmentStrategies filters on treatment_strategy directly — REMEDIATE /
	// ACCEPT / TRANSFER / AVOID / UNSPECIFIED (empty = all).
	TreatmentStrategies []string
	OwnerIDs            []int // owner_id values to include (empty = all)
	// CategoryIDs restricts to risks tagged with any of these Risk Categories
	// (empty = all).
	CategoryIDs []int
	// Register-template filters (empty = all). A risk whose template lacks the
	// field never matches.
	CustomerIDs    []int
	Environments   []string // PRODUCTION / NON_PRODUCTION / DR
	PlatformIDs    []int
	SubmittedFrom  string // created_at >= this date (YYYY-MM-DD); empty = unbounded
	SubmittedTo    string // created_at <= this date (YYYY-MM-DD); empty = unbounded
	DueFrom        string // implementation_date >= this date (YYYY-MM-DD); empty = unbounded
	DueTo          string // implementation_date <= this date (YYYY-MM-DD); empty = unbounded
	DueOverdueOnly bool   // implementation_date < today, regardless of the range above
	// OpenEscalationOnly restricts to risks carrying an unresolved escalation —
	// what the Overdue Risks tab filters on. Deliberately not the ESCALATED
	// status: a commented escalation returns the risk to APPROVED while
	// staying OPEN, so it must appear under Approved Risks and Overdue at once.
	OpenEscalationOnly bool
	// ExcludeOpenEscalation is OpenEscalationOnly's inverse: excludes risks
	// that already carry an unresolved escalation. Set by the overdue-
	// escalation job (job/escalation_job.go) so its search only ever returns
	// risks that can actually succeed at Escalate — a risk already sitting
	// under an OPEN escalation (returned to APPROVED by a comment, per
	// OpenEscalationOnly's note above) fails Escalate's own duplicate guard
	// every time, and since it never leaves APPROVED+overdue on its
	// own, it would otherwise keep re-appearing on page one of every run
	// forever — crowding out genuinely new overdue risks behind it.
	ExcludeOpenEscalation bool
	// EscalationLeadUUID widens rather than narrows: a risk whose open
	// escalation names this uuid as a lead is included even when the scope
	// lists would exclude it. Set automatically from the caller — never
	// client-supplied, or anyone could read any escalated risk.
	EscalationLeadUUID string
	// ActionOwnerID restricts to risks with an action plan owned by this user.
	// Set automatically by the handler for callers who only hold
	// COMPLETE_ACTION_STEPS_RISK (Action Owners) — never client-supplied.
	ActionOwnerID *int
	// ScopeSourceRegisterIDs and ScopeAssignmentTeamIDs scope the caller to the
	// risks they may see, ORed together against DIFFERENT columns:
	//
	//	ScopeSourceRegisterIDs → source_register_id (where it was raised)
	//	ScopeAssignmentTeamIDs → assignment_team_id (where work was routed)
	//
	// Visibility is team-membership based: handleListRisks fills both from the
	// SAME list — every team the caller holds any grant on — so belonging to a
	// team is enough to see a risk raised there or routed there, regardless of
	// which dimension the caller's own grant scopes by. The two fields stay
	// distinct because a caller could in principle be scoped differently per
	// dimension (a by-id visibility check or a future caller might); today's
	// only caller does not exercise that.
	//
	// Both empty means unrestricted, so a caller who needs scoping must never
	// end up with two empty lists — see handleListRisks, which returns an empty
	// page rather than risk that.
	ScopeSourceRegisterIDs []int
	ScopeAssignmentTeamIDs []int
	Limit                  int // rows per page; handler enforces a sensible default and max
	Offset                 int // zero-based row offset
}

// RiskListPage is the paginated response for GET /api/v1/risks.
type RiskListPage struct {
	Items  []*RiskListItem `json:"items"`
	Total  int             `json:"total"`
	Offset int             `json:"offset"`
	Limit  int             `json:"limit"`
}

// RiskListItem is the lightweight DTO returned by GET /api/v1/risks.
// Joins resolve display names so the frontend table needs no secondary fetches.
type RiskListItem struct {
	ID                 int    `json:"id"`
	RiskCode           string `json:"risk_code"`
	RiskTitle          string `json:"risk_title"`
	SourceRegisterName string `json:"source_register_name"`
	RiskLevel          string `json:"risk_level"`
	RiskLevelColor     string `json:"risk_level_color"`
	OwnerName          string `json:"owner_name"`
	AssignerName       string `json:"assigner_name"`
	// *UUID identify each person for name resolution against the identity
	// directory. Not rendered by the client; they exist so the backend can
	// enrich *Name after the data layer stops joining a display_name.
	OwnerUUID    string `json:"-"`
	AssignerUUID string `json:"-"`
	// For matching a risk's named people against a set of platform users. Kept out
	// of the payload: the table shows names, not ids.
	OwnerID              int     `json:"-"`
	AssignerID           int     `json:"-"`
	ManagementApproverID int     `json:"-"`
	WorkflowStatus       string  `json:"workflow_status"`
	RiskType             string  `json:"risk_type"`
	ImplementationDate   *string `json:"implementation_date"`
	RejectionComment     *string `json:"rejection_comment"`
	RejectionStage       *string `json:"rejection_stage"`
	CreatedAt            string  `json:"created_at"`

	// Register-template summary for the register table's template columns.
	// Empty/nil when the risk's template lacks the field.
	RegisterTemplate string   `json:"register_template"`
	CustomerName     *string  `json:"customer_name"`
	Environments     []string `json:"environments"`
	PlatformNames    []string `json:"platform_names"`

	// TreatmentStrategy is for the CSV export only; kept out of the list payload
	// so GET /api/v1/risks is unchanged.
	TreatmentStrategy *string `json:"-"`
}

// RiskDetail is the enriched DTO returned by GET /api/v1/risks/{id}.
// Includes all risk fields, resolved display names, and related entities.
type RiskDetail struct {
	// Core risk fields
	ID                     int     `json:"id"`
	RiskCode               string  `json:"risk_code"`
	RiskYear               int     `json:"risk_year"`
	RiskQuarter            string  `json:"risk_quarter"`
	RiskTitle              string  `json:"risk_title"`
	RiskDescription        string  `json:"risk_description"`
	RiskIdentifiedDate     *string `json:"risk_identified_date"`
	IdentifiedByType       *string `json:"identified_by_type"`
	IdentifiedByName       *string `json:"identified_by_name"`
	AssignerID             int     `json:"assigner_id"`
	OwnerID                int     `json:"owner_id"`
	ManagementApproverID   int     `json:"management_approver_id"`
	ImpactDescription      *string `json:"impact_description"`
	TreatmentStrategy      *string `json:"treatment_strategy"`
	RiskAcceptor           *string `json:"risk_acceptor"` // CUSTOMER | WSO2; nil until recorded
	SourceRegisterID       int     `json:"source_register_id"`
	AssignmentTeamID       int     `json:"assignment_team_id"`
	Progress               *string `json:"progress"`
	ImplementationDate     *string `json:"implementation_date"`
	ReassessmentDate       *string `json:"reassessment_date"`
	GitIssueURL            *string `json:"git_issue_url"`
	EmailSubject           *string `json:"email_subject"`
	Remarks                *string `json:"remarks"`
	WorkflowStatus         string  `json:"workflow_status"`
	RiskType               string  `json:"risk_type"`
	RejectionComment       *string `json:"rejection_comment"`
	RejectionStage         *string `json:"rejection_stage"`
	OwnerFirstApprovedAt   *string `json:"owner_first_approved_at"`
	ComplianceApprovalDate *string `json:"compliance_approval_date"`
	CreatedAt              string  `json:"created_at"`
	UpdatedAt              string  `json:"updated_at"`

	// AssigneesEditableUntil is when this risk's assignee correction window
	// closes (RFC3339), or nil when it is not a migrated risk or the window
	// has already closed. See AssigneeCorrectionDeadline. The client shows
	// Update Assignees only while this is set, and never works the rule out
	// itself.
	AssigneesEditableUntil *string `json:"assignees_editable_until"`

	// Resolved display names
	SourceRegisterName     string  `json:"source_register_name"`
	AssignmentTeamName     string  `json:"assignment_team_name"`
	OwnerName              string  `json:"owner_name"`
	AssignerName           string  `json:"assigner_name"`
	ManagementApproverName string  `json:"management_approver_name"`
	ComplianceApproverName *string `json:"compliance_approver_name"`
	// See RiskListItem: identity for directory resolution, not for the client.
	OwnerUUID              string `json:"-"`
	AssignerUUID           string `json:"-"`
	ManagementApproverUUID string `json:"-"`
	ComplianceApproverUUID string `json:"-"`
	// ActionOwnerName is the action plan owner's display name, filled only for
	// the CSV export (the plan itself carries just an id).
	ActionOwnerName string `json:"-"`
	// CreatedBy is who created the risk — MigrationMarker for a migrated one.
	// Server-side only: the client reads AssigneesEditableUntil instead.
	CreatedBy string `json:"-"`

	// Gross score (from risk_score join) — the original rating assigned at
	// creation, immutable once a risk owner has approved the risk. Used by
	// EditRiskDialog to pre-fill the edit form; do not repurpose for display
	// of the risk's current standing, see EffectiveScore.
	GrossScore *RiskScore `json:"gross_score"`
	// EffectiveScore is the risk's current residual score: the latest
	// reassessment's score when one exists, else the gross score — the same
	// "effective residual score" convention used by the dashboard/analytics
	// repositories. This is what tables and headers should display.
	EffectiveScore *RiskScore `json:"effective_score"`

	// Related entities
	ComplianceReferences []ComplianceReference `json:"compliance_references"`
	RiskCategories       []RiskCategory        `json:"risk_categories"`
	ActionPlan           *ActionPlanDetail     `json:"action_plan"`
	Assessments          []RiskAssessment      `json:"assessments"`

	// Register-template values (RISK_MODULE_DESIGN.md §14), each with its
	// status so an edit form can label an INACTIVE one. Nil/empty when the
	// risk's template lacks the field.
	RegisterTemplate string      `json:"register_template"`
	Customer         *LookupRef  `json:"customer"`
	DeploymentType   *LookupRef  `json:"deployment_type"`
	Products         []LookupRef `json:"products"`
	Platforms        []LookupRef `json:"platforms"`
	Environments     []string    `json:"environments"`

	// EffectivePrivileges is what the caller may do ON THIS RISK — their
	// privileges resolved in its source register, which is the scope every
	// authority check on a risk is relative to.
	//
	// It exists so the UI can render action buttons truthfully. GET
	// /me/privileges returns the UNION across all of a caller's grants, which
	// is the right answer for nav ("should this tab exist") and the wrong one
	// here: a user who is Risk Owner in one register and a read-only member of
	// another would be shown an Approve button on every risk in both, and get a
	// 403 on half of them.
	//
	// Deliberately computed server-side rather than letting the client work it
	// out from a grant list. The access rule has exactly one implementation,
	// and it is not in the browser.
	//
	// Never populated on list responses — only on a single risk — because it is
	// meaningless without a specific register in hand.
	EffectivePrivileges []string `json:"effective_privileges"`

	// PendingLikelihoodSuggestion is set when this risk has an unresolved
	// (SUGGESTED, not yet accepted or overridden) LIKELIHOOD suggestion on
	// record — written either by the quarterly re-check sweep finding the
	// evidence has moved, or (in principle) a suggestion shown but never
	// acted on. The UI surfaces this as an in-page "this risk's score may
	// need reassessment" indicator — the doc's "reminder," reworked as a
	// query against the existing suggestion table rather than an email (see
	// docs/plans/auto-categorisation-plan.md). Never populated on list
	// responses, same reasoning as EffectivePrivileges.
	PendingLikelihoodSuggestion *Suggestion `json:"pending_likelihood_suggestion,omitempty"`
}

// MigrationMarker is the created_by the risk register migration tool
// (operations/risk-register-migration) writes on every risk it creates. It is
// how a migrated risk is recognised; no user's created_by can collide with it,
// since those are user uuids.
const MigrationMarker = "risk-sheet-migration"

// AssigneeCorrectionWindow is how long after creation a migrated risk's
// people and assignment team stay correctable in any status, including
// CLOSED. Deliberately hard-coded: see RISK_MODULE_DESIGN.md §7, Assignee
// correction rule.
const AssigneeCorrectionWindow = 14 * 24 * time.Hour

// AssigneeCorrectionDeadline returns when a risk's assignee correction window
// closes, or nil when the risk was not created by the migration tool or the
// window has already closed at now. It is the only implementation of the
// rule: RiskDetail.AssigneesEditableUntil and the 409 on
// PATCH /risks/{id}/assignees both come from it.
func AssigneeCorrectionDeadline(createdBy string, createdOn, now time.Time) *time.Time {
	if createdBy != MigrationMarker {
		return nil
	}
	deadline := createdOn.Add(AssigneeCorrectionWindow)
	if !now.Before(deadline) {
		return nil
	}
	return &deadline
}

// ActionPlanDetail is ActionPlan with its steps embedded, used inside RiskDetail.
type ActionPlanDetail struct {
	ID            int              `json:"id"`
	ActionOwnerID *int             `json:"action_owner_id"`
	Description   *string          `json:"description"`
	Status        string           `json:"status"`
	PlanType      string           `json:"plan_type"`
	Steps         []ActionPlanStep `json:"steps"`
}

// UpdateRiskRequest is the payload for PUT /api/v1/risks/{id}.
// Three fields trigger PENDING_AMENDMENT when changed on an APPROVED risk:
//   - ImplementationDate
//   - EmailSubject
//   - ActionSteps
//
// All other fields are free-edit and do not affect workflow status.
type UpdateRiskRequest struct {
	RiskTitle          string `json:"risk_title"`
	RiskDescription    string `json:"risk_description"`
	RiskIdentifiedDate string `json:"risk_identified_date,omitempty"`
	// IdentifiedByType empty means "leave Identified By unchanged" (matching
	// the repository's COALESCE-on-empty convention for these two columns).
	// When set to "EMPLOYEE", IdentifiedByName is ignored in favour of a
	// server-side lookup of IdentifiedByEmail — see CreateRiskRequest.
	IdentifiedByType       string  `json:"identified_by_type,omitempty"`
	IdentifiedByName       *string `json:"identified_by_name,omitempty"`
	IdentifiedByEmail      *string `json:"identified_by_email,omitempty"`
	AssignerID             *int    `json:"assigner_id,omitempty"`
	OwnerID                *int    `json:"owner_id,omitempty"`
	ManagementApproverID   *int    `json:"management_approver_id,omitempty"`
	ImpactDescription      string  `json:"impact_description"`
	ComplianceReferenceIDs []int   `json:"compliance_reference_ids"`
	RiskCategoryIDs        []int   `json:"risk_category_ids"`
	Progress               string  `json:"progress,omitempty"`
	GitIssueURL            string  `json:"git_issue_url,omitempty"`
	Remarks                string  `json:"remarks,omitempty"`
	TreatmentStrategy      string  `json:"treatment_strategy,omitempty"`
	RiskAcceptor           string  `json:"risk_acceptor,omitempty"` // CUSTOMER | WSO2; empty leaves it unchanged
	AssignmentTeamID       *int    `json:"assignment_team_id,omitempty"`
	ActionPlanDescription  string  `json:"action_plan_description,omitempty"`
	ActionOwnerID          *int    `json:"action_owner_id,omitempty"`

	// RESTRICTED — trigger PENDING_AMENDMENT if changed on an APPROVED risk
	ImplementationDate string                    `json:"implementation_date,omitempty"`
	EmailSubject       string                    `json:"email_subject"`
	ActionSteps        []UpdateActionStepRequest `json:"action_steps,omitempty"`

	// Full-edit only (editable before risk owner approval)
	ReassessmentDate string `json:"reassessment_date,omitempty"`
	GrossScoreID     *int   `json:"gross_score_id,omitempty"`

	// Register-template fields, also full-edit only. Nil leaves a field
	// untouched; a non-nil list is the complete new set. There is
	// deliberately no customer: it is part of the risk code and never changes.
	PlatformIDs      []int    `json:"platform_ids,omitempty"`
	DeploymentTypeID *int     `json:"deployment_type_id,omitempty"`
	ProductIDs       []int    `json:"product_ids,omitempty"`
	Environments     []string `json:"environments,omitempty"`

	// AICategorySuggestion is set only when the user clicked "Suggest
	// category" on this form before saving — nil if they never did. See
	// model.AICategorySuggestion's doc comment for why this is recorded at
	// save time rather than when the suggestion was generated.
	AICategorySuggestion *AICategorySuggestion `json:"ai_category_suggestion,omitempty"`
}

// LookupRef is a register-template lookup value (platform, customer, product
// or deployment type) as it appears on one risk.
type LookupRef struct {
	ID     int     `json:"id"`
	Name   string  `json:"name"`
	Code   *string `json:"code,omitempty"` // customers only
	Status string  `json:"status"`         // ACTIVE | INACTIVE
	// ParentID is set on a sub-platform: the platform it sits under.
	ParentID *int `json:"parent_id,omitempty"`
}

// UpdateAssigneesRequest is the payload for PATCH /api/v1/risks/{id}/assignees,
// the assignee correction on a migrated risk (see AssigneeCorrectionDeadline).
// A nil field is left as it is.
type UpdateAssigneesRequest struct {
	AssignerID           *int `json:"assigner_id,omitempty"`
	OwnerID              *int `json:"owner_id,omitempty"`
	ManagementApproverID *int `json:"management_approver_id,omitempty"`
	AssignmentTeamID     *int `json:"assignment_team_id,omitempty"`
	ActionOwnerID        *int `json:"action_owner_id,omitempty"`
}

// UpdateActionStepRequest is one step inside UpdateRiskRequest.ActionSteps.
type UpdateActionStepRequest struct {
	ID          *int   `json:"id,omitempty"`
	Description string `json:"description"`
}

// RejectRiskRequest carries the mandatory rejection comment.
type RejectRiskRequest struct {
	RejectionComment string `json:"rejection_comment"`
}

// EscalateRiskRequest carries escalation details.
type EscalateRiskRequest struct {
	EscalatedTo int    `json:"escalated_to"`
	Reason      string `json:"reason"`
}

// TODO: escalation — for MEDIUM/HIGH risks past their implementation_date deadline,
// compliance can escalate to management via POST /api/v1/risks/{id}/escalate.
// Answered by a comment from the risk's Management Approver (HIGH) or a
// line manager (MEDIUM/LOW), which returns it to the assigner. See the
// risk_escalation table.

// NeedsManagementSignOff reports whether the risk routes through its Management
// Approver, at both management stages (entering remediation and closure).
//
// Every HIGH risk does, whatever its treatment strategy. "HIGH" means HIGH at
// creation (gross) or HIGH now (the effective score): gross alone would let a
// reassessment that lowers the level route a risk around the approver named
// for it, and the effective score alone would miss a risk reassessed up to
// HIGH, which the reassessment requires an approver for.
//
// A HIGH risk with no approver on record cannot happen (creation and
// reassessment both require one), but if it ever did, routing it to a
// stage nobody can act on would strand it, so it skips management instead.
func (d *RiskDetail) NeedsManagementSignOff() bool {
	isHigh := func(s *RiskScore) bool { return s != nil && s.RiskLevel == "HIGH" }
	return (isHigh(d.GrossScore) || isHigh(d.EffectiveScore)) && d.ManagementApproverID > 0
}
