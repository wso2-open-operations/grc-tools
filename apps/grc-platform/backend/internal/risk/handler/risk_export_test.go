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
	"encoding/csv"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/grant"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

// pagedRiskSvc serves its items by the filter's Limit/Offset, like the real
// list does, and records every filter it was called with.
type pagedRiskSvc struct {
	fakeRiskSvc
	items []*model.RiskListItem
	total int // overrides len(items) when non-zero
	calls []model.ListRisksFilter
}

func (p *pagedRiskSvc) List(_ context.Context, filter model.ListRisksFilter) (*model.RiskListPage, error) {
	p.calls = append(p.calls, filter)
	total := len(p.items)
	if p.total != 0 {
		total = p.total
	}
	lo := min(filter.Offset, len(p.items))
	hi := min(lo+filter.Limit, len(p.items))
	return &model.RiskListPage{Items: p.items[lo:hi], Total: total, Offset: filter.Offset, Limit: filter.Limit}, nil
}

func makeItems(n int) []*model.RiskListItem {
	items := make([]*model.RiskListItem, n)
	for i := range items {
		items[i] = &model.RiskListItem{ID: i + 1, RiskCode: fmt.Sprintf("R-%d", i+1), RiskTitle: "t"}
	}
	return items
}

func parseExport(t *testing.T, rec *httptest.ResponseRecorder) [][]string {
	t.Helper()
	body := strings.TrimPrefix(rec.Body.String(), "\xEF\xBB\xBF")
	cr := csv.NewReader(strings.NewReader(body))
	cr.FieldsPerRecord = -1 // template blocks have different widths
	rows, err := cr.ReadAll()
	if err != nil {
		t.Fatalf("response is not valid CSV: %v", err)
	}
	return rows
}

// complianceGlobal is what Compliance Admin and Compliance Team hold that
// matters here: org-wide read (see shared_seed_data.sql).
var complianceGlobal = map[string]bool{privilege.ViewRisks: true, privilege.ViewAllRisks: true}

// complianceTeamGrantOn is a Risk Compliance Team grant scoped to one register,
// which the role allows ("Grant GLOBAL for org-wide oversight, or scope to
// specific registers").
func complianceTeamGrantOn(registerID int) grant.Grant {
	return grant.Grant{
		RoleName:      "risk-compliance-team",
		ScopeType:     grant.ScopeRiskTeam,
		ScopeID:       registerID,
		ScopeBasis:    "SOURCE_REGISTER",
		ScopeTeamType: grant.TeamSourceRegister,
	}
}

func exportDeps(risk *pagedRiskSvc) *Deps {
	return &Deps{Risk: risk, Users: fakeUserRepo{uuid: "test-caller-uuid", id: 7}}
}

// TestHandleExportRisks_AllPages: every matching row comes back, however many
// pages that takes, and a client-supplied limit/offset is ignored.
func TestHandleExportRisks_AllPages(t *testing.T) {
	risk := &pagedRiskSvc{items: makeItems(450)}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export?limit=5&offset=100", nil).
		WithContext(contextForGrants(t, complianceGlobal, nil))
	rec := httptest.NewRecorder()

	exportDeps(risk).handleExportRisks(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "attachment; filename=risk-report-") {
		t.Errorf("Content-Disposition = %q", got)
	}
	if !strings.HasPrefix(rec.Body.String(), "\xEF\xBB\xBF") {
		t.Error("missing UTF-8 BOM")
	}
	rows := parseExport(t, rec)
	if len(rows) != 451 { // header + 450
		t.Fatalf("rows = %d, want 451", len(rows))
	}
	if rows[0][0] != "Risk Code" || rows[1][0] != "R-1" || rows[450][0] != "R-450" {
		t.Errorf("unexpected rows: %v / %v / %v", rows[0], rows[1], rows[450])
	}
	if len(risk.calls) != 3 {
		t.Fatalf("List called %d times, want 3", len(risk.calls))
	}
	for i, c := range risk.calls {
		if c.Limit != exportPageSize || c.Offset != i*exportPageSize {
			t.Errorf("call %d: limit/offset = %d/%d", i, c.Limit, c.Offset)
		}
	}
}

