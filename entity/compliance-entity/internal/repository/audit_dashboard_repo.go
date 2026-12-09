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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"
)

// DashboardRepository aggregates the audit dashboard from the audit tables.
type DashboardRepository interface {
	Get(ctx context.Context, req domain.AuditDashboardRequest) (*domain.DashboardData, error)
	GetWorkQueuePage(ctx context.Context, req domain.WorkQueueRequest) (*domain.WorkQueuePage, error)
}

type dashboardRepo struct{ db *sql.DB }

// NewDashboardRepository constructs a DashboardRepository.
func NewDashboardRepository(db *sql.DB) DashboardRepository { return &dashboardRepo{db: db} }

// scopeWhere returns a WHERE fragment (starting with "AND") and any args to
// bind, for the given row scope. Scope is derived from the caller's privileges
// upstream (never a role); this just applies it against the caller's own,
// already-resolved user id. A pure function — no DB round-trip needed since
// the caller already has userID.
func (r *dashboardRepo) scopeWhere(scope domain.Scope, userID int, scopeTeamIDs []int) (string, []any) {
	switch scope {
	case domain.ScopeAll:
		return "", nil
	case domain.ScopeOwned:
		return " AND c.owner_id = ?", []any{userID}
	case domain.ScopeAssigned:
		pred, args := assignedAuditorPredicate("c", userID)
		return " AND " + pred, args
	case domain.ScopeTeam:
		return r.teamScopeWhere(userID, scopeTeamIDs)
	default: // ScopeNone and any unrecognized value scope to nothing.
		return " AND 1=0", nil
	}
}

// teamScopeWhere is the additive ScopeTeam predicate: the caller's team's work
// OR anything they personally own OR anything they audit — never a plain
// "AND c.team_id IN (...)", which would take away a lead's identity-based
// access to controls outside their own team.
//
// scopeTeamIDs is empty only when the caller manages no team — should not
// normally reach ScopeTeam at all, since the backend only returns ScopeTeam
// when managedTeamIDs is non-empty.
func (r *dashboardRepo) teamScopeWhere(userID int, scopeTeamIDs []int) (string, []any) {
	terms := make([]string, 0, 3)
	args := make([]any, 0, len(scopeTeamIDs)+2)
	if len(scopeTeamIDs) > 0 {
		phs := strings.Repeat("?,", len(scopeTeamIDs))
		terms = append(terms, "c.team_id IN ("+phs[:len(phs)-1]+")")
		for _, id := range scopeTeamIDs {
			args = append(args, id)
		}
	}
	auditorPred, auditorArgs := assignedAuditorPredicate("c", userID)
	terms = append(terms, "c.owner_id = ?", auditorPred)
	args = append(args, userID)
	args = append(args, auditorArgs...)
	return " AND (" + strings.Join(terms, " OR ") + ")", args
}

