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

import { useQuery } from "@tanstack/react-query";
import { useAuthApiClient } from "@hooks/useAuthApiClient";
import { BACKEND_BASE_URL } from "@config/apiConfig";

const EMPTY: readonly string[] = [];

/**
 * Uuids of the auditors the signed-in user manages as an External Auditor
 * Admin, from `managed_auditor_uuids` on GET /api/v1/me/profile (always an
 * array; empty for everyone else). UI gating only — the backend re-derives the
 * managed set on every request. Returns an empty list while loading or on error.
 */
export function useManagedAuditorUuids(): readonly string[] {
  const authFetch = useAuthApiClient();
  const { data } = useQuery({
    queryKey: ["me", "profile", "managed-auditor-uuids"],
    staleTime: 5 * 60 * 1000,
    queryFn: async (): Promise<string[]> => {
      const res = await authFetch(`${BACKEND_BASE_URL}/api/v1/me/profile`);
      if (!res.ok) {
        // Throw rather than return []: a failed request must not be cached as
        // "manages nobody" for staleTime, and the app's retry policy keys off status.
        throw Object.assign(new Error(`Failed to load profile: ${res.status}`), { status: res.status });
      }
      const body = (await res.json()) as { managed_auditor_uuids?: string[] | null };
      return body.managed_auditor_uuids ?? [];
    },
  });
  return data ?? EMPTY;
}
