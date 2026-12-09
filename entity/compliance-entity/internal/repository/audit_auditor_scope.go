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

import "github.com/wso2-open-operations/grc-tools/entity/compliance-entity/internal/domain"

// assignedAuditorPredicate is the ONE predicate for "this control is audited by
// the caller": the control's own auditor, or an auditor the caller manages as an
// External Auditor Admin. Every visibility check that compares auditor_id to the
// caller must go through here (all ScopeAssigned branches and the additive
// ScopeTeam "anything they audit" term), so the rule cannot drift between them.
//
// Fail-closed and immediately revocable: the managed set only counts while the
// admin still holds an ACTIVE grant of an ACTIVE admin role, re-checked on every
// query. Revoking the grant therefore removes the access on the next request,
// even if audit_auditor_admin_member rows linger.
//
// alias is the audit_control alias. The predicate takes two args, both the
// caller's user id. Returns a bare parenthesised predicate with no leading AND.
func assignedAuditorPredicate(alias string, userID int) (string, []any) {
	pred := "(" + alias + ".auditor_id = ? OR " + alias + ".auditor_id IN (" +
		"SELECT m.auditor_user_id FROM audit_auditor_admin_member m WHERE m.admin_user_id = ? AND EXISTS (" +
		"SELECT 1 FROM user_role_grant g JOIN `role` r ON r.id = g.role_id " +
		"WHERE g.user_id = m.admin_user_id AND g.status = 'ACTIVE' AND r.status = 'ACTIVE' " +
		"AND r.role_name = '" + domain.ExternalAuditorAdminRoleName + "')))"
	return pred, []any{userID, userID}
}
