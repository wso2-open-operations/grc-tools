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

import type { TrailEntry } from "@modules/audit/api/useGetTrail";
import type { AuditControl } from "@modules/audit/types/audit";

const isMockAuth = window.config?.GRC_PLATFORM_MOCK_AUTH === true;

/**
 * True when the signed-in user is this control's assigned auditor POC — mirrors
 * the backend check (matching control.AuditorID against the caller's resolved
 * user id; see requireAssignedAuditor), but compares uuids since that's what's
 * on the token here. An External Auditor Admin also passes for controls whose
 * auditor is one of their managed auditors (managedAuditorUuids, from
 * /me/profile). This is UI gating only: a mismatch here just hides a
 * card/button, it never grants access, since the backend re-derives and
 * enforces the check independently.
 *
 * In mock-auth mode (no real IdP) every auditor-only surface is shown, mirroring
 * how useAuditPrivileges.can() allows everything in that mode.
 */
export function isAssignedAuditor(
  control: Pick<AuditControl, "auditorUuid">,
  currentUserId: string | null,
  managedAuditorUuids: readonly string[] = [],
): boolean {
  if (isMockAuth) return true;
  if (!control.auditorUuid) return false;
  if (currentUserId && control.auditorUuid === currentUserId) return true;
  return managedAuditorUuids.includes(control.auditorUuid);
}

/**
 * True when the signed-in user may act on this control only because they are
 * an External Auditor Admin managing its auditor — i.e. they are not the
 * assigned auditor themselves. Drives the "Acting on behalf of" banner.
 */
export function isActingOnBehalf(
  control: Pick<AuditControl, "auditorUuid">,
  currentUserId: string | null,
  managedAuditorUuids: readonly string[] = [],
): boolean {
  if (!control.auditorUuid || control.auditorUuid === currentUserId) return false;
  return managedAuditorUuids.includes(control.auditorUuid);
}

/** History actor label: "<actor>, on behalf of <name>" when an auditor admin acted for a managed auditor. */
export function trailActor(e: Pick<TrailEntry, "createdByName" | "createdBy" | "onBehalfOf">): string {
  const actor = e.createdByName || e.createdBy;
  return e.onBehalfOf?.name ? `${actor}, on behalf of ${e.onBehalfOf.name}` : actor;
}
