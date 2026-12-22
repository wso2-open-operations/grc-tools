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

// Package routeguard classifies every route by whether an external caller may
// reach it. A second fence behind the per-handler privilege checks.
package routeguard

import "net/http"

// Router is the part of *http.ServeMux route registration uses. An interface so
// the drift test can record patterns; ServeMux will not enumerate its own.
type Router interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// externalVisible answers, per exact route pattern, whether an external caller
// may reach the handler. Every registered pattern must appear here; a test
// fails otherwise. Derived from the external auditor's privileges, the only
// EXTERNAL-assignable role — a second one means re-deriving the whole map.
var externalVisible = map[string]bool{
	// ── Bootstrap ────────────────────────────────────────────────────────────
	// Called unconditionally by the app shell; blocking either dead-ends login.
	"GET /api/v1/me/privileges": true,
	"GET /api/v1/me/profile":    true,

	// ── Meta ─────────────────────────────────────────────────────────────────
	// The User Guide is a help link with nothing module-specific — visible to
	// every authenticated caller, internal or external. The Risk Procedure
	// describes the Risk Hub process, so like every Risk Hub route it is
	// internal-only.
	"GET /api/v1/meta/user-guide-url":     true,
	"GET /api/v1/meta/risk-procedure-url": false,
	// Like the Compliance Calendar: for every employee, so the handler applies no
	// privilege check, but internal-only here (this guard keeps externals out).
	"GET /api/v1/meta/compliance-url": false,
	// The Compliance Calendar is for every employee, so the handler applies no
	// privilege check — but it is not for external parties, so it is
	// internal-only here. This guard is what keeps externals out.
	"GET /api/v1/meta/compliance-calendar-url": false,

	// ── Audit Hub: landing pages ─────────────────────────────────────────────
	// Internal-only: the dashboard page is hidden from external auditors.
	"GET /api/v1/audits/dashboard":  false,
	"GET /api/v1/audits/work-queue": false,

	// ── Audit Hub: lookups ───────────────────────────────────────────────────
	// Gated on AUDIT_VIEW_AUDITS, which the auditor holds — not admin-only.
	// Frameworks are the exception: internal-only (AUDIT_VIEW_INTERNAL_COMMENTS),
	// the Frameworks page is hidden from external auditors.
	"GET /api/v1/audits/frameworks":           false,
	"GET /api/v1/audits/frameworks/controls":  false,
	"GET /api/v1/audits/products":             true,
	"GET /api/v1/audits/teams":                true,
	"POST /api/v1/audits/frameworks":          false,
	"PUT /api/v1/audits/frameworks/{id}":      false,
	"DELETE /api/v1/audits/frameworks/{id}":   false,
	"POST /api/v1/audits/frameworks/controls": false,
	"POST /api/v1/audits/products":            false,
	"POST /api/v1/audits/teams":               false,
	"PUT /api/v1/audits/teams/{id}":           false,
	"GET /api/v1/audits/users":                false,
	"GET /api/v1/audits/auditor-candidates":   false,

	// Framework bulk add: admin-only, kept in its own block so gofmt does not
	// realign the lookup entries above (they change in other PRs).
	"POST /api/v1/audits/frameworks/controls/bulk": false,

	// ── Audit Hub: ops trigger ───────────────────────────────────────────────
	"POST /api/v1/audits/reminders/run": false,

	// ── Audit Hub: audits ────────────────────────────────────────────────────
	"GET /api/v1/audits":         true,
	"GET /api/v1/audits/{id}":    true,
	"POST /api/v1/audits":        false,
	"PUT /api/v1/audits/{id}":    false,
	"DELETE /api/v1/audits/{id}": false,
	// The audit-wide Activity Log. Status transitions, rejections and
	// overrides are internal deliberation — gated on
	// AUDIT_VIEW_INTERNAL_COMMENTS in the handler, which the auditor lacks.
	"GET /api/v1/audits/{id}/trail": false,

	// Allowed days per group are internal settings. An external auditor still
	// sees their own current deadline on the control itself (a field of
	// GET /audits/{id}/controls above), just not how every group is configured.
	"GET /api/v1/audits/{id}/settings/deadline-days": false,
	"PUT /api/v1/audits/{id}/settings/deadline-days": false,

	// ── Audit Hub: controls ──────────────────────────────────────────────────
	"GET /api/v1/audits/{id}/controls": true,
	// Compliance Admin / Compliance Team only (AUDIT_REVIEW_EVIDENCE); an
	// external auditor is refused, so it is not external-visible.
	"GET /api/v1/audits/{id}/controls/export":      false,
	"GET /api/v1/audits/{id}/controls/{controlId}": true,
	// The control History tab — same internal-only history as the audit-wide
	// Activity Log above.
	"GET /api/v1/audits/{id}/controls/{controlId}/trail":            false,
	"POST /api/v1/audits/{id}/controls":                             false,
	"POST /api/v1/audits/{id}/controls/bulk":                        false,
	"PUT /api/v1/audits/{id}/controls/{controlId}":                  false,
	"DELETE /api/v1/audits/{id}/controls/{controlId}":               false,
	"PATCH /api/v1/audits/{id}/controls/{controlId}/status":         false,
	"POST /api/v1/audits/{id}/controls/{controlId}/status/override": false,

	// ── Audit Hub: evidence ──────────────────────────────────────────────────
	// Auditor reads and validates; submitting and review belong to the team.
	"GET /api/v1/audits/{id}/controls/{controlId}/evidence":                         true,
	"GET /api/v1/audits/{id}/controls/{controlId}/evidence/files/{fileId}/download": true,
	"POST /api/v1/audits/{id}/controls/{controlId}/evidence/validate":               true,
	"GET /api/v1/audits/{id}/controls/{controlId}/evidence/upload-link":             false,
	"POST /api/v1/audits/{id}/controls/{controlId}/evidence/upload":                 false,
	"POST /api/v1/audits/{id}/controls/{controlId}/evidence/submit":                 false,
	"POST /api/v1/audits/{id}/controls/{controlId}/evidence/files":                  false,
	"POST /api/v1/audits/{id}/controls/{controlId}/evidence/withdraw":               false,
	"POST /api/v1/audits/{id}/controls/{controlId}/evidence/review":                 false,
	"DELETE /api/v1/audits/{id}/controls/{controlId}/evidence/files/{fileId}":       false,
	"DELETE /api/v1/audits/{id}/controls/{controlId}/evidence/{evidenceId}":         false,
	// AI validation results are internal-only — an external auditor gets no
	// AI validation data at all, for any evidence or population, in any state.
	"GET /api/v1/audits/{id}/controls/{controlId}/evidence/{evidenceId}/ai-validations":     false,
	"GET /api/v1/audits/{id}/controls/{controlId}/population/{populationId}/ai-validations": false,

	// ── Audit Hub: population ────────────────────────────────────────────────
	"GET /api/v1/audits/{id}/controls/{controlId}/population":                   true,
	"POST /api/v1/audits/{id}/controls/{controlId}/population/validate":         true,
	"DELETE /api/v1/audits/{id}/controls/{controlId}/population/files/{fileId}": true,
	"GET /api/v1/audits/{id}/controls/{controlId}/population/upload-link":       false,
	"POST /api/v1/audits/{id}/controls/{controlId}/population/upload":           false,
	"POST /api/v1/audits/{id}/controls/{controlId}/population/submit":           false,
	"POST /api/v1/audits/{id}/controls/{controlId}/population/review":           false,
	"DELETE /api/v1/audits/{id}/controls/{controlId}/population/attestation":    false,
	// The auditor downloads the population file to draw the sample from it.
	// downloadPopulationFile falls back to the id-matched auditor of the
	// owning control, exactly as its evidence sibling does.
	"GET /api/v1/audits/{id}/controls/{controlId}/population/files/{fileId}/download": true,

	// ── Audit Hub: sampling ──────────────────────────────────────────────────
	"GET /api/v1/audits/{id}/controls/{controlId}/sample/upload-link":   true,
	"POST /api/v1/audits/{id}/controls/{controlId}/sample/upload":       true,
	"POST /api/v1/audits/{id}/controls/{controlId}/sample/submit":       true,
	"POST /api/v1/audits/{id}/controls/{controlId}/sample/request-time": true,

	// ── Audit Hub: comments ──────────────────────────────────────────────────
	// Internal threads and others' comments are filtered inside the handler.
	"GET /api/v1/audits/{id}/controls/{controlId}/comments":                true,
	"POST /api/v1/audits/{id}/controls/{controlId}/comments":               true,
	"DELETE /api/v1/audits/{id}/controls/{controlId}/comments/{commentId}": true,

	// ── Risk Hub ─────────────────────────────────────────────────────────────
	"GET /api/v1/risks/teams":                         false,
	"POST /api/v1/risks/teams":                        false,
	"PUT /api/v1/risks/teams/{id}":                    false,
	"GET /api/v1/risks/scores":                        false,
	"GET /api/v1/risks/compliance-references":         false,
	"POST /api/v1/risks/compliance-references":        false,
	"PUT /api/v1/risks/compliance-references/{id}":    false,
	"DELETE /api/v1/risks/compliance-references/{id}": false,
	"GET /api/v1/risks/categories":                    false,
	"POST /api/v1/risks/categories":                   false,
	"PUT /api/v1/risks/categories/{id}":               false,
	"DELETE /api/v1/risks/categories/{id}":            false,
	// Register-template lookups — internal Risk Hub only, like categories.
	"GET /api/v1/risks/platforms":                                   false,
	"POST /api/v1/risks/platforms":                                  false,
	"PUT /api/v1/risks/platforms/{id}":                              false,
	"DELETE /api/v1/risks/platforms/{id}":                           false,
	"GET /api/v1/risks/customers":                                   false,
	"POST /api/v1/risks/customers":                                  false,
	"PUT /api/v1/risks/customers/{id}":                              false,
	"DELETE /api/v1/risks/customers/{id}":                           false,
	"GET /api/v1/risks/products":                                    false,
	"POST /api/v1/risks/products":                                   false,
	"PUT /api/v1/risks/products/{id}":                               false,
	"DELETE /api/v1/risks/products/{id}":                            false,
	"GET /api/v1/risks/deployment-types":                            false,
	"POST /api/v1/risks/deployment-types":                           false,
	"PUT /api/v1/risks/deployment-types/{id}":                       false,
	"DELETE /api/v1/risks/deployment-types/{id}":                    false,
	"POST /api/v1/risks/categories/suggest":                         false,
	"POST /api/v1/risks/likelihood/suggest":                         false,
	"POST /api/v1/risks/action-plans/suggest":                       false,
	"GET /api/v1/risks/users":                                       false,
	"POST /api/v1/risks/users/resolve":                              false,
	"GET /api/v1/risks/me/involvement":                              false,
	"GET /api/v1/risks/management-approvers":                        false,
	"GET /api/v1/risks/owner-candidates":                            false,
	"GET /api/v1/risks/assigner-candidates":                         false,
	"GET /api/v1/risks/employees/search":                            false,
	"GET /api/v1/risks/next-sequence-id":                            false,
	"GET /api/v1/risks":                                             false,
	"GET /api/v1/risks/export":                                      false,
	"POST /api/v1/risks":                                            false,
	"GET /api/v1/risks/{id}":                                        false,
	"PUT /api/v1/risks/{id}":                                        false,
	"PATCH /api/v1/risks/{id}/assignees":                            false,
	"POST /api/v1/risks/{id}/owner-approve":                         false,
	"POST /api/v1/risks/{id}/management-approve":                    false,
	"POST /api/v1/risks/{id}/approve":                               false,
	"POST /api/v1/risks/{id}/reject":                                false,
	"POST /api/v1/risks/{id}/complete":                              false,
	"POST /api/v1/risks/{id}/resubmit":                              false,
	"POST /api/v1/risks/{id}/close":                                 false,
	"POST /api/v1/risks/{id}/cancel":                                false,
	"POST /api/v1/risks/{id}/assess":                                false,
	"GET /api/v1/risks/dashboard":                                   false,
	"GET /api/v1/risks/analytics/summary":                           false,
	"GET /api/v1/risks/audit-trail":                                 false,
	"POST /api/v1/risks/{id}/action-plans":                          false,
	"GET /api/v1/risks/{id}/action-plans":                           false,
	"GET /api/v1/risks/{id}/action-plans/{planId}/steps":            false,
	"PATCH /api/v1/risks/{id}/action-plans/{planId}/steps/{stepId}": false,
	"POST /api/v1/risks/{id}/action-plans/{planId}/complete":        false,
	"POST /api/v1/risks/{id}/escalate":                              false,
	"GET /api/v1/risks/{id}/escalations":                            false,
	"POST /api/v1/risks/escalations/run":                            false,
	// Quarterly risk review: Risk Assigner of that register only.
	"GET /api/v1/risks/quarterly-reviews":                                         false,
	"GET /api/v1/risks/quarterly-reviews/{registerId}/{year}/{quarter}/preview":   false,
	"POST /api/v1/risks/quarterly-reviews/{registerId}/{year}/{quarter}/complete": false,
	// Bulk risk import: Compliance Admin only (RISK_BULK_UPLOAD, GLOBAL).
	"GET /api/v1/risks/bulk-import/template":                     false,
	"POST /api/v1/risks/bulk-import":                             false,
	"POST /api/v1/risks/reminders/run":                           false,
	"POST /api/v1/risks/likelihood/recheck/run":                  false,
	"GET /api/v1/risks/{id}/history":                             false,
	"POST /api/v1/risks/{id}/escalations/{escalationId}/comment": false,
	"POST /api/v1/risks/{id}/evidence":                           false,
	"GET /api/v1/risks/{id}/evidence":                            false,
	"DELETE /api/v1/risks/{id}/evidence/{fileId}":                false,
	"GET /api/v1/risks/{id}/evidence/{fileId}/download":          false,

	// ── Admin Console ────────────────────────────────────────────────────────
	"GET /api/v1/admin/directory/search":               false,
	"GET /api/v1/admin/directory/search-external":      false,
	"POST /api/v1/admin/users":                         false,
	"GET /api/v1/admin/users":                          false,
	"PATCH /api/v1/admin/users/{id}/status":            false,
	"POST /api/v1/admin/users/{id}/grants":             false,
	"DELETE /api/v1/admin/users/{id}/grants/{grantId}": false,
	"GET /api/v1/admin/users/{id}/managed-auditors":    false,
	"PUT /api/v1/admin/users/{id}/managed-auditors":    false,
	"GET /api/v1/admin/roles":                          false,
	"GET /api/v1/admin/activity-log":                   false,
	"POST /api/v1/admin/directory-sync/run":            false,
}

// ExternalVisible reports whether an external caller may reach pattern. An
// unknown pattern — including the "" the mux returns for an unmatched path or
// method mismatch — is not visible.
func ExternalVisible(pattern string) bool {
	return externalVisible[pattern]
}

// Patterns returns a copy of the map, for the drift test.
func Patterns() map[string]bool {
	out := make(map[string]bool, len(externalVisible))
	for k, v := range externalVisible {
		out[k] = v
	}
	return out
}