// TestHandleExportRisks_FiltersPassedThrough: the filters set in the UI reach
// the query on every page.
func TestHandleExportRisks_FiltersPassedThrough(t *testing.T) {
	risk := &pagedRiskSvc{items: makeItems(250)}
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/risks/export?statuses=APPROVED&level=HIGH,MEDIUM&treatment_strategy=ACCEPT&team_id=3&category_id=4,5&search=abc", nil).
		WithContext(contextForGrants(t, complianceGlobal, nil))
	rec := httptest.NewRecorder()

	exportDeps(risk).handleExportRisks(rec, req)

	if len(risk.calls) != 2 {
		t.Fatalf("List called %d times, want 2", len(risk.calls))
	}
	for i, f := range risk.calls {
		if strings.Join(f.Statuses, ",") != "APPROVED" || strings.Join(f.Levels, ",") != "HIGH,MEDIUM" ||
			strings.Join(f.TreatmentStrategies, ",") != "ACCEPT" || len(f.TeamIDs) != 1 || f.TeamIDs[0] != 3 || f.Search != "abc" ||
			len(f.CategoryIDs) != 2 || f.CategoryIDs[0] != 4 || f.CategoryIDs[1] != 5 {
			t.Errorf("call %d lost a filter: %+v", i, f)
		}
	}
}