func (r *dashboardRepo) Get(ctx context.Context, req domain.AuditDashboardRequest) (*domain.DashboardData, error) {
	// Two scopes: the view scope drives stats/charts (baseWhere); the work-queue
	// scope drives the action/due/pending/validation/overdue lists (queueWhere).
	scope, args := r.scopeWhere(req.Scope, req.UserID, req.ScopeTeamIDs)
	baseWhere := "WHERE a.status = 'ACTIVE'" + scope

	queueScope, queueArgs := r.scopeWhere(req.WorkQueueScope, req.UserID, req.ScopeTeamIDs)
	queueWhere := "WHERE a.status = 'ACTIVE'" + queueScope

	// Optional audit filter, appended after the scope fragment so the args stay
	// in placeholder order. Empty AuditIDs adds nothing — the unfiltered query
	// is unchanged.
	baseWhere, args = applyAuditFilter(baseWhere, args, req.AuditIDs)
	queueWhere, queueArgs = applyAuditFilter(queueWhere, queueArgs, req.AuditIDs)

	// Status distribution.
	statusRows, err := r.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT c.status, COUNT(*) FROM audit_control c
		JOIN audit a ON a.id = c.audit_id %s GROUP BY c.status`, baseWhere), args...) // #nosec G201
	if err != nil {
		return nil, err
	}
	defer statusRows.Close()
	statusDist := []domain.StatusCount{}
	totalControls, completedControls := 0, 0
	for statusRows.Next() {
		var sc domain.StatusCount
		if err := statusRows.Scan(&sc.Status, &sc.Count); err != nil {
			return nil, err
		}
		statusDist = append(statusDist, sc)
		totalControls += sc.Count
		if sc.Status == "COMPLETE" {
			completedControls = sc.Count
		}
	}
	if err := statusRows.Err(); err != nil {
		return nil, err
	}

	// Team completion.
	teamRows, err := r.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT COALESCE(t.name,'Unassigned'), COUNT(*), SUM(c.status='COMPLETE'),
		       SUM(`+workDueDate+` IS NOT NULL AND `+workDueDate+` < CURDATE() AND c.status != 'COMPLETE')
		FROM audit_control c JOIN audit a ON a.id = c.audit_id
		LEFT JOIN audit_team t ON t.id = c.team_id %s
		GROUP BY c.team_id, t.name ORDER BY COUNT(*) DESC LIMIT 10`, baseWhere), args...) // #nosec G201
	if err != nil {
		return nil, err
	}
	defer teamRows.Close()
	teamCompletion := []domain.TeamCompletion{}
	for teamRows.Next() {
		var tc domain.TeamCompletion
		if err := teamRows.Scan(&tc.Team, &tc.Total, &tc.Completed, &tc.Overdue); err != nil {
			return nil, err
		}
		teamCompletion = append(teamCompletion, tc)
	}
	if err := teamRows.Err(); err != nil {
		return nil, err
	}

	// Per-team status breakdown — feeds the dashboard's team drill-down.
	teamStatusRows, err := r.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT COALESCE(t.name,'Unassigned'), c.status, COUNT(*)
		FROM audit_control c JOIN audit a ON a.id = c.audit_id
		LEFT JOIN audit_team t ON t.id = c.team_id %s
		GROUP BY c.team_id, t.name, c.status`, baseWhere), args...) // #nosec G201
	if err != nil {
		return nil, err
	}
	defer teamStatusRows.Close()
	teamStatusDist := []domain.TeamStatusCount{}
	for teamStatusRows.Next() {
		var ts domain.TeamStatusCount
		if err := teamStatusRows.Scan(&ts.Team, &ts.Status, &ts.Count); err != nil {
			return nil, err
		}
		teamStatusDist = append(teamStatusDist, ts)
	}
	if err := teamStatusRows.Err(); err != nil {
		return nil, err
	}

	// Overdue + evidence-required counts.
	var overdueCount, evidenceReqCount int
	if err := r.db.QueryRowContext(ctx, fmt.Sprintf(`
		SELECT COUNT(*) FROM audit_control c JOIN audit a ON a.id = c.audit_id %s
		AND `+workDueDate+` IS NOT NULL AND `+workDueDate+` < CURDATE() AND c.status != 'COMPLETE'`, baseWhere),
		args...).Scan(&overdueCount); err != nil { // #nosec G201
		return nil, err
	}
	if err := r.db.QueryRowContext(ctx, fmt.Sprintf(`
		SELECT COUNT(*) FROM audit_control c JOIN audit a ON a.id = c.audit_id %s
		AND c.status IN ('EVIDENCE_PENDING','SUBMITTED_SAMPLE','EVIDENCE_NEED_CLARIFICATION')`, baseWhere),
		args...).Scan(&evidenceReqCount); err != nil { // #nosec G201
		return nil, err
	}

	auditStats, err := r.queryAuditStats(ctx)
	if err != nil {
		return nil, err
	}
	actionItems, err := r.queryActionItems(ctx, req.WorkQueueClass, queueWhere, queueArgs)
	if err != nil {
		return nil, err
	}
	dueSoonItems, err := r.queryDueSoonItems(ctx, queueWhere, queueArgs)
	if err != nil {
		return nil, err
	}
	pendingCount, err := r.queryStatusCount(ctx, baseWhere, args, pendingStatusFilter)
	if err != nil {
		return nil, err
	}
	validationCount, err := r.queryStatusCount(ctx, baseWhere, args, validationStatusFilter)
	if err != nil {
		return nil, err
	}
	allPendingCount, err := r.queryStatusCount(ctx, baseWhere, args, allPendingStatusFilter)
	if err != nil {
		return nil, err
	}
	totalActionItems, err := r.queryActionItemsCount(ctx, req.WorkQueueClass, queueWhere, queueArgs)
	if err != nil {
		return nil, err
	}
	overdueControls, err := r.queryOverdueControls(ctx, queueWhere, queueArgs)
	if err != nil {
		return nil, err
	}
	assigneeDist, err := r.queryAssigneeStatusDistribution(ctx, baseWhere, args)
	if err != nil {
		return nil, err
	}

	completionPct := 0.0
	if totalControls > 0 {
		completionPct = float64(completedControls) / float64(totalControls) * 100
	}
	return &domain.DashboardData{
		AuditStats: auditStats,
		Stats: domain.DashboardStats{
			TotalControls: totalControls, CompletedControls: completedControls,
			OverdueControls: overdueCount, EvidenceRequiredControls: evidenceReqCount,
			CompletionPercent: completionPct, TotalActionItems: totalActionItems,
		},
		StatusDistribution:         statusDist,
		TeamCompletion:             teamCompletion,
		TeamStatusDistribution:     teamStatusDist,
		ActionItems:                actionItems,
		DueSoonItems:               dueSoonItems,
		PendingCount:               pendingCount,
		ValidationCount:            validationCount,
		AllPendingCount:            allPendingCount,
		CompletedCount:             completedControls,
		AssigneeStatusDistribution: assigneeDist,
		OverdueControls:            overdueControls,
	}, nil
}

func (r *dashboardRepo) queryAuditStats(ctx context.Context) (domain.AuditStats, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT status, COUNT(*) FROM audit WHERE status IN ('ACTIVE','COMPLETED','ARCHIVED') GROUP BY status`)
	if err != nil {
		return domain.AuditStats{}, err
	}
	defer rows.Close()
	var s domain.AuditStats
	for rows.Next() {
		var status string
		var cnt int
		if err := rows.Scan(&status, &cnt); err != nil {
			return domain.AuditStats{}, err
		}
		s.TotalAudits += cnt
		switch status {
		case "ACTIVE":
			s.ActiveAudits = cnt
		case "COMPLETED":
			s.CompletedAudits = cnt
		case "ARCHIVED":
			s.ArchivedAudits = cnt
		}
	}
	return s, rows.Err()
}

