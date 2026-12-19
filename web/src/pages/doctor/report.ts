// The doctor as the pages read it: the query of the report, the fresh run,
// the three steps of a fix, and the rules that turn a report into what a
// page shows and into plain text.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeFixTokenInvalid,
  DoctorFail,
  DoctorInfo,
  DoctorOK,
  DoctorWarn,
  type DoctorFinding,
  type DoctorFixApplyRequest,
  type DoctorFixPreview,
  type DoctorFixResult,
  type DoctorReport,
  type DoctorStatus,
} from "../../api/types.gen";
import type { StringKey, Translate } from "../../strings";
import type { StatusTone } from "../../ui/Badge";
import type { Grade } from "../../ui/GradeCard";

/** The statuses in the order a page counts them: the worst first. */
export const STATUS_ORDER: readonly DoctorStatus[] = [DoctorFail, DoctorWarn, DoctorInfo, DoctorOK];

/** How a page shows a status: the tone of the icon and a literal word. */
export interface StatusView {
  readonly tone: StatusTone;
  readonly text: StringKey;
}

const STATUS_VIEWS: Readonly<Record<string, StatusView>> = {
  [DoctorOK]: { tone: "good", text: "doctor.status.ok" },
  [DoctorInfo]: { tone: "info", text: "doctor.status.info" },
  [DoctorWarn]: { tone: "caution", text: "doctor.status.warn" },
  [DoctorFail]: { tone: "failure", text: "doctor.status.fail" },
};

/**
 * Returns how a page shows a status. A status that this workbench does not
 * know shows as neutral, with a word that says so.
 */
export function statusView(status: string): StatusView {
  return STATUS_VIEWS[status] ?? { tone: "neutral", text: "doctor.status.unknown" };
}

const GRADES: readonly Grade[] = ["A", "B", "C"];

/** Returns the grade of the grade card, or null for a grade that the card does not know. */
export function gradeOf(value: string): Grade | null {
  return GRADES.find((grade) => grade === value) ?? null;
}

/** Returns the number of findings for each status. Every status of STATUS_ORDER is present. */
export function countByStatus(report: DoctorReport): Readonly<Record<string, number>> {
  const counts: Record<string, number> = {};
  for (const status of STATUS_ORDER) {
    counts[status] = 0;
  }
  for (const group of report.groups) {
    for (const finding of group.findings) {
      counts[finding.status] = (counts[finding.status] ?? 0) + 1;
    }
  }
  return counts;
}

/**
 * Returns the findings that need attention: those with the status fail,
 * then those with warn, each in the order of the report. No report gives
 * none.
 */
export function attentionFindings(report: DoctorReport | undefined): DoctorFinding[] {
  if (!report) {
    return [];
  }
  const all = report.groups.flatMap((group) => group.findings);
  return [...all.filter((finding) => finding.status === DoctorFail), ...all.filter((finding) => finding.status === DoctorWarn)];
}

/** Reports whether the daemon refused an apply because the token is not the one of the last preview, was used, or is too old. */
export function isTokenInvalid(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeFixTokenInvalid;
}

// The indent of a finding under its group, and of a detail under its finding.
const FINDING_INDENT = "  ";
const DETAIL_INDENT = "    ";

/**
 * Returns the report as plain text, for a bug report or a forum post. It
 * uses literal strings only. The time of the run stays in RFC 3339, so the
 * text is the same in every time zone.
 */
export function reportText(report: DoctorReport, t: Translate): string {
  const lines = [
    t("doctor.text.title"),
    t("doctor.text.ran", { time: report.ran_at }),
    t("doctor.text.grade", { grade: report.grade, reason: report.grade_reason }),
  ];
  for (const group of report.groups) {
    lines.push("", group.title);
    for (const finding of group.findings) {
      lines.push(
        FINDING_INDENT +
          t("doctor.text.finding", {
            status: t(statusView(finding.status).text),
            title: finding.title,
            summary: finding.summary,
          }),
      );
      if (finding.explanation) {
        lines.push(DETAIL_INDENT + finding.explanation);
      }
      for (const item of finding.evidence) {
        lines.push(DETAIL_INDENT + t("doctor.text.evidence", { label: item.label, value: item.value }));
      }
      if (finding.field_note) {
        lines.push(DETAIL_INDENT + t("doctor.finding.fieldNote", { note: finding.field_note }));
      }
      if (finding.fix) {
        const key: StringKey = finding.fix.applied ? "doctor.text.fixApplied" : "doctor.fix.label";
        lines.push(DETAIL_INDENT + t(key, { change: finding.fix.change }));
      }
    }
  }
  return `${lines.join("\n")}\n`;
}

/**
 * Reads GET /api/v1/doctor while signed in. The daemon runs the checks when
 * it has no report yet; the checks are cheap and change nothing.
 */
export function useDoctorReport(): UseQueryResult<DoctorReport> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.doctor,
    queryFn: ({ signal }) => client.request<DoctorReport>("GET", "/doctor", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/** GET /api/v1/doctor?fresh=true: runs the checks again. The answer replaces the report in the cache. */
export function useRunDoctor(): UseMutationResult<DoctorReport, unknown, void> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => client.request<DoctorReport>("GET", "/doctor", { query: { fresh: "true" } }),
    onSuccess: (report) => queryClient.setQueryData(queryKeys.doctor, report),
  });
}

/** POST /api/v1/doctor/fixes/{id}/preview. The variable is the fix ID. Nothing changes on the machine. */
export function usePreviewFix(): UseMutationResult<DoctorFixPreview, unknown, string> {
  const client = useApiClient();
  return useMutation({
    mutationFn: (id: string) =>
      client.request<DoctorFixPreview>("POST", `/doctor/fixes/${encodeURIComponent(id)}/preview`),
  });
}

/** The variables of an apply: the fix ID and the token of its last preview. */
export interface ApplyRequest {
  readonly id: string;
  readonly token: string;
}

/**
 * POST /api/v1/doctor/fixes/{id}/apply with the token of the preview. The
 * report is read again afterwards, because the daemon runs the checks again
 * after a fix.
 */
export function useApplyFix(): UseMutationResult<DoctorFixResult, unknown, ApplyRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, token }: ApplyRequest) =>
      client.request<DoctorFixResult>("POST", `/doctor/fixes/${encodeURIComponent(id)}/apply`, {
        body: { token } satisfies DoctorFixApplyRequest,
      }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.doctor }),
  });
}

/** POST /api/v1/doctor/fixes/{id}/undo. The variable is the fix ID. The report is read again afterwards. */
export function useUndoFix(): UseMutationResult<DoctorFixResult, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      client.request<DoctorFixResult>("POST", `/doctor/fixes/${encodeURIComponent(id)}/undo`),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.doctor }),
  });
}