// TestHandleExportRisks_TeamScoped: a Compliance Team member scoped to one
// register may export, and gets that register's risks only — the same team
// scoping as the list, on every page.
func TestHandleExportRisks_TeamScoped(t *testing.T) {
	risk := &pagedRiskSvc{items: makeItems(250)}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export", nil).
		WithContext(contextForRealGrants(t, complianceTeamGrantOn(asgardeo)))
	rec := httptest.NewRecorder()

	exportDeps(risk).handleExportRisks(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(risk.calls) != 2 {
		t.Fatalf("List called %d times, want 2", len(risk.calls))
	}
	for i, f := range risk.calls {
		if !containsInt(f.ScopeSourceRegisterIDs, asgardeo) {
			t.Errorf("call %d ScopeSourceRegisterIDs = %v, want to contain %d", i, f.ScopeSourceRegisterIDs, asgardeo)
		}
	}
}

// TestHandleExportRisks_OnlyComplianceAndAssignersMayExport: every other caller
// is refused before anything is queried or written — including callers the list
// serves, such as an Action Owner holding no grants at all. Compliance
// (RISK_VIEW_ALL_RISKS) and Risk Assigners (RISK_CREATE) are allowed.
func TestHandleExportRisks_OnlyComplianceAndAssignersMayExport(t *testing.T) {
	for name, ctx := range map[string]context.Context{
		"risk owner":       contextForRealGrants(t, ownerGrantOn(asgardeo)),
		"management":       contextForGrants(t, map[string]bool{privilege.ManagementApproveRisk: true}, nil),
		"action owner":     contextForGrants(t, nil, nil), // no grants at all
		"audit-only":       contextForRealGrants(t, auditGrantOn(3)),
		"view risks alone": contextForGrants(t, map[string]bool{privilege.ViewRisks: true}, nil),
	} {
		t.Run(name, func(t *testing.T) {
			risk := &pagedRiskSvc{items: makeItems(3)}
			req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export", nil).WithContext(ctx)
			rec := httptest.NewRecorder()

			exportDeps(risk).handleExportRisks(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403", rec.Code)
			}
			if strings.Contains(rec.Header().Get("Content-Type"), "text/csv") || strings.Contains(rec.Body.String(), "R-1") {
				t.Error("a refused caller received CSV data")
			}
			if len(risk.calls) != 0 {
				t.Errorf("service queried %d times for a refused caller", len(risk.calls))
			}
		})
	}
}

// TestHandleExportRisks_AssignerMayExport: a Risk Assigner holding RISK_CREATE
// globally passes the gate and is served through the list's scoping.
func TestHandleExportRisks_AssignerMayExport(t *testing.T) {
	ctx := contextForGrants(t, map[string]bool{privilege.ViewRisks: true, privilege.CreateRisk: true, privilege.UpdateRisk: true}, nil)
	risk := &pagedRiskSvc{items: makeItems(3)}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	exportDeps(risk).handleExportRisks(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

// TestHandleExportRisks_RegisterScopedAssignerMayExport: a Risk Assigner whose
// grant is scoped to one register (no global RISK_VIEW_RISKS) passes the gate
// through RISK_CREATE and is scoped to the risks raised in that register, on
// every page. Nothing routed in from elsewhere, and no escalation-lead widening.
func TestHandleExportRisks_RegisterScopedAssignerMayExport(t *testing.T) {
	assigner := grant.Grant{
		RoleName:      "risk-assigner",
		ScopeType:     grant.ScopeRiskTeam,
		ScopeID:       asgardeo,
		ScopeBasis:    "SOURCE_REGISTER",
		ScopeTeamType: grant.TeamSourceRegister,
	}
	risk := &pagedRiskSvc{items: makeItems(250)}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export", nil).
		WithContext(contextForRealGrants(t, assigner))
	rec := httptest.NewRecorder()

	exportDeps(risk).handleExportRisks(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(risk.calls) != 2 {
		t.Fatalf("List called %d times, want 2", len(risk.calls))
	}
	for i, f := range risk.calls {
		if !containsInt(f.ScopeSourceRegisterIDs, asgardeo) {
			t.Errorf("call %d ScopeSourceRegisterIDs = %v, want to contain %d", i, f.ScopeSourceRegisterIDs, asgardeo)
		}
		if len(f.ScopeAssignmentTeamIDs) != 0 {
			t.Errorf("call %d ScopeAssignmentTeamIDs = %v, want none", i, f.ScopeAssignmentTeamIDs)
		}
		if f.EscalationLeadUUID != "" {
			t.Errorf("call %d EscalationLeadUUID = %q, want empty", i, f.EscalationLeadUUID)
		}
	}
}

// TestHandleExportRisks_ComplianceScopedToNothing: a Compliance Team grant that
// carries no risk team (an AUDIT_TEAM-scoped one) passes the gate but is scoped
// to nothing, so the file is header-only and the service is never queried —
// never an unscoped export.
func TestHandleExportRisks_ComplianceScopedToNothing(t *testing.T) {
	risk := &pagedRiskSvc{items: makeItems(3)}
	g := complianceTeamGrantOn(0)
	g.ScopeType, g.ScopeID = grant.ScopeAuditTeam, 3
	req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export", nil).
		WithContext(contextForRealGrants(t, g))
	rec := httptest.NewRecorder()

	exportDeps(risk).handleExportRisks(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(risk.calls) != 0 {
		t.Errorf("service queried %d times for a caller scoped to nothing", len(risk.calls))
	}
	if rows := parseExport(t, rec); len(rows) != 1 {
		t.Errorf("rows = %d, want header only", len(rows))
	}
}

// TestHandleExportRisks_TooManyRows: over the cap is an error, not a truncated file.
func TestHandleExportRisks_TooManyRows(t *testing.T) {
	risk := &pagedRiskSvc{items: makeItems(10), total: exportMaxRows + 1}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export", nil).
		WithContext(contextForGrants(t, complianceGlobal, nil))
	rec := httptest.NewRecorder()

	exportDeps(risk).handleExportRisks(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	if strings.Contains(rec.Header().Get("Content-Type"), "text/csv") {
		t.Error("an over-cap export must not be a CSV response")
	}
}

func sampleDetail() *model.RiskDetail {
	return &model.RiskDetail{
		RiskCode: "R-1", RiskTitle: `=HYPERLINK("x")`, RiskDescription: "desc",
		SourceRegisterName: "Asgardeo", WorkflowStatus: "APPROVED", ActionOwnerName: "Aaron",
		OwnerName: "Owen", AssignmentTeamName: "Team A", ManagementApproverName: "Mia",
		RiskIdentifiedDate: strp("2026-10-01T00:00:00Z"), ImplementationDate: strp("2026-11-05T00:00:00Z"),
		TreatmentStrategy: strp("REMEDIATE"), ImpactDescription: strp("bad"),
		GitIssueURL: strp("http://g/1"), EmailSubject: strp("subj"),
		GrossScore:           &model.RiskScore{Likelihood: 3, Impact: 3, RiskRating: 9, RiskLevel: "HIGH"},
		EffectiveScore:       &model.RiskScore{Likelihood: 1, Impact: 2, RiskRating: 2, RiskLevel: "LOW"},
		RiskCategories:       []model.RiskCategory{{Name: "Cat1"}, {Name: "Cat2"}},
		ComplianceReferences: []model.ComplianceReference{{Name: "ISO"}},
		ActionPlan: &model.ActionPlanDetail{Steps: []model.ActionPlanStep{
			{Description: strp("one")}, {Description: strp("two")}}},
		Customer: &model.LookupRef{Name: "Acme"}, DeploymentType: &model.LookupRef{Name: "Private"},
		Products: []model.LookupRef{{Name: "IS"}, {Name: "APIM"}}, Environments: []string{"PRODUCTION"},
	}
}

func TestStandardExportRecord(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	got := standardExportRecord(sampleDetail(), now)
	want := []string{"R-1", `'=HYPERLINK("x") - desc`, "Cat1; Cat2", "Asgardeo", "ISO", "2026-10-01", "Owen",
		"bad", "3", "3", "9", "REMEDIATE", "1. one\n2. two", "1", "2", "2", "LOW", "Aaron", "",
		"2026-11-05", "", "APPROVED", "Mia", "http://g/1 | subj", "", "63", "Yes"}
	if len(got) != len(standardExportHeader) || len(want) != len(standardExportHeader) {
		t.Fatalf("got %d cells, want %d, header %d", len(got), len(want), len(standardExportHeader))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("cell %d (%s) = %q, want %q", i, standardExportHeader[i], got[i], want[i])
		}
	}
}

func TestManagedExportRecord(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	got := managedExportRecord(sampleDetail(), now)
	if len(got) != len(managedExportHeader) {
		t.Fatalf("got %d cells, header %d", len(got), len(managedExportHeader))
	}
	byName := map[string]string{}
	for i, h := range managedExportHeader {
		byName[h] = got[i]
	}
	for h, want := range map[string]string{
		"Customer name": "Acme", "Product": "IS; APIM", "Deployment Type": "Private",
		"Environment": "PRODUCTION", "Impact": "3", "Probability": "3", "Risk Value": "9",
		"Revised Impact": "2", "Revised Probability": "1", "Residual Risk Value": "2",
		"Approved by (Name/Section)": "Mia", "Status": "APPROVED",
	} {
		if byName[h] != want {
			t.Errorf("%s = %q, want %q", h, byName[h], want)
		}
	}
}

// A risk with no reassessment shows its gross score as its residual; a closed
// risk is never overdue and has no age.
func TestExportRecord_NoReassessmentAndClosed(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	d := sampleDetail()
	d.EffectiveScore = nil
	d.WorkflowStatus = "CLOSED"
	got := standardExportRecord(d, now)
	if got[13] != "3" || got[14] != "3" || got[15] != "9" {
		t.Errorf("residual = %v, want gross 3/3/9", got[13:16])
	}
	if got[25] != "" || got[26] != "No" {
		t.Errorf("age/overdue = %q/%q, want blank/No", got[25], got[26])
	}
}

// Risks of different templates are written as separate blocks, each under its
// own header.
func TestHandleExportRisks_BlockPerTemplate(t *testing.T) {
	items := []*model.RiskListItem{
		{ID: 1, RiskCode: "M-1", RegisterTemplate: "MANAGED_SERVICES"},
		{ID: 2, RiskCode: "S-1", RegisterTemplate: "STANDARD"},
	}
	risk := &pagedRiskSvc{items: items}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export", nil).
		WithContext(contextForGrants(t, complianceGlobal, nil))
	rec := httptest.NewRecorder()
	exportDeps(risk).handleExportRisks(rec, req)

	rows := parseExport(t, rec)
	// header, S-1, (blank line, skipped by the reader), header, M-1
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4: %v", len(rows), rows)
	}
	if rows[0][1] != "Risk Description/Title" || rows[1][0] != "S-1" || rows[2][1] != "Risk Title" || rows[3][0] != "M-1" {
		t.Errorf("unexpected layout: %v", rows)
	}
}

func assignerGrantOn(registerID int) grant.Grant {
	return grant.Grant{
		RoleName:      "risk-assigner",
		ScopeType:     grant.ScopeRiskTeam,
		ScopeID:       registerID,
		ScopeBasis:    "SOURCE_REGISTER",
		ScopeTeamType: grant.TeamSourceRegister,
	}
}

// TestHandleExportRisks_AssignerWithBroaderViewGrants: holding RISK_CREATE on
// one register must not widen the export to whatever else the caller can see.
// The gate passes through RISK_CREATE alone, so the rows are limited to the
// registers where it is held, even though buildListFilter would otherwise
// leave a GLOBAL viewer unscoped or admit a risk owner's team.
func TestHandleExportRisks_AssignerWithBroaderViewGrants(t *testing.T) {
	globalViewer := grant.Grant{RoleName: "risk-viewer", ScopeType: grant.ScopeGlobal}
	for name, grants := range map[string][]grant.Grant{
		"global viewer plus assigner on one register": {globalViewer, assignerGrantOn(asgardeo)},
		"risk owner on another team plus assigner":    {ownerGrantOn(choreo), assignerGrantOn(asgardeo)},
	} {
		t.Run(name, func(t *testing.T) {
			risk := &pagedRiskSvc{items: makeItems(3)}
			req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export", nil).
				WithContext(contextForRealGrants(t, grants...))
			rec := httptest.NewRecorder()

			exportDeps(risk).handleExportRisks(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if len(risk.calls) == 0 {
				t.Fatal("service never queried")
			}
			for i, f := range risk.calls {
				if len(f.ScopeSourceRegisterIDs) != 1 || f.ScopeSourceRegisterIDs[0] != asgardeo {
					t.Errorf("call %d ScopeSourceRegisterIDs = %v, want [%d] only", i, f.ScopeSourceRegisterIDs, asgardeo)
				}
				if len(f.ScopeAssignmentTeamIDs) != 0 || f.EscalationLeadUUID != "" {
					t.Errorf("call %d widened: assignment=%v escalationLead=%q", i, f.ScopeAssignmentTeamIDs, f.EscalationLeadUUID)
				}
			}
		})
	}
}

// TestHandleExportRisks_AssignerGrantOnNonRegisterTeam: RISK_CREATE held only
// on an ASSIGNMENT-only team (not a register) leaves nothing to export, so the
// file is header-only and the service is never queried — even with a GLOBAL
// viewer grant that would otherwise be unscoped.
func TestHandleExportRisks_AssignerGrantOnNonRegisterTeam(t *testing.T) {
	assigner := assignerGrantOn(asgardeo)
	assigner.ScopeTeamType = grant.TeamAssignment
	globalViewer := grant.Grant{RoleName: "risk-viewer", ScopeType: grant.ScopeGlobal}
	risk := &pagedRiskSvc{items: makeItems(3)}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/risks/export", nil).
		WithContext(contextForRealGrants(t, globalViewer, assigner))
	rec := httptest.NewRecorder()

	exportDeps(risk).handleExportRisks(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(risk.calls) != 0 {
		t.Errorf("service queried %d times, want 0", len(risk.calls))
	}
	if rows := parseExport(t, rec); len(rows) != 1 {
		t.Errorf("rows = %d, want header only", len(rows))
	}
}