// actionItemsStatusFilter maps the caller-supplied work-queue class to the
// control statuses that count as that actor's action items. ok=false means the
// actor has no action queue (e.g. management), so callers return an empty list.
func (r *dashboardRepo) actionItemsStatusFilter(class domain.WorkQueueClass) (string, bool) {
	switch class {
	case domain.WorkQueueClassSubmission:
		return "c.status IN ('EVIDENCE_PENDING','SUBMITTED_SAMPLE','EVIDENCE_NEED_CLARIFICATION','POPULATION_PENDING','POPULATION_NEED_CLARIFICATION')", true
	case domain.WorkQueueClassReview:
		return "c.status IN ('EVIDENCE_INTERNAL_REVIEW','POPULATION_INTERNAL_REVIEW')", true
	case domain.WorkQueueClassValidation:
		return "c.status IN ('EVIDENCE_UNDER_VALIDATION','POPULATION_UNDER_VALIDATION','POPULATION_COMPLETE','AWAITING_SAMPLE')", true
	default: // WorkQueueClassNone and any unrecognized value: no action queue.
		return "", false
	}
}

func (r *dashboardRepo) queryActionItems(ctx context.Context, class domain.WorkQueueClass, baseWhere string, scopeArgs []any) ([]domain.DashboardControlItem, error) {
	statusFilter, ok := r.actionItemsStatusFilter(class)
	if !ok {
		return []domain.DashboardControlItem{}, nil
	}
	q := fmt.Sprintf(`
		SELECT c.id, c.audit_id, COALESCE(a.display_name, a.name),
		       c.control_number,
		       c.description,
		       c.status,
		       COALESCE(DATE_FORMAT(`+workDueDate+`,'%%Y-%%m-%%d'),''),
		       COALESCE(t.name,''),
		       COALESCE(u.uuid,''),
			       COALESCE(u.user_type,''),
		       c.team_id, c.owner_id
		FROM audit_control c JOIN audit a ON a.id = c.audit_id
		LEFT JOIN audit_team t ON t.id = c.team_id
		LEFT JOIN `+"`user`"+` u ON u.id = c.owner_id
		%s AND %s ORDER BY `+workDueDate+` ASC, c.id ASC LIMIT 100`, baseWhere, statusFilter) // #nosec G201
	return r.scanControlItems(ctx, q, scopeArgs)
}

