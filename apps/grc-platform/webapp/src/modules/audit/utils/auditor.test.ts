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
import { beforeAll, describe, expect, it, vi } from "vitest";

// auditor.ts reads window.config at module load; the test env is node, so
// stub it (real-auth mode) and import afterwards.
let isActingOnBehalf: typeof import("./auditor").isActingOnBehalf;
let isAssignedAuditor: typeof import("./auditor").isAssignedAuditor;
let trailActor: typeof import("./auditor").trailActor;

beforeAll(async () => {
  vi.stubGlobal("window", { config: {} });
  ({ isActingOnBehalf, isAssignedAuditor, trailActor } = await import("./auditor"));
});

const control = { auditorUuid: "aud-1" };

describe("isAssignedAuditor", () => {
  it("matches the control's own auditor", () => {
    expect(isAssignedAuditor(control, "aud-1")).toBe(true);
    expect(isAssignedAuditor(control, "other")).toBe(false);
    expect(isAssignedAuditor(control, null)).toBe(false);
  });

  it("passes for an admin managing the control's auditor", () => {
    expect(isAssignedAuditor(control, "admin", ["aud-1", "aud-2"])).toBe(true);
    expect(isAssignedAuditor(control, "admin", ["aud-2"])).toBe(false);
    expect(isAssignedAuditor(control, null, ["aud-1"])).toBe(true);
  });

  it("is false for an unassigned control", () => {
    expect(isAssignedAuditor({ auditorUuid: null }, "admin", ["aud-1"])).toBe(false);
  });
});

describe("isActingOnBehalf", () => {
  it("is true only for a managed auditor's control that is not mine", () => {
    expect(isActingOnBehalf(control, "admin", ["aud-1"])).toBe(true);
    expect(isActingOnBehalf(control, "aud-1", ["aud-1"])).toBe(false);
    expect(isActingOnBehalf(control, "admin", [])).toBe(false);
  });
});

describe("trailActor", () => {
  it("renders on-behalf-of", () => {
    expect(trailActor({ createdByName: "Asela", createdBy: "u1", onBehalfOf: { userId: 3, name: "Nevi" } })).toBe(
      "Asela, on behalf of Nevi",
    );
  });
  it("falls back to the plain actor", () => {
    expect(trailActor({ createdByName: "", createdBy: "u1" })).toBe("u1");
  });
});
