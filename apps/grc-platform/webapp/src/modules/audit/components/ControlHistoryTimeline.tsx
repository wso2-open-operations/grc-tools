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

import { Alert, Box, Chip, Skeleton, Typography } from "@wso2/oxygen-ui";
import {
  ArrowRight,
  Bot,
  CheckCircle2,
  FilePlus2,
  History,
  MessageSquare,
  RotateCcw,
  Upload,
  XCircle,
} from "@wso2/oxygen-ui-icons-react";
import { useMemo, type JSX } from "react";
import { useQueries } from "@tanstack/react-query";
import { useAuthApiClient } from "@hooks/useAuthApiClient";
import { BACKEND_BASE_URL } from "@config/apiConfig";
import { trailActor } from "@modules/audit/utils/auditor";
import { useGetTrail, type TrailEntry, type TrailDetails } from "@modules/audit/api/useGetTrail";
import { useGetEvidence } from "@modules/audit/api/useGetEvidence";
import { useGetPopulation } from "@modules/audit/api/useGetPopulation";
import { useGetComments, type AuditComment } from "@modules/audit/api/useComments";
import { dropRejectionCommentCopies } from "@modules/audit/utils/timelineDedupe";
import {
  aiValidationQueryKey,
  populationAIValidationQueryKey,
  populationAIValidationRefetchInterval,
  type AIValidationLog,
} from "@modules/audit/api/useGetAIValidation";
import ControlStatusChip from "@modules/audit/components/ControlStatusChip";
import { CONTROL_STATUS_LABELS } from "@modules/audit/utils/controlStatus";
import { formatTimestamp } from "@modules/audit/utils/format";
import type { ControlStatus, RequirementType } from "@modules/audit/types/audit";

// ─── Event model ──────────────────────────────────────────────────────────────

type EventTone = "created" | "uploaded" | "resubmitted" | "approved" | "rejected" | "overridden" | "comment" | "ai";

interface TimelineEvent {
  id: string;
  tone: EventTone;
  at: string; // ISO
  actor: string;
  title: string;
  from?: ControlStatus;
  to?: ControlStatus;
  body?: string;
  badge?: { label: string; color: string };
}

// Tone → icon + colour. Colours mirror the status palette in controlStatus.ts so
// the timeline reads as one system with the status chips.
const TONE: Record<EventTone, { color: string; icon: JSX.Element }> = {
  created:     { color: "#94A3B8", icon: <FilePlus2 size={15} /> },
  uploaded:    { color: "#6366F1", icon: <Upload size={15} /> },
  resubmitted: { color: "#F59E0B", icon: <RotateCcw size={15} /> },
  approved:    { color: "#10B981", icon: <CheckCircle2 size={15} /> },
  rejected:    { color: "#EF4444", icon: <XCircle size={15} /> },
  overridden:  { color: "#F97316", icon: <RotateCcw size={15} /> },
  comment:     { color: "#0EA5E9", icon: <MessageSquare size={15} /> },
  ai:          { color: "#8B5CF6", icon: <Bot size={15} /> },
};

// ─── Detail helpers ───────────────────────────────────────────────────────────

/** Normalizes the trail `details` field, which may arrive as an object or a
 *  JSON string depending on how the store round-trips the JSON column. */
function readDetails(d: TrailDetails | null | undefined): TrailDetails {
  if (!d) return {};
  if (typeof d === "string") {
    try {
      const parsed = JSON.parse(d) as unknown;
      return typeof parsed === "object" && parsed !== null ? (parsed as TrailDetails) : {};
    } catch {
      return {};
    }
  }
  return d;
}

/** Returns the status only when it's a known control status (else undefined), so
 *  we never hand ControlStatusChip an unmapped key. */
function asStatus(v: unknown): ControlStatus | undefined {
  return typeof v === "string" && v in CONTROL_STATUS_LABELS ? (v as ControlStatus) : undefined;
}