// queryDueSoonItems returns controls due within 7 days in any non-terminal
// status — "due soon" is a date concern, not tied to who currently owns the
// next action, so (unlike queryActionItems) it is not filtered by role/status.
func (r *dashboardRepo) queryDueSoonItems(ctx context.Context, baseWhere string, scopeArgs []any) ([]domain.DashboardControlItem, error) {
	q := fmt.Sprintf(`
		SELECT c.id, c.audit_id, COALESCE(a.display_name, a.name),
		       c.control_number,
		       c.description,
		       c.status,
		       COALESCE(DATE_FORMAT(`+workDueDate+`,'%%Y-%%m-%%d'),''),
		       COALESCE(t.name,''),
		       COALESCE(u.uuid,''),
			       COALESCE(u.user_type,''),
		       c.team_id, c.owner_id
		FROM audit_control c JOIN audit a ON a.id = c.audit_id
		LEFT JOIN audit_team t ON t.id = c.team_id
		LEFT JOIN `+"`user`"+` u ON u.id = c.owner_id
		%s AND c.status != 'COMPLETE' AND `+workDueDate+` IS NOT NULL
		AND `+workDueDate+` BETWEEN CURDATE() AND DATE_ADD(CURDATE(), INTERVAL 7 DAY)
		ORDER BY `+workDueDate+` ASC, c.id ASC LIMIT 500`, baseWhere) // #nosec G201
	return r.scanControlItems(ctx, q, scopeArgs)
}

// workDueDate is the due date of whatever a control currently owes: its
// population's while the latest population round is not yet approved, else its
// evidence due date. One expression, so the dashboard's dates, sort, due-soon
// and overdue views cannot disagree with each other.
const workDueDate = `COALESCE((SELECT p.due_date FROM audit_population p
	WHERE p.id = (SELECT MAX(id) FROM audit_population WHERE control_id = c.id)
	AND p.status != 'APPROVED'), c.due_date)`

// pendingStatusFilter matches controls whose evidence or population submission
// is awaiting the process owner (not yet submitted, kicked back for clarification,
// or a sample has been requested and evidence for it is still owed).
const pendingStatusFilter = "c.status IN ('EVIDENCE_PENDING','POPULATION_PENDING','POPULATION_NEED_CLARIFICATION','EVIDENCE_NEED_CLARIFICATION','SUBMITTED_SAMPLE')"

// validationStatusFilter matches controls whose evidence or population has been
// submitted and is now with the external auditor for validation/sampling.
const validationStatusFilter = "c.status IN ('EVIDENCE_UNDER_VALIDATION','POPULATION_UNDER_VALIDATION','POPULATION_COMPLETE','AWAITING_SAMPLE')"

// allPendingStatusFilter matches every control that isn't COMPLETE — the union
// of pending submission, internal review and validation stages. Backs the
// role-agnostic "All Pending" tab (WorkQueueTabAllPending).
const allPendingStatusFilter = "c.status != 'COMPLETE'"

// completedStatusFilter matches controls in the terminal status. Backs the
// Completed tab (WorkQueueTabCompleted).
const completedStatusFilter = "c.status = 'COMPLETE'"

