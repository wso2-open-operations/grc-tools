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


import { describe, expect, it } from "vitest";
import { dropRejectionCommentCopies } from "./timelineDedupe";

const ev = (tone: string, at: string, body?: string) => ({ tone, at, body });

describe("dropRejectionCommentCopies", () => {
  it("drops the comment copy of a rejection reason", () => {
    const events = [
      ev("rejected", "2026-12-16T10:00:00Z", "Missing Q3 logs"),
      ev("comment", "2026-12-16T10:00:01Z", "Missing Q3 logs"),
    ];
    expect(dropRejectionCommentCopies(events)).toEqual([events[0]]);
  });

  it("ignores surrounding whitespace when matching", () => {
    const events = [
      ev("rejected", "2026-12-16T10:00:00Z", "Missing Q3 logs"),
      ev("comment", "2026-12-16T10:00:01Z", "  Missing Q3 logs "),
    ];
    expect(dropRejectionCommentCopies(events)).toHaveLength(1);
  });

  it("keeps a later comment that repeats the words", () => {
    const events = [
      ev("rejected", "2026-12-16T10:00:00Z", "Missing Q3 logs"),
      ev("comment", "2026-12-16T11:00:00Z", "Missing Q3 logs"),
    ];
    expect(dropRejectionCommentCopies(events)).toEqual(events);
  });

  it("keeps comments with different text", () => {
    const events = [
      ev("rejected", "2026-12-16T10:00:00Z", "Missing Q3 logs"),
      ev("comment", "2026-12-16T10:00:01Z", "Uploaded now"),
    ];
    expect(dropRejectionCommentCopies(events)).toEqual(events);
  });

  it("keeps a comment when there is no rejection at all", () => {
    const events = [ev("comment", "2026-12-16T10:00:01Z", "hello"), ev("approved", "2026-12-16T10:00:02Z")];
    expect(dropRejectionCommentCopies(events)).toEqual(events);
  });

  it("drops only the matching rejection's copy among several rejections", () => {
    const events = [
      ev("rejected", "2026-12-16T09:00:00Z", "First reason"),
      ev("comment", "2026-12-16T09:00:01Z", "First reason"),
      ev("rejected", "2026-12-16T10:00:00Z", "Second reason"),
      ev("comment", "2026-12-16T10:00:01Z", "Second reason"),
    ];
    expect(dropRejectionCommentCopies(events).map((e) => e.body)).toEqual(["First reason", "Second reason"]);
    expect(dropRejectionCommentCopies(events).every((e) => e.tone === "rejected")).toBe(true);
  });
});