const VIA_LABELS: Record<string, string> = {
  "web-app": "Web App",
  "evidence-app": "Evidence Portal",
};

// ─── Trail → event mapping ────────────────────────────────────────────────────

function trailToEvent(e: TrailEntry, fileNamesByEvidenceId: Map<number, string[]>): TimelineEvent | null {
  const d = readDetails(e.details);
  const from = asStatus(d.from);
  const to = asStatus(d.to);
  const viaNote = typeof d.via === "string" && VIA_LABELS[d.via] ? `via ${VIA_LABELS[d.via]}` : undefined;
  const base = { id: `t-${e.id}`, at: e.createdAt, actor: trailActor(e) };

  // New UPLOADED/RESUBMITTED entries carry file names directly (d.files);
  // older ones predate that and only have {via, issuer}, so fall back to
  // looking the round's files up from the evidence fetched alongside the
  // trail (see fileNamesByEvidenceId below).
  function withFiles(note: string | undefined): string | undefined {
    const names = d.files && d.files.length > 0
      ? d.files
      : e.evidenceId !== null ? fileNamesByEvidenceId.get(e.evidenceId) : undefined;
    if (!names || names.length === 0) return note;
    const fileList = names.join(", ");
    return note ? `${note} · ${fileList}` : fileList;
  }

  switch (e.action) {
    case "CREATED":
      return { ...base, tone: "created", title: "Control created" };
    case "UPLOADED":
      return { ...base, tone: "uploaded", title: "Evidence submitted for internal review", body: withFiles(viaNote) };
    case "RESUBMITTED":
      return { ...base, tone: "resubmitted", title: "Evidence resubmitted", body: withFiles(viaNote) };
    case "APPROVED": {
      const title =
        to === "COMPLETE"
          ? "Approved by auditor"
          : to?.endsWith("UNDER_VALIDATION")
            ? "Passed internal review"
            : to?.endsWith("SAMPLE") || to === "SUBMITTED_SAMPLE"
              ? "Sample selected"
              : "Advanced";
      return { ...base, tone: "approved", title, from, to, body: readComment(d) };
    }
    case "REJECTED": {
      const title = to?.endsWith("NEED_CLARIFICATION")
        ? "Auditor requested clarification"
        : "Sent back for changes";
      return { ...base, tone: "rejected", title, from, to, body: readComment(d) };
    }
    case "COMMENTED":
      // Every comment is also fetched directly (see commentToEvent below),
      // which has the richer view (author, internal-only badge). The trail
      // entry exists only for the audit-wide Activity Log page — folding it
      // in here too would show the same comment twice.
      return null;
    case "AI_VALIDATED":
      return { ...base, tone: "ai", title: "AI validation completed", body: readComment(d) };
    case "OVERRIDDEN":
      return { ...base, tone: "overridden", title: "Status manually overridden", from, to };
    case "UPDATED":
      if (d.field === "requirementType") {
        const label = (v: unknown) => (v === "OE" ? "OE" : "Design");
        return {
          ...base,
          tone: "overridden",
          title: `Requirement Type changed: ${label(d.from)} → ${label(d.to)}`,
          from: asStatus(d.statusFrom),
          to: asStatus(d.statusTo),
        };
      }
      return { ...base, tone: "created", title: "updated" };
    default:
      // ESCALATED / EXPORTED etc. — show generically rather than dropping.
      return { ...base, tone: "created", title: e.action.toLowerCase().replace(/_/g, " ") };
  }
}

function readComment(d: TrailDetails): string | undefined {
  return typeof d.comment === "string" && d.comment.trim() !== "" ? d.comment : undefined;
}

// ─── Comment / AI → event mapping ─────────────────────────────────────────────

