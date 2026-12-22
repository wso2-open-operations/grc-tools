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
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/middleware"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

const testGuideURL = "https://example.com/guide"

func TestHelpURLsNamedOnRisk(t *testing.T) {
	user := &middleware.UserInfo{Subject: "sub", Email: "u@example.com"}
	noGrants := func(c context.Context) context.Context {
		return privilege.WithContext(middleware.WithUserInfo(c, user), map[string]bool{})
	}

	tests := []struct {
		name  string
		named func(context.Context) (bool, error)
		want  string
	}{
		{"no grants, named on a risk", func(context.Context) (bool, error) { return true, nil }, testGuideURL},
		{"no grants, not named on a risk", func(context.Context) (bool, error) { return false, nil }, ""},
		{"no grants, lookup fails", func(context.Context) (bool, error) { return false, errors.New("boom") }, ""},
		{"no grants, no lookup wired", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			RegisterRoutes(mux, Deps{UserGuideURL: testGuideURL, RiskProcedureURL: testGuideURL, NamedOnRisk: tt.named})
			for _, path := range []string{"/api/v1/meta/user-guide-url", "/api/v1/meta/risk-procedure-url"} {
				req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(noGrants(context.Background()))
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				var got helpURLResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("decode body %q: %v", rec.Body.String(), err)
				}
				if got.URL != tt.want {
					t.Errorf("%s: url = %q, want %q", path, got.URL, tt.want)
				}
			}
		})
	}
}

func TestPrivilegedCallerSkipsRiskLookup(t *testing.T) {
	user := &middleware.UserInfo{Subject: "sub", Email: "u@example.com"}
	mux := http.NewServeMux()
	RegisterRoutes(mux, Deps{UserGuideURL: testGuideURL, NamedOnRisk: func(context.Context) (bool, error) {
		t.Error("lookup must not run for a caller who already holds a privilege")
		return false, nil
	}})
	ctx := privilege.WithContext(middleware.WithUserInfo(context.Background(), user), map[string]bool{"risk:view": true})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/meta/user-guide-url", nil).WithContext(ctx)
	mux.ServeHTTP(httptest.NewRecorder(), req)
}

func TestUserGuideURLAccess(t *testing.T) {
	user := &middleware.UserInfo{Subject: "sub", Email: "u@example.com"}

	tests := []struct {
		name string
		ctx  func(context.Context) context.Context
		want string
	}{
		{
			name: "allow-all dev mode (authenticated, nil privilege map)",
			ctx:  func(c context.Context) context.Context { return middleware.WithUserInfo(c, user) },
			want: testGuideURL,
		},
		{
			name: "caller with no grants (empty privilege map)",
			ctx: func(c context.Context) context.Context {
				return privilege.WithContext(middleware.WithUserInfo(c, user), map[string]bool{})
			},
			want: "",
		},
		{
			name: "caller whose privileges are all false",
			ctx: func(c context.Context) context.Context {
				return privilege.WithContext(middleware.WithUserInfo(c, user), map[string]bool{"risk:view": false})
			},
			want: "",
		},
		{
			name: "caller with at least one privilege",
			ctx: func(c context.Context) context.Context {
				return privilege.WithContext(middleware.WithUserInfo(c, user), map[string]bool{"risk:view": true})
			},
			want: testGuideURL,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			RegisterRoutes(mux, Deps{UserGuideURL: testGuideURL, RiskProcedureURL: testGuideURL})

			for _, path := range []string{"/api/v1/meta/user-guide-url", "/api/v1/meta/risk-procedure-url"} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req = req.WithContext(tt.ctx(req.Context()))
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)

				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", rec.Code)
				}
				var got helpURLResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("decode body %q: %v", rec.Body.String(), err)
				}
				if got.URL != tt.want {
					t.Errorf("%s: url = %q, want %q", path, got.URL, tt.want)
				}
			}
		})
	}
}

func TestComplianceCalendarURLNeedsNoPrivilege(t *testing.T) {
	user := &middleware.UserInfo{Subject: "sub", Email: "u@example.com"}
	mux := http.NewServeMux()
	RegisterRoutes(mux, Deps{ComplianceCalendarURL: "https://example.com/calendar"})

	// A caller holding no GRC grant at all still gets the link.
	ctx := privilege.WithContext(middleware.WithUserInfo(context.Background(), user), map[string]bool{})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/meta/compliance-calendar-url", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	var got helpURLResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	if got.URL != "https://example.com/calendar" {
		t.Errorf("url = %q, want the configured calendar URL", got.URL)
	}
}

func TestComplianceURLNeedsNoPrivilege(t *testing.T) {
	user := &middleware.UserInfo{Subject: "sub", Email: "u@example.com"}
	mux := http.NewServeMux()
	RegisterRoutes(mux, Deps{ComplianceURL: "https://example.com/compliance"})

	// A caller holding no GRC grant at all still gets the link.
	ctx := privilege.WithContext(middleware.WithUserInfo(context.Background(), user), map[string]bool{})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/meta/compliance-url", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	var got helpURLResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	if got.URL != "https://example.com/compliance" {
		t.Errorf("url = %q, want the configured compliance URL", got.URL)
	}
}
