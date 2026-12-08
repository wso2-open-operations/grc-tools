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

// Package repository defines the data-access contracts for the Risk Hub module.
//
// Every contract here is implemented against the Compliance Entity; the module
// holds no database handle. The dashboard and analytics payloads have no
// contract here at all — the entity assembles them and the services pass them
// through, so there is nothing for this package to describe.
package repository

import (
	"context"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
)

// RiskRepository is the data-access contract for risk records.
type RiskRepository interface {
	List(ctx context.Context, filter model.ListRisksFilter) (*model.RiskListPage, error)
	GetByID(ctx context.Context, id int) (*model.RiskDetail, error)
	// GetWorkflowStatus is a lightweight single-column fetch for callers that only
	// need to guard a workflow transition, avoiding GetByID's full join + related-entity queries.
	GetWorkflowStatus(ctx context.Context, id int) (string, error)
	Create(ctx context.Context, req model.CreateRiskRequest, createdBy string) (*model.CreateRiskResponse, error)
	Update(ctx context.Context, id int, req model.UpdateRiskRequest, updatedBy string) error
	// UpdateAssignees applies an assignee correction to a migrated risk inside
	// its correction window, in any status; 409 once the window has closed.
	UpdateAssignees(ctx context.Context, id int, req model.UpdateAssigneesRequest, updatedBy string) error
	// TransitionStatus atomically moves a risk from fromStatus to toStatus using a
	// conditional UPDATE (WHERE workflow_status = fromStatus). Returns 409 when 0 rows
	// are affected, meaning another request already changed the status concurrently.
	TransitionStatus(ctx context.Context, id int, fromStatus, toStatus, updatedBy string) error
	// RejectTransition atomically writes the rejection comment and stage and moves the
	// status to PENDING_REVISION in a single UPDATE (inherently atomic, no transaction needed).
	RejectTransition(ctx context.Context, id int, comment, stage, fromStatus, updatedBy string) error
	// ResubmitTransition atomically clears rejection info and advances the status from
	// PENDING_REVISION to toStatus in a single UPDATE.
	ResubmitTransition(ctx context.Context, id int, fromStatus, toStatus, updatedBy string) error
	SetRiskType(ctx context.Context, id int, riskType, updatedBy string) error
	SetOwnerFirstApprovedAt(ctx context.Context, id int, updatedBy string) error
	NextSequenceID(ctx context.Context, sourceRegisterID int, customerID *int) (int, error)
}

// RiskAssessmentRepository is the data-access contract for residual risk assessments.
type RiskAssessmentRepository interface {
	Create(ctx context.Context, riskID int, req model.CreateAssessmentRequest, assessedBy string) (*model.RiskAssessment, error)
	ListByRiskID(ctx context.Context, riskID int) ([]model.RiskAssessment, error)
}

// TeamRepository is the data-access contract for risk teams.
type TeamRepository interface {
	List(ctx context.Context, filter model.ListTeamsFilter) ([]*model.Team, error)
	Create(ctx context.Context, req model.CreateTeamRequest, createdBy string) (*model.Team, error)
	Update(ctx context.Context, id int, req model.UpdateTeamRequest, updatedBy string) error
}

// RiskScoreRepository is the data-access contract for risk score configurations.
// Read-only: the score matrix is reference data, seeded and edited out of band.
// Create and Update were declared here but never routed and never implemented —
// the service stubs returned nil without calling them — so they were dropped
// rather than migrated. The Compliance Entity likewise exposes only a read.
type RiskScoreRepository interface {
	List(ctx context.Context) ([]*model.RiskScore, error)
}

// ActionPlanRepository is the data-access contract for action plans and steps.
type ActionPlanRepository interface {
	List(ctx context.Context, riskID int) ([]*model.ActionPlan, error)
	GetByID(ctx context.Context, planID int) (*model.ActionPlan, error)
	Create(ctx context.Context, riskID int, req model.CreateActionPlanRequest, createdBy string) (*model.ActionPlan, error)
	ListSteps(ctx context.Context, planID int) ([]*model.ActionPlanStep, error)
	UpdateStep(ctx context.Context, planID, stepID int, req model.UpdateActionPlanStepRequest, updatedBy string) error
	// Complete marks a plan COMPLETED once every step is done. The entity
	// notifies the risk assigner as part of the same cascade; it no longer
	// resolves an escalation or reverts the risk, which an escalation comment
	// does instead.
	Complete(ctx context.Context, planID int, updatedBy string) (*model.ActionPlan, error)
}