function commentToEvent(c: AuditComment): TimelineEvent {
  return {
    id: `c-${c.id}`,
    tone: "comment",
    at: c.createdAt,
    actor: c.createdByName || c.createdBy,
    title: c.isInternal ? "Internal note" : "Comment",
    body: c.content,
    badge: c.isInternal ? { label: "Internal", color: "#b45309" } : undefined,
  };
}

const AI_TITLE: Record<AIValidationLog["result"], string | null> = {
  PASS: "AI validation passed",
  FAIL: "AI validation flagged gaps",
  UNCERTAIN: "AI validation inconclusive",
  ERROR: "AI validation could not complete",
  SKIPPED: "AI validation skipped by submitter",
  PENDING: null, // in-progress, not a historical event
};

const AI_BADGE: Partial<Record<AIValidationLog["result"], { label: string; color: string }>> = {
  PASS: { label: "Pass", color: "#10B981" },
  FAIL: { label: "Gaps", color: "#EF4444" },
  UNCERTAIN: { label: "Uncertain", color: "#F59E0B" },
  SKIPPED: { label: "Skipped", color: "#6B7280" },
};

function aiToEvent(a: AIValidationLog): TimelineEvent | null {
  const title = AI_TITLE[a.result];
  if (!title) return null;
  return {
    id: `a-${a.id}`,
    tone: "ai",
    at: a.createdOn,
    // SKIPPED is the submitter's opt-out; createdBy is the system sentinel, not them.
    actor: a.result === "SKIPPED" ? "Submitter" : "AI reviewer",
    // Evidence and population runs share this timeline; name the population ones.
    title: a.populationId != null ? `Population ${title}` : title,
    body: a.summary ?? undefined,
    badge: AI_BADGE[a.result],
  };
}

// ─── Component ────────────────────────────────────────────────────────────────

