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

package grant

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/entityclient"
)

// entityServer routes the entity's grant endpoints to handler and records the
// last request body.
func entityServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body map[string]any)) Repository {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
		handler(w, r, body)
	}))
	t.Cleanup(srv.Close)
	return NewRepository(entityclient.New(srv.URL))
}

func TestForUUID_ManagedAuditors(t *testing.T) {
	repo := entityServer(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{"userId":9,"userType":"EXTERNAL","grants":[],"managedAuditors":[{"id":4,"uuid":"u-4"}]}`))
	})
	c, err := repo.ForUUID(context.Background(), "admin-uuid")
	if err != nil {
		t.Fatal(err)
	}
	if want := []ManagedAuditor{{ID: 4, UUID: "u-4"}}; !reflect.DeepEqual(c.ManagedAuditors, want) {
		t.Errorf("ManagedAuditors = %+v, want %+v", c.ManagedAuditors, want)
	}
}

// An entity that predates the feature omits the field: no managed auditors.
func TestForUUID_NoManagedAuditorsField(t *testing.T) {
	repo := entityServer(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{"userId":9,"userType":"EXTERNAL","grants":[]}`))
	})
	c, err := repo.ForUUID(context.Background(), "u")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.ManagedAuditors) != 0 {
		t.Errorf("ManagedAuditors = %+v, want none", c.ManagedAuditors)
	}
}

func TestCreateGrant_ManagedAuditorIDs(t *testing.T) {
	var got map[string]any
	repo := entityServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		got = body
		_, _ = w.Write([]byte(`{}`))
	})
	ctx := context.Background()

	if _, err := repo.CreateGrant(ctx, 9, CreateGrantRequest{RoleID: 3, ScopeType: "GLOBAL", CreatedBy: "a", ManagedAuditorIDs: []int{4, 5}}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got["managedAuditorIds"], []any{float64(4), float64(5)}) {
		t.Errorf("managedAuditorIds = %v, want [4 5]", got["managedAuditorIds"])
	}

	// A plain grant's payload must be exactly what it was before the feature.
	if _, err := repo.CreateGrant(ctx, 9, CreateGrantRequest{RoleID: 3, ScopeType: "GLOBAL", CreatedBy: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, present := got["managedAuditorIds"]; present {
		t.Errorf("managedAuditorIds must be omitted when nil, got %v", got)
	}

	// An explicit empty list must reach the entity so it can clear the set.
	if _, err := repo.CreateGrant(ctx, 9, CreateGrantRequest{RoleID: 3, ScopeType: "GLOBAL", CreatedBy: "a", ManagedAuditorIDs: []int{}}); err != nil {
		t.Fatal(err)
	}
	if v, present := got["managedAuditorIds"]; !present || !reflect.DeepEqual(v, []any{}) {
		t.Errorf("managedAuditorIds = %v (present=%v), want explicit []", v, present)
	}
}

func TestManagedAuditorsRoundTrip(t *testing.T) {
	var method, path string
	var body map[string]any
	repo := entityServer(t, func(w http.ResponseWriter, r *http.Request, b map[string]any) {
		method, path, body = r.Method, r.URL.Path, b
		_, _ = w.Write([]byte(`{"auditors":null}`))
	})
	ctx := context.Background()

	got, err := repo.GetManagedAuditors(ctx, 9)
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodGet || path != "/grants/user/9/managed-auditors" {
		t.Errorf("got %s %s", method, path)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("a null auditors list must come back as an empty non-nil slice, got %#v", got)
	}

	if _, err := repo.SetManagedAuditors(ctx, 9, nil, "admin-uuid"); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPut || path != "/grants/user/9/managed-auditors" {
		t.Errorf("got %s %s", method, path)
	}
	if !reflect.DeepEqual(body["auditorIds"], []any{}) || body["updatedBy"] != "admin-uuid" {
		t.Errorf("body = %v, want empty auditorIds and updatedBy", body)
	}
}