// RiskEvidenceRepository is the data-access contract for risk evidence files.
type RiskEvidenceRepository interface {
	List(ctx context.Context, riskID int) ([]*model.RiskEvidence, error)
	// GetByID is used to check the caller owns the file before Delete — the
	// same creator-or-admin rule the Audit Hub's evidence delete uses.
	GetByID(ctx context.Context, evidenceID int) (*model.RiskEvidence, error)
	Create(ctx context.Context, riskID int, actionPlanID *int, fileName, filePath, note, evidenceType, createdBy string) (*model.RiskEvidence, error)
	// Delete removes evidenceID, scoped to riskID (a mismatch 404s the same as
	// a missing file — no way to probe for another risk's file IDs).
	Delete(ctx context.Context, riskID, evidenceID int) error
}

// EscalationRepository is the data-access contract for risk escalations.
type EscalationRepository interface {
	List(ctx context.Context, riskID int) ([]*model.Escalation, error)
	// Escalate is the manual trigger — Compliance/Admin escalating an overdue
	// APPROVED risk on demand instead of waiting for the daily job.
	// Escalate takes the assigner's and action owner's line-manager Asgardeo
	// ids, already resolved by the caller — the entity has no HR client or
	// identity directory of its own.
	//
	// reescalate is true only for the manual click: the entity then resolves an
	// already-commented OPEN escalation before creating the new one. The daily
	// job passes false and keeps the one-open-escalation guard.
	Escalate(ctx context.Context, riskID int, createdBy string, assignerLeadUUID, actionOwnerLeadUUID *string, reescalate bool) (*model.Escalation, error)
	// Comment records the management/lead comment on an escalation. Leaving the
	// escalation OPEN is deliberate: it is what keeps the risk in the Overdue
	// tab until the assigner submits for completion approval.
	Comment(ctx context.Context, riskID, escalationID int, comment, updatedBy string) (*model.Escalation, error)
	// Resolve closes every open escalation on a risk. Called when the assigner
	// submits for completion approval, which is what drops the risk out of the
	// Overdue tab.
	Resolve(ctx context.Context, riskID int, updatedBy string) error
}

// ReminderRepository is the data-access contract for the due-date reminder
// sweep's de-dup log (risk_reminder). Claim/ReleaseClaim only: nothing ever
// reads these rows back, they exist to answer "has this reminder already gone
// out?" atomically across replicas.
type ReminderRepository interface {
	// Claim atomically reserves one (risk, tier, due date) reminder — the
	// insert succeeding IS the de-dup decision, and the caller that wins it
	// owns sending the email. claimed=false means another replica's sweep
	// claimed it first; not an error.
	Claim(ctx context.Context, riskID int, reminderType, dueDateSnapshot string) (claimed bool, reminderID int64, err error)
	// ReleaseClaim deletes a claim row so the reminder is sendable again —
	// called only when the email failed after the claim succeeded.
	ReleaseClaim(ctx context.Context, reminderID int64) error
}

// ReviewRepository is the data-access contract for the quarterly risk review:
// the completion record (risk_review_completion) and the reassessed-risks read
// the report is built from.
type ReviewRepository interface {
	// ListReassessed returns, per risk in the register, its latest assessment
	// saved in [from, to) (YYYY-MM-DD).
	ListReassessed(ctx context.Context, registerID int, from, to string) ([]model.QuarterlyReassessment, error)
	// ListCompletions returns a register's completions for one year and quarter
	// (year 0 / empty quarter = any).
	ListCompletions(ctx context.Context, registerID, year int, quarter string) ([]model.ReviewCompletion, error)
	// Claim atomically records the completion — the insert IS the claim, and the
	// caller that wins it owns sending the email. claimed=false means the quarter
	// was already completed (existing says by whom); not an error.
	Claim(ctx context.Context, registerID, year int, quarter, by string) (claimed bool, id int64, existing *model.ReviewCompletion, err error)
	// Release deletes a claim whose email failed, so the quarter can be completed
	// again.
	Release(ctx context.Context, id int64) error
}

