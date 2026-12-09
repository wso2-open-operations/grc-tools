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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/model"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/repository"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/audit/service"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/middleware"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/grant"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

const (
	adminUserID     = 90
	managedAuditor  = 42
	otherAuditor    = 43
	managedAuditUID = "auditor-uuid-42"
)

// adminRequest builds a request as an External Auditor Admin managing
// managedAuditor, holding the given global privileges.
func adminRequest(t *testing.T, global map[string]bool) *http.Request {
	t.Helper()
	set := grant.NewForTest(global, nil, 1)
	ctx := middleware.WithUserInfo(context.Background(), &middleware.UserInfo{
		Subject: "admin-uuid", UserID: adminUserID,
		ManagedAuditorIDs: []int{managedAuditor}, ManagedAuditorUUIDs: []string{managedAuditUID},
	})
	ctx = grant.WithContext(ctx, set)
	ctx = privilege.WithContext(ctx, set.PrivilegeMap())
	return httptest.NewRequest(http.MethodPost, "/x", nil).WithContext(ctx)
}

func controlWithAuditor(id *int) *model.AuditControl {
	return &model.AuditControl{ID: 7, AuditorID: id}
}

func intPtr(i int) *int { return &i }

func TestRequireAssignedAuditor_ManagedAuditor(t *testing.T) {
	tests := []struct {
		name    string
		auditor *int
		priv    map[string]bool
		want    bool
	}{
		{"managed auditor's control passes", intPtr(managedAuditor), externalAuditor, true},
		{"unmanaged auditor's control is forbidden", intPtr(otherAuditor), externalAuditor, false},
		{"unassigned control is forbidden", nil, externalAuditor, false},
		{"managed auditor but no auditor privilege is forbidden", intPtr(managedAuditor), map[string]bool{}, false},
		{"ManageControls bypasses regardless", intPtr(otherAuditor), map[string]bool{privilege.ManageControls: true}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			got := requireAssignedAuditor(rec, adminRequest(t, tc.priv), controlWithAuditor(tc.auditor), privilege.ValidateEvidence)
			if got != tc.want {
				t.Fatalf("requireAssignedAuditor = %v, want %v", got, tc.want)
			}
			if !got && rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403", rec.Code)
			}
		})
	}
}

// With no managed auditors the gate is exactly the old own-id equality.
func TestRequireAssignedAuditor_NoManagedAuditorsUnchanged(t *testing.T) {
	req := requestAs(t, visAuditorUserID, externalAuditor, "/x", nil)
	rec := httptest.NewRecorder()
	if !requireAssignedAuditor(rec, req, controlWithAuditor(intPtr(visAuditorUserID)), privilege.ValidateEvidence) {
		t.Fatal("the control's own auditor must pass")
	}
	rec = httptest.NewRecorder()
	if requireAssignedAuditor(rec, req, controlWithAuditor(intPtr(otherAuditor)), privilege.ValidateEvidence) {
		t.Fatal("another auditor's control must be forbidden")
	}
}

func TestVisibilityGatesAcceptManagedAuditor(t *testing.T) {
	// External-auditor admin: only the external-auditor privileges, no internal one.
	req := adminRequest(t, externalAuditor)
	if !canViewEvidence(req, controlWithAuditor(intPtr(managedAuditor))) {
		t.Error("canViewEvidence: managed auditor's control must be visible")
	}
	if canViewEvidence(req, controlWithAuditor(intPtr(otherAuditor))) {
		t.Error("canViewEvidence: unmanaged auditor's control must stay hidden")
	}
	if !canViewPopulation(req, controlWithAuditor(intPtr(managedAuditor))) {
		t.Error("canViewPopulation: managed auditor's control must be visible")
	}
	if canViewPopulation(req, controlWithAuditor(intPtr(otherAuditor))) {
		t.Error("canViewPopulation: unmanaged auditor's control must stay hidden")
	}
}

func TestIsAuditorOrManager(t *testing.T) {
	admin := &middleware.UserInfo{UserID: 1, ManagedAuditorIDs: []int{5, 6}}
	for _, tc := range []struct {
		name    string
		actor   *middleware.UserInfo
		auditor *int
		want    bool
	}{
		{"self", admin, intPtr(1), true},
		{"managed", admin, intPtr(6), true},
		{"other", admin, intPtr(7), false},
		{"nil auditor", admin, nil, false},
		{"nil actor", nil, intPtr(1), false},
	} {
		if got := isAuditorOrManager(tc.actor, tc.auditor); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestOnBehalfOfContext(t *testing.T) {
	// recorder captures the details the trail service would persist.
	rec := &captureTrailRepo{}
	svc := service.NewTrailService(rec)
	write := func(ctx context.Context) map[string]any {
		rec.details = ""
		if err := svc.RecordControlAction(ctx, 2, 7, "APPROVED", "admin-uuid", map[string]any{"to": "X"}); err != nil {
			t.Fatal(err)
		}
		var d map[string]any
		if err := json.Unmarshal([]byte(rec.details), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}

	// Managed auditor's control: tagged, with the auditor's id and uuid.
	req := adminRequest(t, externalAuditor)
	d := write(onBehalfOfContext(req.Context(), controlWithAuditor(intPtr(managedAuditor))))
	if d["onBehalfOfUserId"] != float64(managedAuditor) || d["onBehalfOfUuid"] != managedAuditUID {
		t.Errorf("details = %v, want on-behalf-of auditor %d / %s", d, managedAuditor, managedAuditUID)
	}
	if d["to"] != "X" {
		t.Errorf("existing details must be preserved, got %v", d)
	}

	// The admin's own control (auditor == actor), a ManageControls bypass, and
	// an unmanaged auditor's control: never tagged.
	own := adminRequest(t, externalAuditor)
	if d := write(onBehalfOfContext(own.Context(), controlWithAuditor(intPtr(adminUserID)))); d["onBehalfOfUserId"] != nil {
		t.Errorf("own control must not be tagged: %v", d)
	}
	bypass := adminRequest(t, map[string]bool{privilege.ManageControls: true})
	if d := write(onBehalfOfContext(bypass.Context(), controlWithAuditor(intPtr(managedAuditor)))); d["onBehalfOfUserId"] != nil {
		t.Errorf("ManageControls bypass must not be tagged: %v", d)
	}
	if d := write(onBehalfOfContext(req.Context(), controlWithAuditor(intPtr(otherAuditor)))); d["onBehalfOfUserId"] != nil {
		t.Errorf("unmanaged auditor's control must not be tagged: %v", d)
	}
}

func TestOnBehalfOfFromDetails(t *testing.T) {
	got := onBehalfOfFromDetails(json.RawMessage(`{"to":"X","onBehalfOfUserId":42,"onBehalfOfUuid":"u-42"}`))
	if got == nil || got.UserID != 42 || got.UUID != "u-42" {
		t.Fatalf("got %+v", got)
	}
	for _, raw := range []string{``, `{"to":"X"}`, `not json`, `[1]`} {
		if onBehalfOfFromDetails(json.RawMessage(raw)) != nil {
			t.Errorf("details %q must yield no on-behalf-of", raw)
		}
	}
}

// captureTrailRepo records the details of the last Create.
type captureTrailRepo struct {
	repository.TrailRepository
	details string
}

func (c *captureTrailRepo) Create(_ context.Context, _ int, _, _ *int, _, details, _ string) error {
	c.details = details
	return nil
}
