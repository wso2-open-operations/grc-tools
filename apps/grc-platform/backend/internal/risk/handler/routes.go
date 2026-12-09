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

// Package handler contains the HTTP handlers for the Risk Hub module.
package handler

import (
	"context"
	"fmt"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/directory"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/hrentity"
	riskservice "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/service"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/routeguard"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/scim"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/adminactivity"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/emailer"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/grant"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/user"
)

// Deps holds all service dependencies for Risk Hub handlers.
type Deps struct {
	Risk       riskservice.RiskService
	Assessment riskservice.RiskAssessmentService
	Team       riskservice.TeamService
	Score      riskservice.RiskScoreService
	ActionPlan riskservice.ActionPlanService
	Evidence   riskservice.EvidenceService
	Escalation riskservice.EscalationService
	History    riskservice.HistoryService
	Compliance riskservice.ComplianceReferenceService
	Category   riskservice.RiskCategoryService
	// CategorySuggestion powers POST /api/v1/risks/categories/suggest and the
	// decision-recording call in handleCreateRisk/handleUpdateRisk. Always
	// non-nil (unlike most optional Deps fields) — RecordDecision must be
	// safely callable unconditionally from both of those, and it already
	// no-ops when no suggestion was shown, so there is nothing AI-gateway-
	// specific for it to fail on even when the feature is off.
	// CategorySuggestionEnabled gates the HTTP endpoint only — see
	// handleSuggestCategory.
	CategorySuggestion        riskservice.CategorySuggestionService
	CategorySuggestionEnabled bool
	// LikelihoodSuggestion/LikelihoodSuggestionEnabled mirror
	// CategorySuggestion/CategorySuggestionEnabled exactly — always non-nil,
	// independent enable switch (AI_LIKELIHOOD_ENABLED, deliberately separate
	// from AI_CATEGORIZATION_ENABLED — see config.AIGatewayConfig's doc
	// comment for why).
	LikelihoodSuggestion        riskservice.LikelihoodSuggestionService
	LikelihoodSuggestionEnabled bool
	// ActionPlanSuggestion/ActionPlanSuggestionEnabled mirror
	// CategorySuggestion/CategorySuggestionEnabled exactly — always non-nil,
	// independent enable switch (AI_ACTION_PLAN_ENABLED, deliberately
	// separate from the other two — see config.AIGatewayConfig's doc comment
	// for why).
	ActionPlanSuggestion        riskservice.ActionPlanSuggestionService
	ActionPlanSuggestionEnabled bool
	// Register-template lookups (RISK_MODULE_DESIGN.md §14), served by the
	// generic handlers in lookup.go.
	Platforms       riskservice.LookupService
	Customers       riskservice.LookupService
	Products        riskservice.LookupService
	DeploymentTypes riskservice.LookupService
	Analytics       riskservice.AnalyticsService
	Dashboard       riskservice.DashboardService
	Employee        riskservice.EmployeeSearchService
	// Users resolves an authenticated caller's email to their internal
	// user.id — used by handleListRisks (Action Owner list scoping) and the
	// action-plan handlers (ownership checks). Also backs GET
	// /api/v1/risks/users and POST /api/v1/risks/users/resolve (users.go).
	Users user.Repository
	// HREntity checks whether a resolved email belongs to a current WSO2
	// employee, for POST /api/v1/risks/users/resolve (users.go). The Risk
	// module is the only caller of that endpoint — an employee is resolved to
	// a user id only while creating or editing a risk.
	HREntity *hrentity.Client
	// SCIM resolves an employee's email to their Asgardeo id when
	// POST /api/v1/risks/users/resolve provisions a user row, so the row
	// carries the identity they will authenticate as. nil in local dev
	// without SCIM credentials — resolve then fails closed (see users.go).
	SCIM *scim.Client
	// Grants answers "which users hold privilege X, GLOBAL or scoped to
	// register/team Y" — powers the Risk Owner / Management Approver pickers
	// (see candidates.go). nil in local dev, when no privilege store is
	// configured — handlers must go through auth.AllowAll before using it.
	Grants grant.Repository
	// Directory resolves a user's uuid to their current name and email — the
	// only source for both now that the platform stores neither. Notifications
	// need both: a name to address someone by, and an address to deliver to.
	//
	// nil is tolerated without panicking, but is not harmless: every
	// notification recipient fails to resolve an address and is silently
	// dropped (see resolvePerson/sendRiskEvent in notify.go), and every
	// Risk Owner / Management Approver candidate fails to resolve and is
	// silently dropped too (see resolveCandidates in candidates.go). A real
	// deployment must configure SCIM.
	Directory *directory.Service
	// Email sends the risk-owner notification fired synchronously right
	// after a risk is created. A delivery failure is logged but never fails
	// risk creation itself — see handleCreateRisk.
	Email *emailer.Client
	// FrontendBaseURL is used to build the risk-detail link inside that
	// notification email.
	FrontendBaseURL string
	// Review backs the quarterly risk review ("Completed the Risk Review for
	// Qx"): which quarters a register can complete, and the one-shot claim.
	Review riskservice.ReviewService
	// ReviewCompletionEnabled gates the three review routes
	// (RISK_REVIEW_COMPLETION_ENABLED, off by default); when false they answer
	// 404, as if they did not exist.
	ReviewCompletionEnabled bool
	// reviewEmails and reviewPeopleLookup replace the recipient and directory
	// lookups in tests; nil in production, where the real ones run.
	reviewEmails       func(ctx context.Context, userIDs []int) []string
	reviewPeopleLookup func(ctx context.Context, uuids []string) map[string]directory.Person
	// LeadEscalationEmails gates the escalation email to the Risk Assigner's
	// and Action Owner's leads (LEAD_ESCALATION_EMAILS_ENABLED). When false,
	// notifyEscalationLeads is a no-op — but the leads are still resolved and
	// frozen on the escalation row regardless (escalationService.resolveLeads),
	// because the escalation-comment gate and the visibility carve-out depend
	// on them whether or not the email goes out.
	LeadEscalationEmails bool
	// TriggerEscalationJob runs the daily overdue-risk escalation sweep on
	// demand — wired in cmd/server/main.go to the escalation job's RunOnce
	// method, kept as a plain function here so this package never imports
	// internal/risk/job (which would import back into handler and cycle).
	// Nil disables the manual-trigger endpoint. Mirrors audit's
	// Deps.TriggerReminderJob.
	TriggerEscalationJob func(ctx context.Context) error
	// TriggerReminderJob runs the daily due-date reminder sweep on demand —
	// wired in cmd/server/main.go to the reminder job's RunOnce, kept as a
	// plain function for the same no-import-cycle reason as
	// TriggerEscalationJob. Nil disables the manual-trigger endpoint.
	TriggerReminderJob func(ctx context.Context) error
	// TriggerLikelihoodRecheckJob runs the quarterly Likelihood re-check sweep
	// on demand — wired in cmd/server/main.go to the job's RunOnce, same
	// no-import-cycle reasoning as TriggerReminderJob. Nil disables the
	// manual-trigger endpoint.
	TriggerLikelihoodRecheckJob func(ctx context.Context) error
	// ActivityLog records reference-data mutations to admin_activity_log.
	ActivityLog *adminactivity.Client
	// BulkImport runs the Compliance Admin's historical-register import
	// (bulk_import.go). Nil when no directory is configured (local dev without
	// SCIM credentials): the import cannot resolve a single person without one,
	// so its routes answer 503 rather than reject every row.
	BulkImport BulkImporter
}