// queryStatusCount returns the count of in-scope controls matching statusFilter.
// Backs the Pending, Under Validation and All Pending work-queue tab badges,
// which — unlike Action Items — show the fixed status set to every role rather
// than a role-specific subset. The rows themselves are fetched separately, per
// tab, from the paginated work-queue endpoint, so only the count is needed here.
func (r *dashboardRepo) queryStatusCount(ctx context.Context, baseWhere string, scopeArgs []any, statusFilter string) (int, error) {
	q := fmt.Sprintf(`
		SELECT COUNT(*) FROM audit_control c JOIN audit a ON a.id = c.audit_id
		%s AND %s`, baseWhere, statusFilter) // #nosec G201
	var count int
	if err := r.db.QueryRowContext(ctx, q, scopeArgs...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func (r *dashboardRepo) queryActionItemsCount(ctx context.Context, class domain.WorkQueueClass, baseWhere string, scopeArgs []any) (int, error) {
	statusFilter, ok := r.actionItemsStatusFilter(class)
	if !ok {
		return 0, nil
	}
	q := fmt.Sprintf(`
		SELECT COUNT(*) FROM audit_control c JOIN audit a ON a.id = c.audit_id
		%s AND %s`, baseWhere, statusFilter) // #nosec G201
	var count int
	if err := r.db.QueryRowContext(ctx, q, scopeArgs...).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// Statuses each role view tracks. Auditors wait on validation, owners on
// submission/clarification, and compliance on internal review.
const (
	auditorViewStatusFilter    = "c.status IN ('EVIDENCE_UNDER_VALIDATION','POPULATION_UNDER_VALIDATION','POPULATION_COMPLETE')"
	ownerViewStatusFilter      = "c.status IN ('POPULATION_PENDING','EVIDENCE_PENDING','EVIDENCE_NEED_CLARIFICATION','POPULATION_NEED_CLARIFICATION')"
	complianceViewStatusFilter = "c.status IN ('EVIDENCE_INTERNAL_REVIEW','POPULATION_INTERNAL_REVIEW')"
)

// queryAssigneeStatusDistribution returns the per-assignee status counts behind
// the Auditor / Process Owner / Compliance views, under the view scope and the
// optional audit filter carried in baseWhere. Code-only: it groups existing
// audit_control columns — no schema change.
func (r *dashboardRepo) queryAssigneeStatusDistribution(ctx context.Context, baseWhere string, args []any) ([]domain.AssigneeStatusCount, error) {
	out := []domain.AssigneeStatusCount{}

	// Auditor and owner rows: grouped by the control's auditor / owner.
	for _, v := range []struct {
		role, col, statusFilter string
	}{
		{domain.AssigneeRoleAuditor, "c.auditor_id", auditorViewStatusFilter},
		{domain.AssigneeRoleOwner, "c.owner_id", ownerViewStatusFilter},
	} {
		q := fmt.Sprintf(`
			SELECT COALESCE(u.uuid,''), COALESCE(u.user_type,''), c.status, COUNT(*)
			FROM audit_control c JOIN audit a ON a.id = c.audit_id
			LEFT JOIN `+"`user`"+` u ON u.id = %s
			%s AND %s GROUP BY %s, u.uuid, u.user_type, c.status`, v.col, baseWhere, v.statusFilter, v.col) // #nosec G201
		rows, err := r.scanAssigneeRows(ctx, q, args, v.role)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}

	// Owners' past-due controls, as the OVERDUE pseudo-status.
	oq := fmt.Sprintf(`
		SELECT COALESCE(u.uuid,''), COALESCE(u.user_type,''), COUNT(*)
		FROM audit_control c JOIN audit a ON a.id = c.audit_id
		LEFT JOIN `+"`user`"+` u ON u.id = c.owner_id
		%s AND `+workDueDate+` IS NOT NULL AND `+workDueDate+` < CURDATE() AND c.status != 'COMPLETE'
		GROUP BY c.owner_id, u.uuid, u.user_type`, baseWhere) // #nosec G201
	orows, err := r.db.QueryContext(ctx, oq, args...)
	if err != nil {
		return nil, err
	}
	defer orows.Close()
	for orows.Next() {
		a := domain.AssigneeStatusCount{Role: domain.AssigneeRoleOwner, Status: domain.AssigneeStatusOverdue}
		if err := orows.Scan(&a.AssigneeUUID, &a.AssigneeUserType, &a.Count); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := orows.Err(); err != nil {
		return nil, err
	}

	// Compliance rows: reviews belong to no individual, so group by audit team.
	cq := fmt.Sprintf(`
		SELECT COALESCE(t.name,'Unassigned'), c.status, COUNT(*)
		FROM audit_control c JOIN audit a ON a.id = c.audit_id
		LEFT JOIN audit_team t ON t.id = c.team_id
		%s AND %s GROUP BY c.team_id, t.name, c.status`, baseWhere, complianceViewStatusFilter) // #nosec G201
	crows, err := r.db.QueryContext(ctx, cq, args...)
	if err != nil {
		return nil, err
	}
	defer crows.Close()
	for crows.Next() {
		a := domain.AssigneeStatusCount{Role: domain.AssigneeRoleCompliance}
		if err := crows.Scan(&a.Assignee, &a.Status, &a.Count); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, crows.Err()
}

func (r *dashboardRepo) scanAssigneeRows(ctx context.Context, q string, args []any, role string) ([]domain.AssigneeStatusCount, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.AssigneeStatusCount
	for rows.Next() {
		a := domain.AssigneeStatusCount{Role: role}
		if err := rows.Scan(&a.AssigneeUUID, &a.AssigneeUserType, &a.Status, &a.Count); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// applyAuditFilter appends the optional audit filter to a WHERE clause and its
// args. The clause is built from placeholders only, and the args are copied
// before appending so the caller's slice is never aliased. No ids = unchanged.
func applyAuditFilter(where string, args []any, auditIDs []int) (string, []any) {
	sql, extra := buildIntInFilter("c.audit_id", auditIDs)
	if sql == "" {
		return where, args
	}
	return where + sql, append(args[:len(args):len(args)], extra...)
}

// buildIntInFilter builds a SQL "AND col IN (?,?,...)" fragment and its args for a
// slice of int IDs. Returns empty string and nil when ids is empty.
func buildIntInFilter(col string, ids []int) (string, []any) {
	if len(ids) == 0 {
		return "", nil
	}
	phs := strings.Repeat("?,", len(ids))
	args := make([]any, len(ids))
	for i, v := range ids {
		args[i] = v
	}
	return fmt.Sprintf(" AND %s IN (%s)", col, phs[:len(phs)-1]), args // #nosec G201
}

func buildStringInFilter(col string, vals []string) (string, []any) {
	if len(vals) == 0 {
		return "", nil
	}
	phs := strings.Repeat("?,", len(vals))
	args := make([]any, len(vals))
	for i, v := range vals {
		args[i] = v
	}
	return fmt.Sprintf(" AND %s IN (%s)", col, phs[:len(phs)-1]), args // #nosec G201
}

// buildLikeFilter matches col against a case-insensitive substring. An empty or
// whitespace-only term yields no filter.
func buildLikeFilter(col, term string) (string, []any) {
	term = strings.TrimSpace(term)
	if term == "" {
		return "", nil
	}
	// Escape LIKE wildcards so a literal % or _ in the term is matched literally.
	esc := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(term)
	return fmt.Sprintf(" AND %s LIKE ?", col), []any{"%" + esc + "%"} // #nosec G201
}

// GetWorkQueuePage returns a single paginated page of work-queue items.
func (r *dashboardRepo) GetWorkQueuePage(ctx context.Context, req domain.WorkQueueRequest) (*domain.WorkQueuePage, error) {
	// The work queue uses the work-queue scope (personal for submitters).
	scope, args := r.scopeWhere(req.WorkQueueScope, req.UserID, req.ScopeTeamIDs)
	baseWhere := "WHERE a.status = 'ACTIVE'" + scope

	limit := req.Limit
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * limit

	// Build optional filter fragments on columns of audit_control (plus audit_id),
	// so count queries need no extra JOINs (team_id, owner_id, audit_id, status and
	// control_number are all on the base table).
	teamSQL, teamArgs := buildIntInFilter("c.team_id", req.TeamIDs)
	ownerSQL, ownerArgs := buildIntInFilter("c.owner_id", req.OwnerIDs)
	auditSQL, auditArgs := buildIntInFilter("c.audit_id", req.AuditIDs)
	statusSQL, statusArgs := buildStringInFilter("c.status", req.Statuses)
	ctrlSQL, ctrlArgs := buildLikeFilter("c.control_number", req.ControlNumber)
	filterSQL := teamSQL + ownerSQL + auditSQL + statusSQL + ctrlSQL
	filterArgs := make([]any, 0, len(teamArgs)+len(ownerArgs)+len(auditArgs)+len(statusArgs)+len(ctrlArgs))
	filterArgs = append(filterArgs, teamArgs...)
	filterArgs = append(filterArgs, ownerArgs...)
	filterArgs = append(filterArgs, auditArgs...)
	filterArgs = append(filterArgs, statusArgs...)
	filterArgs = append(filterArgs, ctrlArgs...)

	// Due-date sort direction. Controlled string (never user input), safe to inline.
	dueDir := "ASC"
	if req.DueSortDesc {
		dueDir = "DESC"
	}

	var items []domain.DashboardControlItem
	var total int
	var err error

	switch req.Tab {
	case domain.WorkQueueTabActionItems:
		statusFilter, ok := r.actionItemsStatusFilter(req.WorkQueueClass)
		if !ok {
			return &domain.WorkQueuePage{Items: []domain.DashboardControlItem{}, Total: 0, Page: page, Limit: limit}, nil
		}
		// count — c.team_id and c.owner_id are on audit_control; no extra JOINs needed
		cq := fmt.Sprintf(`SELECT COUNT(*) FROM audit_control c JOIN audit a ON a.id = c.audit_id %s AND %s%s`, baseWhere, statusFilter, filterSQL) // #nosec G201
		cqArgs := append(args, filterArgs...)
		if err := r.db.QueryRowContext(ctx, cq, cqArgs...).Scan(&total); err != nil {
			return nil, err
		}
		// page
		q := fmt.Sprintf(`
			SELECT c.id, c.audit_id, COALESCE(a.display_name, a.name),
			       c.control_number,
			       c.description,
			       c.status,
			       COALESCE(DATE_FORMAT(`+workDueDate+`,'%%Y-%%m-%%d'),''),
			       COALESCE(t.name,''),
			       COALESCE(u.uuid,''),
			       COALESCE(u.user_type,''),
			       c.team_id, c.owner_id
			FROM audit_control c JOIN audit a ON a.id = c.audit_id
			LEFT JOIN audit_team t ON t.id = c.team_id
			LEFT JOIN `+"`user`"+` u ON u.id = c.owner_id
			%s AND %s%s ORDER BY `+workDueDate+` %s, c.id ASC LIMIT ? OFFSET ?`, baseWhere, statusFilter, filterSQL, dueDir) // #nosec G201
		pageArgs := append(append(args, filterArgs...), limit, offset)
		items, err = r.scanControlItems(ctx, q, pageArgs)

	case domain.WorkQueueTabDueSoon:
		// Due soon is a date concern, not a role/action concern — every non-terminal
		// status is included, matching queryDueSoonItems above.
		dueSoonWhere := fmt.Sprintf(`%s AND c.status != 'COMPLETE' AND `+workDueDate+` IS NOT NULL AND `+workDueDate+` BETWEEN CURDATE() AND DATE_ADD(CURDATE(), INTERVAL 7 DAY)%s`, baseWhere, filterSQL) // #nosec G201
		cq := fmt.Sprintf(`SELECT COUNT(*) FROM audit_control c JOIN audit a ON a.id = c.audit_id %s`, dueSoonWhere)                                                                                       // #nosec G201
		cqArgs := append(args, filterArgs...)
		if err := r.db.QueryRowContext(ctx, cq, cqArgs...).Scan(&total); err != nil {
			return nil, err
		}
		q := fmt.Sprintf(`
			SELECT c.id, c.audit_id, COALESCE(a.display_name, a.name),
			       c.control_number,
			       c.description,
			       c.status,
			       COALESCE(DATE_FORMAT(`+workDueDate+`,'%%Y-%%m-%%d'),''),
			       COALESCE(t.name,''),
			       COALESCE(u.uuid,''),
			       COALESCE(u.user_type,''),
			       c.team_id, c.owner_id
			FROM audit_control c JOIN audit a ON a.id = c.audit_id
			LEFT JOIN audit_team t ON t.id = c.team_id
			LEFT JOIN `+"`user`"+` u ON u.id = c.owner_id
			%s ORDER BY `+workDueDate+` %s, c.id ASC LIMIT ? OFFSET ?`, dueSoonWhere, dueDir) // #nosec G201
		pageArgs := append(append(args, filterArgs...), limit, offset)
		items, err = r.scanControlItems(ctx, q, pageArgs)

	case domain.WorkQueueTabPending, domain.WorkQueueTabValidation, domain.WorkQueueTabAllPending, domain.WorkQueueTabCompleted:
		// All three are fixed status-set lists shown to every role the same way
		// (unlike Action Items, which is role-scoped) — only the status set differs.
		statusFilter := pendingStatusFilter
		switch req.Tab {
		case domain.WorkQueueTabValidation:
			statusFilter = validationStatusFilter
		case domain.WorkQueueTabAllPending:
			statusFilter = allPendingStatusFilter
		case domain.WorkQueueTabCompleted:
			statusFilter = completedStatusFilter
		}
		statusWhere := fmt.Sprintf(`%s AND %s%s`, baseWhere, statusFilter, filterSQL)                               // #nosec G201
		cq := fmt.Sprintf(`SELECT COUNT(*) FROM audit_control c JOIN audit a ON a.id = c.audit_id %s`, statusWhere) // #nosec G201
		cqArgs := append(args, filterArgs...)
		if err := r.db.QueryRowContext(ctx, cq, cqArgs...).Scan(&total); err != nil {
			return nil, err
		}
		q := fmt.Sprintf(`
			SELECT c.id, c.audit_id, COALESCE(a.display_name, a.name),
			       c.control_number,
			       c.description,
			       c.status,
			       COALESCE(DATE_FORMAT(`+workDueDate+`,'%%Y-%%m-%%d'),''),
			       COALESCE(t.name,''),
			       COALESCE(u.uuid,''),
			       COALESCE(u.user_type,''),
			       c.team_id, c.owner_id
			FROM audit_control c JOIN audit a ON a.id = c.audit_id
			LEFT JOIN audit_team t ON t.id = c.team_id
			LEFT JOIN `+"`user`"+` u ON u.id = c.owner_id
			%s ORDER BY `+workDueDate+` %s, c.id ASC LIMIT ? OFFSET ?`, statusWhere, dueDir) // #nosec G201
		pageArgs := append(append(args, filterArgs...), limit, offset)
		items, err = r.scanControlItems(ctx, q, pageArgs)

	default: // overdue
		overdueWhere := fmt.Sprintf(`%s AND `+workDueDate+` IS NOT NULL AND `+workDueDate+` < CURDATE() AND c.status != 'COMPLETE'%s`, baseWhere, filterSQL) // #nosec G201
		cq := fmt.Sprintf(`SELECT COUNT(*) FROM audit_control c JOIN audit a ON a.id = c.audit_id %s`, overdueWhere)                                         // #nosec G201
		cqArgs := append(args, filterArgs...)
		if err := r.db.QueryRowContext(ctx, cq, cqArgs...).Scan(&total); err != nil {
			return nil, err
		}
		q := fmt.Sprintf(`
			SELECT c.id, c.audit_id, COALESCE(a.display_name, a.name),
			       c.control_number,
			       c.description,
			       c.status,
			       DATE_FORMAT(`+workDueDate+`,'%%Y-%%m-%%d'),
			       COALESCE(t.name,''),
			       COALESCE(u.uuid,''),
			       COALESCE(u.user_type,''),
			       c.team_id, c.owner_id
			FROM audit_control c JOIN audit a ON a.id = c.audit_id
			LEFT JOIN audit_team t ON t.id = c.team_id
			LEFT JOIN `+"`user`"+` u ON u.id = c.owner_id
			%s ORDER BY `+workDueDate+` %s, c.id ASC LIMIT ? OFFSET ?`, overdueWhere, dueDir) // #nosec G201
		pageArgs := append(append(args, filterArgs...), limit, offset)
		items, err = r.scanControlItems(ctx, q, pageArgs)
	}

	if err != nil {
		return nil, err
	}
	return &domain.WorkQueuePage{Items: items, Total: total, Page: page, Limit: limit}, nil
}

func (r *dashboardRepo) scanControlItems(ctx context.Context, q string, args []any) ([]domain.DashboardControlItem, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []domain.DashboardControlItem{}
	for rows.Next() {
		var item domain.DashboardControlItem
		if err := rows.Scan(&item.ControlID, &item.AuditID, &item.AuditName, &item.ControlNumber, &item.Description, &item.Status, &item.DueDate, &item.Team, &item.ProcessOwnerUUID, &item.ProcessOwnerUserType, &item.TeamID, &item.OwnerID); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

func (r *dashboardRepo) queryOverdueControls(ctx context.Context, baseWhere string, scopeArgs []any) ([]domain.DashboardControlItem, error) {
	q := fmt.Sprintf(`
		SELECT c.id, c.audit_id, COALESCE(a.display_name, a.name),
		       c.control_number,
		       c.description,
		       c.status,
		       DATE_FORMAT(`+workDueDate+`,'%%Y-%%m-%%d'),
		       COALESCE(t.name,''),
		       COALESCE(u.uuid,''),
			       COALESCE(u.user_type,''),
		       c.team_id, c.owner_id
		FROM audit_control c JOIN audit a ON a.id = c.audit_id
		LEFT JOIN audit_team t ON t.id = c.team_id
		LEFT JOIN `+"`user`"+` u ON u.id = c.owner_id
		%s AND `+workDueDate+` IS NOT NULL AND `+workDueDate+` < CURDATE() AND c.status != 'COMPLETE'
		ORDER BY `+workDueDate+` ASC LIMIT 100`, baseWhere) // #nosec G201
	return r.scanControlItems(ctx, q, scopeArgs)
}