export default function ControlHistoryTimeline({
  auditId,
  controlId,
  currentStatus,
  requirementType,
}: {
  auditId: number;
  controlId: number;
  currentStatus: ControlStatus;
  requirementType: RequirementType;
}): JSX.Element {
  const authFetch = useAuthApiClient();
  const trail = useGetTrail(auditId, controlId, true);
  // Evidence rounds give us the evidence ids to pull per-round AI runs, which
  // are woven into the same timeline as the lifecycle events (comments are
  // control-scoped now, so they're fetched once below, not per round).
  const evidence = useGetEvidence(auditId, controlId, true);
  const evidenceIds = useMemo(() => (evidence.data ?? []).map((e) => e.id), [evidence.data]);
  // Maps each evidence round to the names of the files submitted in it, so an
  // UPLOADED/RESUBMITTED trail entry (which itself carries no file names) can
  // show what was actually submitted.
  const fileNamesByEvidenceId = useMemo(
    () => new Map((evidence.data ?? []).map((sub) => [sub.id, (sub.files ?? []).map((f) => f.fileName)])),
    [evidence.data],
  );

  // Only OE controls have a population phase. Every round — the current one
  // and the earlier (rejected) ones — carries its own AI runs.
  const population = useGetPopulation(auditId, controlId, requirementType === "OE");
  const populationIds = useMemo(() => {
    const view = population.data;
    if (!view) return [];
    const ids = (view.earlierRounds ?? []).map((e) => e.round.id);
    if (view.round) ids.push(view.round.id);
    return ids;
  }, [population.data]);

  // Comments are control-scoped (one thread spanning population + evidence
  // phases), so a single fetch covers the whole timeline — unlike AI
  // validations below, which are still per evidence / population round.
  const comments = useGetComments(auditId, controlId);

  const aiResults = useQueries({
    queries: evidenceIds.map((id) => ({
      queryKey: aiValidationQueryKey(id),
      queryFn: async (): Promise<AIValidationLog[]> => {
        const res = await authFetch(
          `${BACKEND_BASE_URL}/api/v1/audits/${auditId}/controls/${controlId}/evidence/${id}/ai-validations`,
        );
        if (!res.ok) throw new Error(String(res.status));
        return ((await res.json()) as { validations?: AIValidationLog[] }).validations ?? [];
      },
    })),
  });

  // Only the current round can still have a run in progress, so only it
  // polls (same bounded rule as the AI card); earlier rounds are settled.
  const currentRound = population.data?.round ?? null;
  const populationAiResults = useQueries({
    queries: populationIds.map((id) => ({
      queryKey: populationAIValidationQueryKey(id),
      refetchInterval: (query: { state: { data: AIValidationLog[] | undefined } }) =>
        id === currentRound?.id
          ? populationAIValidationRefetchInterval(query.state.data, currentRound.updatedAt)
          : false,
      queryFn: async (): Promise<AIValidationLog[]> => {
        const res = await authFetch(
          `${BACKEND_BASE_URL}/api/v1/audits/${auditId}/controls/${controlId}/population/${id}/ai-validations`,
        );
        if (!res.ok) throw new Error(String(res.status));
        return ((await res.json()) as { validations?: AIValidationLog[] }).validations ?? [];
      },
    })),
  });

  const events = useMemo<TimelineEvent[]>(() => {
    const out: TimelineEvent[] = [];
    for (const e of trail.data ?? []) {
      const ev = trailToEvent(e, fileNamesByEvidenceId);
      if (ev) out.push(ev);
    }
    for (const c of comments.data ?? []) out.push(commentToEvent(c));
    for (const r of [...aiResults, ...populationAiResults]) {
      for (const a of r.data ?? []) {
        const ev = aiToEvent(a);
        if (ev) out.push(ev);
      }
    }
    // Oldest first: the tab reads as the control's journey from creation onward.
    return dropRejectionCommentCopies(out).sort((a, b) => new Date(a.at).getTime() - new Date(b.at).getTime());
  }, [trail.data, comments.data, aiResults, populationAiResults, fileNamesByEvidenceId]);

  if (trail.isLoading) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
        {[0, 1, 2].map((i) => (
          <Box key={i} sx={{ display: "flex", gap: 1.5 }}>
            <Skeleton variant="circular" width={30} height={30} />
            <Skeleton variant="rounded" height={48} sx={{ flex: 1 }} />
          </Box>
        ))}
      </Box>
    );
  }

  if (trail.isError) {
    return <Alert severity="error" sx={{ fontSize: "0.8rem" }}>Couldn’t load this control’s history.</Alert>;
  }

  // The population rounds, or a round's AI runs, failed to load: whatever did
  // load is still shown, but say the timeline may be missing entries.
  const populationAiIncomplete =
    (population.isError && !population.data) || populationAiResults.some((r) => r.isError);
  const partialWarning = populationAiIncomplete ? (
    <Alert severity="warning" sx={{ fontSize: "0.8rem" }}>
      Couldn’t load the population AI validation results, so this history may be incomplete.
    </Alert>
  ) : null;

  if (events.length === 0) {
    return (
      <>
      {partialWarning}
      <Box sx={{ py: 6, display: "flex", flexDirection: "column", alignItems: "center", textAlign: "center", gap: 1.25 }}>
        <Box sx={{ width: 52, height: 52, borderRadius: "50%", bgcolor: "action.hover", display: "flex", alignItems: "center", justifyContent: "center", color: "text.secondary" }}>
          <History size={24} />
        </Box>
        <Typography variant="subtitle2" fontWeight={700}>No history yet</Typography>
        <Typography variant="body2" color="text.secondary" sx={{ maxWidth: 320, lineHeight: 1.6 }}>
          Events appear here as the control moves through submission, internal review, and auditor validation.
        </Typography>
      </Box>
      </>
    );
  }

  const firstAt = events[0].at;

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      {partialWarning}
      {/* Journey summary */}
      <Box
        sx={{
          p: 2,
          borderRadius: 2,
          border: "1px solid",
          borderColor: "divider",
          bgcolor: "action.hover",
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          flexWrap: "wrap",
          gap: 1.5,
        }}
      >
        <Box>
          <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 600, display: "block" }}>
            {events.length} event{events.length === 1 ? "" : "s"} · started {formatTimestamp(firstAt)}
          </Typography>
          <Typography variant="body2" sx={{ mt: 0.25 }}>Current status</Typography>
        </Box>
        <ControlStatusChip status={currentStatus} size="medium" />
      </Box>

      {/* Timeline */}
      <Box sx={{ pl: 0.5 }}>
        <Box sx={{ display: "flex", flexDirection: "column" }}>
          {events.map((ev, i) => (
            <TimelineRow key={ev.id} event={ev} isLast={i === events.length - 1} />
          ))}
        </Box>
      </Box>
    </Box>
  );
}