// HistoryRepository is the data-access contract for a risk's history — the
// risk_change_log table, which holds both field diffs and workflow events.
type HistoryRepository interface {
	// List returns a risk's history newest-first.
	List(ctx context.Context, riskID int) ([]*model.HistoryEntry, error)
	// Record appends one entry. Callers treat failures as non-fatal: a missing
	// history row must never fail the action it was recording.
	Record(ctx context.Context, riskID int, req model.RecordHistoryRequest, createdBy string) error
	// Search returns one page of history across risks, newest-first, limited to
	// the risks the filter's scope allows.
	Search(ctx context.Context, filter model.AuditTrailFilter) (*model.AuditTrailPage, error)
}

// ComplianceReferenceRepository is the data-access contract for compliance references.
// Read-only, for the same reason as RiskScoreRepository: Create was declared but
// never routed and never implemented — the service stub returned nil without
// calling it — so it was dropped rather than migrated.
type ComplianceReferenceRepository interface {
	List(ctx context.Context) ([]*model.ComplianceReference, error)
	Create(ctx context.Context, req model.CreateComplianceRefRequest, createdBy string) (*model.ComplianceReference, error)
	Update(ctx context.Context, id int, req model.UpdateComplianceRefRequest, updatedBy string) (*model.ComplianceReference, error)
	// Delete removes a reference outright — there is no status column on this
	// table to soft-delete instead. The entity refuses (409) when the
	// reference is still tagged on any risk, since the junction table's FK is
	// ON DELETE CASCADE and would otherwise silently untag it from every risk
	// that uses it rather than erroring.
	Delete(ctx context.Context, id int) error
}

// LookupRepository is the data-access contract for one register-template
// lookup: platforms, customers, products or deployment types.
type LookupRepository interface {
	// List returns every value ordered by name; status ("ACTIVE" |
	// "INACTIVE" | "" for all) narrows it.
	List(ctx context.Context, status string) ([]*model.Lookup, error)
	Create(ctx context.Context, req model.CreateLookupRequest, createdBy string) (*model.Lookup, error)
	Update(ctx context.Context, id int, req model.UpdateLookupRequest, updatedBy string) (*model.Lookup, error)
	Delete(ctx context.Context, id int) error
}

// RiskCategoryRepository is the data-access contract for risk categories.
type RiskCategoryRepository interface {
	List(ctx context.Context) ([]*model.RiskCategory, error)
	Create(ctx context.Context, req model.CreateRiskCategoryRequest, createdBy string) (*model.RiskCategory, error)
	Update(ctx context.Context, id int, req model.UpdateRiskCategoryRequest, updatedBy string) (*model.RiskCategory, error)
	// Delete removes a category outright — same no-status-column,
	// refuse-if-in-use reasoning as ComplianceReferenceRepository.Delete.
	Delete(ctx context.Context, id int) error
}

// SuggestionRepository is the data-access contract for risk_ai_suggestion —
// one row per AI suggestion shown (CATEGORY, LIKELIHOOD, ACTION_PLAN all
// share this one table).
type SuggestionRepository interface {
	// Create persists a freshly-generated suggestion, Status starting at
	// SUGGESTED — called the moment it's shown to the user, before they've
	// decided anything.
	Create(ctx context.Context, req model.CreateSuggestionRequest) (int, error)
	// Decide records the user's accept/override decision against the
	// suggestion that was shown.
	Decide(ctx context.Context, id int, req model.DecideSuggestionRequest, decidedBy string) error
	// ListByRisk returns every suggestion for riskID + feature, newest first.
	// status filters to that outcome only when non-empty; "" returns every
	// outcome. Used for the in-risk reminder (status="SUGGESTED") and the
	// quarterly sweep's own "already checked this quarter" guard (status=""
	// — an accepted or overridden row still counts as "checked").
	ListByRisk(ctx context.Context, riskID int, feature string, status string) ([]model.Suggestion, error)
}
