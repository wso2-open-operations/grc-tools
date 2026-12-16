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


// A rejection's reason is stored twice on purpose: on the trail's REJECTED
// entry (the History tab's "Rejected" row) and as a comment in the control's
// thread (the Comments section). The History tab merges both sources, so
// without this the same reason would appear twice back to back.
//
// A comment is the copy of a rejection when a rejected event carries the same
// text within a few seconds — the backend writes both in the same request.
// Anything else (a later reply that happens to repeat the words) is kept.

const WINDOW_MS = 60_000;

interface DedupableEvent {
  tone: string;
  at: string;
  body?: string;
}

export function dropRejectionCommentCopies<T extends DedupableEvent>(events: T[]): T[] {
  const rejected = events.filter((e) => e.tone === "rejected" && e.body);
  if (rejected.length === 0) return events;
  return events.filter((e) => {
    if (e.tone !== "comment" || !e.body) return true;
    const text = e.body.trim();
    const at = new Date(e.at).getTime();
    return !rejected.some(
      (r) => r.body!.trim() === text && Math.abs(new Date(r.at).getTime() - at) <= WINDOW_MS,
    );
  });
}