// ─── Row ──────────────────────────────────────────────────────────────────────

// The connecting rail is drawn per-row (icon, then a line filling the rest of
// the row's height) instead of one continuous line behind every node — that
// way it only ever runs through the gap between icons, never through the
// icon itself, regardless of how tall each row's content is.
function TimelineRow({ event, isLast }: { event: TimelineEvent; isLast: boolean }): JSX.Element {
  const tone = TONE[event.tone];
  return (
    <Box sx={{ display: "flex", gap: 1.75 }}>
      <Box sx={{ display: "flex", flexDirection: "column", alignItems: "center", flexShrink: 0 }}>
        {/* node — no fill, border matches the icon's own color */}
        <Box
          sx={{
            width: 30,
            height: 30,
            borderRadius: "50%",
            flexShrink: 0,
            border: "1px solid",
            borderColor: "text.secondary",
            color: "text.secondary",
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
          }}
        >
          {tone.icon}
        </Box>
        {!isLast && <Box sx={{ width: "2px", flex: 1, bgcolor: "divider", my: 0.5 }} />}
      </Box>

      {/* content */}
      <Box sx={{ flex: 1, minWidth: 0, pt: 0.25, pb: isLast ? 0 : 2.25 }}>
        <Box sx={{ display: "flex", alignItems: "baseline", justifyContent: "space-between", gap: 1 }}>
          <Typography variant="body2" fontWeight={600} sx={{ lineHeight: 1.4 }}>
            {event.title}
          </Typography>
          <Typography
            variant="caption"
            color="text.secondary"
            sx={{ flexShrink: 0, whiteSpace: "nowrap" }}
          >
            {formatTimestamp(event.at)}
          </Typography>
        </Box>

        {/* status transition chips */}
        {event.from && event.to && (
          <Box sx={{ display: "flex", alignItems: "center", gap: 0.75, mt: 0.75, flexWrap: "wrap" }}>
            <ControlStatusChip status={event.from} size="small" />
            <ArrowRight size={13} style={{ opacity: 0.5, flexShrink: 0 }} />
            <ControlStatusChip status={event.to} size="small" />
          </Box>
        )}

        {event.badge && (
          <Chip
            label={event.badge.label}
            size="small"
            variant="outlined"
            sx={{ mt: 0.75, height: 20, color: event.badge.color, borderColor: event.badge.color, "& .MuiChip-label": { px: 1, fontSize: "0.68rem", fontWeight: 600 } }}
          />
        )}

        {event.body && (
          <Typography
            variant="body2"
            color="text.secondary"
            sx={{
              mt: 0.75,
              lineHeight: 1.6,
              p: event.tone === "comment" || event.tone === "ai" ? 1.25 : 0,
              borderRadius: 1.25,
              bgcolor: event.tone === "comment" || event.tone === "ai" ? "action.hover" : "transparent",
            }}
          >
            {event.body}
          </Typography>
        )}

        <Typography variant="caption" color="text.disabled" sx={{ mt: 0.5, display: "block" }}>
          {event.actor}
        </Typography>
      </Box>
    </Box>
  );
}
