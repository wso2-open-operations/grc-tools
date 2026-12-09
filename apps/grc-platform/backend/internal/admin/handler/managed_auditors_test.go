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
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/middleware"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/grant"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
	userentity "github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/user"
)

// managedGrants records the managed-auditor and grant calls it receives.
type managedGrants struct {
	grant.Repository
	getID, setID  int
	setIDs        []int
	setUpdatedBy  string
	created       grant.CreateGrantRequest
	returnAuditor []grant.ManagedAuditor
}

func (m *managedGrants) GetManagedAuditors(_ context.Context, id int) ([]grant.ManagedAuditor, error) {
	m.getID = id
	return m.returnAuditor, nil
}

func (m *managedGrants) SetManagedAuditors(_ context.Context, id int, ids []int, by string) ([]grant.ManagedAuditor, error) {
	m.setID, m.setIDs, m.setUpdatedBy = id, ids, by
	return m.returnAuditor, nil
}

func (m *managedGrants) CreateGrant(_ context.Context, _ int, req grant.CreateGrantRequest) (grant.Grant, error) {
	m.created = req
	return grant.Grant{}, nil
}

type noUsers struct{ userentity.Repository }

func (noUsers) GetByID(context.Context, int) (*userentity.User, error) { return nil, nil }

func adminReq(method, body string, manageUsers bool) *http.Request {
	privs := map[string]bool{}
	if manageUsers {
		privs[privilege.ManageUsers] = true
	}
	set := grant.NewForTest(privs, nil, 1)
	ctx := middleware.WithUserInfo(context.Background(), &middleware.UserInfo{Subject: "console-admin"})
	ctx = grant.WithContext(ctx, set)
	ctx = privilege.WithContext(ctx, set.PrivilegeMap())
	r := httptest.NewRequest(method, "/x", bytes.NewBufferString(body)).WithContext(ctx)
	r.SetPathValue("id", "9")
	return r
}

func TestManagedAuditorsRoutes_RequireManageUsers(t *testing.T) {
	d := &Deps{Grants: &managedGrants{}, Users: noUsers{}}
	for name, h := range map[string]func(http.ResponseWriter, *http.Request){
		"get": d.handleGetManagedAuditors,
		"set": d.handleSetManagedAuditors,
	} {
		rec := httptest.NewRecorder()
		h(rec, adminReq(http.MethodPut, `{"auditorIds":[1]}`, false))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", name, rec.Code)
		}
	}
}

func TestGetManagedAuditors_AlwaysArray(t *testing.T) {
	g := &managedGrants{}
	d := &Deps{Grants: g, Users: noUsers{}}
	rec := httptest.NewRecorder()
	d.handleGetManagedAuditors(rec, adminReq(http.MethodGet, "", true))
	if rec.Code != http.StatusOK || g.getID != 9 {
		t.Fatalf("status = %d, id = %d", rec.Code, g.getID)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"auditors":[]}` {
		t.Errorf("body = %s, want an empty auditors array", got)
	}
}

func TestSetManagedAuditors_UpdatedByIsCallerNotBody(t *testing.T) {
	g := &managedGrants{returnAuditor: []grant.ManagedAuditor{{ID: 4, UUID: "u-4"}}}
	d := &Deps{Grants: g, Users: noUsers{}}
	rec := httptest.NewRecorder()
	d.handleSetManagedAuditors(rec, adminReq(http.MethodPut, `{"auditorIds":[4],"updatedBy":"spoofed"}`, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if g.setID != 9 || len(g.setIDs) != 1 || g.setIDs[0] != 4 {
		t.Errorf("set called with id=%d ids=%v", g.setID, g.setIDs)
	}
	if g.setUpdatedBy != "console-admin" {
		t.Errorf("updatedBy = %q, want the authenticated caller", g.setUpdatedBy)
	}
	if !strings.Contains(rec.Body.String(), `"uuid":"u-4"`) {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestSetManagedAuditors_EmptyAndBadID(t *testing.T) {
	g := &managedGrants{}
	d := &Deps{Grants: g, Users: noUsers{}}
	rec := httptest.NewRecorder()
	d.handleSetManagedAuditors(rec, adminReq(http.MethodPut, `{"auditorIds":[]}`, true))
	if rec.Code != http.StatusOK || g.setIDs == nil || len(g.setIDs) != 0 {
		t.Errorf("empty set: status = %d ids = %#v, want 200 and an empty non-nil slice", rec.Code, g.setIDs)
	}

	// A missing, null or misspelt key must not be read as "clear the set".
	for _, body := range []string{`{}`, `{"auditorIds":null}`, `{"auditor_ids":[4,5]}`} {
		g2 := &managedGrants{}
		d2 := &Deps{Grants: g2, Users: noUsers{}}
		rec := httptest.NewRecorder()
		d2.handleSetManagedAuditors(rec, adminReq(http.MethodPut, body, true))
		if rec.Code != http.StatusBadRequest || g2.setID != 0 {
			t.Errorf("body %s: status = %d, set called = %v, want 400 and no write", body, rec.Code, g2.setID != 0)
		}
	}

	r := adminReq(http.MethodPut, `{}`, true)
	r.SetPathValue("id", "abc")
	rec = httptest.NewRecorder()
	d.handleSetManagedAuditors(rec, r)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad id: status = %d, want 400", rec.Code)
	}
}

func TestCreateGrant_PassesManagedAuditorIDs(t *testing.T) {
	g := &managedGrants{}
	d := &Deps{Grants: g, Users: noUsers{}}
	rec := httptest.NewRecorder()
	d.handleCreateGrant(rec, adminReq(http.MethodPost, `{"roleId":3,"scopeType":"GLOBAL","managedAuditorIds":[4,5]}`, true))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(g.created.ManagedAuditorIDs) != 2 || g.created.ManagedAuditorIDs[1] != 5 {
		t.Errorf("ManagedAuditorIDs = %v, want [4 5]", g.created.ManagedAuditorIDs)
	}
}