// RegisterRoutes mounts all Risk Hub routes onto mux.
//
// Every Risk Hub route lives under /api/v1/risks/: the risk collection itself
// at /api/v1/risks and /api/v1/risks/{id}, and the module-level lookups,
// reference data and user pickers as literal sub-paths (/api/v1/risks/teams,
// /api/v1/risks/scores, ...). Go's ServeMux gives a literal first segment
// precedence over the {id} wildcard, so the two groups never collide.
func RegisterRoutes(mux routeguard.Router, deps Deps) {
	d := &deps
	ejh := &escalationJobHandler{trigger: deps.TriggerEscalationJob}
	rjh := &reminderJobHandler{trigger: deps.TriggerReminderJob}
	bih := newBulkImportHandler(deps.BulkImport)

	// Bulk risk import (Compliance Admin, RISK_BULK_UPLOAD held GLOBAL). Literal
	// first segment, so these never collide with the {id} routes.
	mux.HandleFunc("GET /api/v1/risks/bulk-import/template", bih.handleTemplate)
	mux.HandleFunc("POST /api/v1/risks/bulk-import", bih.handleRun)

	lrjh := &likelihoodRecheckJobHandler{trigger: deps.TriggerLikelihoodRecheckJob}

	// Teams
	mux.HandleFunc("GET /api/v1/risks/teams", d.handleListTeams)
	mux.HandleFunc("POST /api/v1/risks/teams", d.handleCreateTeam)
	mux.HandleFunc("PUT /api/v1/risks/teams/{id}", d.handleUpdateTeam)

	// Risk scores — read-only by design: the 3x3 likelihood x impact matrix
	// is a fixed set of load-bearing constants, not a freely editable
	// table. No write route exists.
	mux.HandleFunc("GET /api/v1/risks/scores", d.handleListRiskScores)

	// Compliance references
	mux.HandleFunc("GET /api/v1/risks/compliance-references", d.handleListComplianceReferences)
	mux.HandleFunc("POST /api/v1/risks/compliance-references", d.handleCreateComplianceReference)
	mux.HandleFunc("PUT /api/v1/risks/compliance-references/{id}", d.handleUpdateComplianceReference)
	mux.HandleFunc("DELETE /api/v1/risks/compliance-references/{id}", d.handleDeleteComplianceReference)

	// Risk categories
	mux.HandleFunc("GET /api/v1/risks/categories", d.handleListRiskCategories)
	mux.HandleFunc("POST /api/v1/risks/categories", d.handleCreateRiskCategory)
	mux.HandleFunc("PUT /api/v1/risks/categories/{id}", d.handleUpdateRiskCategory)
	mux.HandleFunc("DELETE /api/v1/risks/categories/{id}", d.handleDeleteRiskCategory)
	mux.HandleFunc("POST /api/v1/risks/categories/suggest", d.handleSuggestCategory)
	mux.HandleFunc("POST /api/v1/risks/likelihood/suggest", d.handleSuggestLikelihood)
	mux.HandleFunc("POST /api/v1/risks/action-plans/suggest", d.handleSuggestActionPlan)

	// Register-template lookups: platforms, customers, products, deployment types
	for _, k := range d.lookupKinds() {
		mux.HandleFunc("GET /api/v1/risks/"+k.path, d.handleListLookups(k))
		mux.HandleFunc("POST /api/v1/risks/"+k.path, d.handleCreateLookup(k))
		mux.HandleFunc("PUT /api/v1/risks/"+k.path+"/{id}", d.handleUpdateLookup(k))
		mux.HandleFunc("DELETE /api/v1/risks/"+k.path+"/{id}", d.handleDeleteLookup(k))
	}

	// Shared user endpoints — Risk-module-only in practice (Audit Hub has its
	// own GET /api/v1/audits/users). Handlers in users.go.
	mux.HandleFunc("GET /api/v1/risks/users", d.handleListUsers)
	mux.HandleFunc("POST /api/v1/risks/users/resolve", d.handleResolveUser)

	// Caller-scoped: whether the authenticated user reaches the Risk Hub
	// through the identity axis alone (named as an action_owner_id, holding no
	// grant). Powers the frontend nav's Risk Hub visibility for Action Owners.
	// Handler in me.go. Literal "me" first segment, so no collision with
	// GET /api/v1/risks/{id}.
	mux.HandleFunc("GET /api/v1/risks/me/involvement", d.handleMyRiskInvolvement)

	// Role-gated user pickers: everyone who holds the grant the corresponding
	// action requires, GLOBAL or scoped to the given teamId(s) — see
	// candidates.go. Stale note this replaces: these used to read Asgardeo
	// group membership live via SCIM, intersected client-side against
	// user_risk_team; that source could disagree with user_role_grant, the
	// table the action itself checks, so a candidate offered here could 403 on
	// first use. All three now query user_role_grant directly instead.
	mux.HandleFunc("GET /api/v1/risks/management-approvers", d.handleListManagementApprovers)
	mux.HandleFunc("GET /api/v1/risks/owner-candidates", d.handleListRiskOwnerCandidates)
	mux.HandleFunc("GET /api/v1/risks/assigner-candidates", d.handleListRiskAssignerCandidates)

	// Employees (HR entity)
	mux.HandleFunc("GET /api/v1/risks/employees/search", d.handleSearchEmployees)

	// Risks
	mux.HandleFunc("GET /api/v1/risks/next-sequence-id", d.handleNextSequenceID)
	mux.HandleFunc("GET /api/v1/risks", d.handleListRisks)
	mux.HandleFunc("GET /api/v1/risks/export", d.handleExportRisks)
	mux.HandleFunc("POST /api/v1/risks", d.handleCreateRisk)
	mux.HandleFunc("GET /api/v1/risks/{id}", d.handleGetRisk)
	mux.HandleFunc("PUT /api/v1/risks/{id}", d.handleUpdateRisk)
	mux.HandleFunc("PATCH /api/v1/risks/{id}/assignees", d.handleUpdateAssignees)

	// Workflow transitions
	mux.HandleFunc("POST /api/v1/risks/{id}/owner-approve", d.handleOwnerApproveRisk)
	mux.HandleFunc("POST /api/v1/risks/{id}/management-approve", d.handleManagementApproveRisk)
	mux.HandleFunc("POST /api/v1/risks/{id}/approve", d.handleApproveRisk)
	mux.HandleFunc("POST /api/v1/risks/{id}/reject", d.handleRejectRisk)
	mux.HandleFunc("POST /api/v1/risks/{id}/complete", d.handleCompleteRisk)
	mux.HandleFunc("POST /api/v1/risks/{id}/resubmit", d.handleResubmitRisk)
	mux.HandleFunc("POST /api/v1/risks/{id}/close", d.handleCloseRisk)
	mux.HandleFunc("POST /api/v1/risks/{id}/cancel", d.handleCancelRisk)

	// Assessment
	mux.HandleFunc("POST /api/v1/risks/{id}/assess", d.handleAssessRisk)

	// Quarterly risk review. Literal "quarterly-reviews" first segment, so none
	// of these is ever read as a /risks/{id} route.
	mux.HandleFunc("GET /api/v1/risks/quarterly-reviews", d.handleReviewStatus)
	mux.HandleFunc("GET /api/v1/risks/quarterly-reviews/{registerId}/{year}/{quarter}/preview", d.handleReviewPreview)
	mux.HandleFunc("POST /api/v1/risks/quarterly-reviews/{registerId}/{year}/{quarter}/complete", d.handleCompleteReview)

	// Dashboard — a module-level aggregate view, not a sub-resource of one
	// risk, so it sits under /api/v1/risks/ (cf. GET /api/v1/audits/dashboard).
	mux.HandleFunc("GET /api/v1/risks/dashboard", d.handleDashboard)

	// Analytics — module-level aggregate view, same rationale as dashboard.
	mux.HandleFunc("GET /api/v1/risks/analytics/summary", d.handleAnalyticsSummary)
	// Audit trail — history across risks, behind Risk Hub's Audit Trail page.
	mux.HandleFunc("GET /api/v1/risks/audit-trail", d.handleAuditTrail)

	// Action plans (additional plans added by the Risk Assigner; step
	// completion by the plan's Action Owner)
	mux.HandleFunc("POST /api/v1/risks/{id}/action-plans", d.handleCreateActionPlan)
	mux.HandleFunc("GET /api/v1/risks/{id}/action-plans", d.handleListActionPlans)
	mux.HandleFunc("GET /api/v1/risks/{id}/action-plans/{planId}/steps", d.handleListActionPlanSteps)
	mux.HandleFunc("PATCH /api/v1/risks/{id}/action-plans/{planId}/steps/{stepId}", d.handleUpdateActionPlanStep)
	mux.HandleFunc("POST /api/v1/risks/{id}/action-plans/{planId}/complete", d.handleCompleteActionPlan)

	// Escalations (automatic by default — see internal/risk/job — plus a manual
	// trigger for Compliance/Admin. Answered with a comment, which returns the
	// risk to its assigner; the escalation itself stays OPEN until the assigner
	// submits for completion approval)
	mux.HandleFunc("POST /api/v1/risks/{id}/escalate", d.handleEscalateRisk)
	mux.HandleFunc("GET /api/v1/risks/{id}/escalations", d.handleListEscalations)

	// Manual trigger for the whole daily overdue-risk escalation sweep — the
	// same RunOnce the scheduler calls, so QA/ops can exercise the batch
	// without waiting for its fixed daily time. Literal "escalations" first
	// segment, so it never collides with the /{id}/escalate route above.
	mux.HandleFunc("POST /api/v1/risks/escalations/run", ejh.run)

	// Manual trigger for the whole daily due-date reminder sweep. Literal
	// "reminders" first segment, like "escalations" above, so it never
	// collides with the /{id} routes.
	mux.HandleFunc("POST /api/v1/risks/reminders/run", rjh.run)
	mux.HandleFunc("POST /api/v1/risks/likelihood/recheck/run", lrjh.run)

	// Full risk history — every workflow event and field edit, behind the
	// drawer's History tab.
	mux.HandleFunc("GET /api/v1/risks/{id}/history", d.handleListRiskHistory)
	// Answering an escalation: a comment returns the risk to its assigner.
	// Replaces the MANAGEMENT action plan that used to serve this purpose.
	mux.HandleFunc("POST /api/v1/risks/{id}/escalations/{escalationId}/comment", d.handleEscalationComment)

	// Evidence files ("Risk Evidence Attachment" at creation and "Risk Action
	// Plan Completion Attachment" before completing a plan — see
	// internal/risk/service/evidence.go).
	mux.HandleFunc("POST /api/v1/risks/{id}/evidence", d.handleUploadRiskEvidence)
	mux.HandleFunc("GET /api/v1/risks/{id}/evidence", d.handleListRiskEvidence)
	mux.HandleFunc("DELETE /api/v1/risks/{id}/evidence/{fileId}", d.handleDeleteRiskEvidence)
	mux.HandleFunc("GET /api/v1/risks/{id}/evidence/{fileId}/download", d.handleDownloadRiskEvidence)
}

// errorf is a convenience wrapper used by validation helpers.
func errorf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
