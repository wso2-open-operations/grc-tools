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
	"net/http"

	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/response"
	"github.com/wso2-open-operations/grc-tools/apps/grc-platform/backend/internal/risk/model"
)

// riskInvolvementResponse answers "does this caller reach the Risk Hub through
// the identity axis alone" — i.e. with no grant at all. Today that means being
// named as an action plan's action_owner_id on at least one risk.
type riskInvolvementResponse struct {
	NamedOnRisk bool `json:"namedOnRisk"`
	// CanViewAuditTrail is whether the caller may open Risk Hub > Audit Trail,
	// which is limited to named roles (see canViewAuditTrail) and so cannot be
	// read off the privilege list. The frontend turns it into a synthetic
	// RISK_VIEW_AUDIT_TRAIL privilege, like NamedOnRisk becomes RISK_VIEW_RISKS.
	CanViewAuditTrail bool `json:"canViewAuditTrail"`
}

// handleMyRiskInvolvement serves GET /api/v1/risks/me/involvement.
//
// The frontend nav hides the whole Risk Hub section from anyone holding no risk
// privilege (see modules/risk/nav.ts). But an Action Owner may be any employee,
// holding no role anywhere, and must still see the Registers tab for the risk
// they were handed. This endpoint is that missing signal: useRiskPrivileges
// ORs it in as a synthetic RISK_VIEW_RISKS so the section — and only the
// Registers item within it — becomes visible.
//
// Deliberately no privilege gate: gating on a privilege the caller cannot hold
// would defeat the purpose. Authentication is the only requirement.
//
// Implemented as a limit-1 list rather than a bespoke query: this is exactly
// the scoping handleListRisks' holdsNoGrants branch already applies, so "the
// section is visible" stays equivalent to "the Registers list is non-empty".
func (d *Deps) handleMyRiskInvolvement(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireCallerUUID(w, r); !ok {
		return
	}

	namedOnRisk, err := d.CallerNamedOnRisk(r.Context())
	if err != nil {
		response.MapServiceError(r.Context(), w, err, response.ErrMsgInternal)
		return
	}

	resp := riskInvolvementResponse{
		NamedOnRisk:       namedOnRisk,
		CanViewAuditTrail: canViewAuditTrail(r.Context()),
	}

	response.WriteJSONValue(w, http.StatusOK, resp)
}

// CallerNamedOnRisk reports whether the caller is the action owner on at least
// one risk's action plan — the identity-axis signal that lets someone holding
// no grant at all into the Risk Hub. Shared by handleMyRiskInvolvement and the
// meta help-link endpoints, so "may see the Risk Hub" stays one definition.
//
// No platform user row means they cannot be any plan's action_owner_id, so the
// answer is false without touching the risk store.
func (d *Deps) CallerNamedOnRisk(ctx context.Context) (bool, error) {
	callerID, err := d.callerUserID(ctx)
	if err != nil || callerID == nil {
		return false, err
	}
	page, err := d.Risk.List(ctx, model.ListRisksFilter{
		ActionOwnerID: callerID,
		Limit:         1,
	})
	if err != nil {
		return false, err
	}
	return page.Total > 0, nil
}
