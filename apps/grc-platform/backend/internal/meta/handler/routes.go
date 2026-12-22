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

// Package handler contains small, cross-module endpoints that answer with a
// single piece of static configuration rather than any module's own data.
package handler

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/response"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/routeguard"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/auth"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/shared/privilege"
)

// Deps holds dependencies for the meta handlers.
type Deps struct {
	// UserGuideURL is GRC_USER_GUIDE_URL (config.Config.UserGuideURL). May be
	// "", meaning not configured — the caller (One WSO2's Security and
	// Compliance rail) hides its "User Guide" row rather than treating an
	// empty string as an error.
	UserGuideURL string
	// RiskProcedureURL is GRC_RISK_PROCEDURE_URL; same semantics as UserGuideURL.
	RiskProcedureURL string
	// NamedOnRisk reports whether the caller is named as an action owner on a
	// risk — the one way to reach the Risk Hub with no privilege at all. It
	// lets such callers see the help links. May be nil (treated as false).
	NamedOnRisk func(ctx context.Context) (bool, error)
	// ComplianceCalendarURL is GRC_COMPLIANCE_CALENDAR_URL. Unlike the links
	// above it is not withheld from callers with no GRC privilege: every
	// internal employee sees it. External callers never reach the handler
	// (routeguard).
	ComplianceCalendarURL string
	// ComplianceURL is GRC_COMPLIANCE_URL, the SOP-Governance "Compliance"
	// link. Same access rule as ComplianceCalendarURL: no privilege check, every
	// internal employee sees it (external callers never reach the handler).
	ComplianceURL string
}

type helpURLResponse struct {
	URL string `json:"url"`
}

// urlHandler serves a configured help link, withheld (empty) from callers with
// no access to the GRC Platform: no privilege and not named on any risk.
func urlHandler(configured string, namedOnRisk func(context.Context) (bool, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		url := configured
		if url != "" && !holdsAnyPrivilege(r) && !isNamedOnRisk(r, namedOnRisk) {
			url = ""
		}
		response.WriteJSONValue(w, http.StatusOK, helpURLResponse{URL: url})
	}
}

// RegisterRoutes mounts the meta routes onto mux.
func RegisterRoutes(mux routeguard.Router, deps Deps) {
	mux.HandleFunc("GET /api/v1/meta/user-guide-url", urlHandler(deps.UserGuideURL, deps.NamedOnRisk))
	mux.HandleFunc("GET /api/v1/meta/risk-procedure-url", urlHandler(deps.RiskProcedureURL, deps.NamedOnRisk))
	mux.HandleFunc("GET /api/v1/meta/compliance-url", func(w http.ResponseWriter, r *http.Request) {
		response.WriteJSONValue(w, http.StatusOK, helpURLResponse{URL: deps.ComplianceURL})
	})
	mux.HandleFunc("GET /api/v1/meta/compliance-calendar-url", func(w http.ResponseWriter, r *http.Request) {
		response.WriteJSONValue(w, http.StatusOK, helpURLResponse{URL: deps.ComplianceCalendarURL})
	})
}

// holdsAnyPrivilege reports whether the caller has access to at least one
// GRC Platform privilege. Local dev allow-all mode counts as access. A caller
// with none may still be an Action Owner; see isNamedOnRisk.
func holdsAnyPrivilege(r *http.Request) bool {
	if auth.AllowAll(r.Context()) {
		return true
	}
	for _, held := range privilege.FromContext(r.Context()) {
		if held {
			return true
		}
	}
	return false
}

// isNamedOnRisk reports whether a caller holding no privilege is an Action
// Owner on some risk, which gives them Risk Hub access by identity alone. A
// lookup failure counts as "no": the link is a convenience, so a transient
// store error hides it rather than failing the request.
func isNamedOnRisk(r *http.Request, lookup func(context.Context) (bool, error)) bool {
	if lookup == nil {
		return false
	}
	named, err := lookup(r.Context())
	if err != nil {
		slog.WarnContext(r.Context(), "meta: risk involvement lookup failed; withholding help link", "error", err)
		return false
	}
	return named
}
