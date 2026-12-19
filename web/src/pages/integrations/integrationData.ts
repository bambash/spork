// The integrations as the page reads them: the query of the list, the four
// steps of a change, and the rules that turn an integration into what the
// page shows. The token of a preview stays in the component that asked for
// it; no key value ever reaches the page.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeIntegrationTokenInvalid,
  IntegrationApplied,
  IntegrationChanged,
  IntegrationManual,
  IntegrationNotFound,
  IntegrationReady,
  type IntegrationApplyRequest,
  type IntegrationList,
  type IntegrationPreview,
  type IntegrationResult,
  type IntegrationTestResult,
} from "../../api/types.gen";
import type { StringKey } from "../../strings";
import type { StatusTone } from "../../ui/Badge";

/** How the page shows a state: the tone of the icon and a literal word. */
export interface StateView {
  readonly tone: StatusTone;
  readonly text: StringKey;
}

const STATE_VIEWS: Readonly<Record<string, StateView>> = {
  [IntegrationReady]: { tone: "info", text: "integrations.state.ready" },
  [IntegrationApplied]: { tone: "good", text: "integrations.state.applied" },
  [IntegrationChanged]: { tone: "caution", text: "integrations.state.changed" },
  [IntegrationNotFound]: { tone: "neutral", text: "integrations.state.notFound" },
  [IntegrationManual]: { tone: "neutral", text: "integrations.state.manual" },
};

/** Returns how the page shows a state. An unknown state is neutral. */
export function stateView(state: string): StateView {
  return STATE_VIEWS[state] ?? { tone: "neutral", text: "integrations.state.unknown" };
}

/** Says whether the page offers Preview in a state. */
export function canPreview(state: string): boolean {
  return state === IntegrationReady || state === IntegrationChanged;
}

/** Says whether the page offers Undo in a state. */
export function canUndo(state: string): boolean {
  return state === IntegrationApplied || state === IntegrationChanged;
}

/** The kind of one line of a unified diff. */
export type DiffKind = "header" | "hunk" | "add" | "remove" | "context";

/** One line of a unified diff. The text keeps its sign, so the kind does not rest on colour alone. */
export interface DiffLine {
  readonly kind: DiffKind;
  readonly text: string;
}

/** Splits a unified diff into lines with their kind. */
export function diffLines(diff: string): DiffLine[] {
  if (diff === "") {
    return [];
  }
  const text = diff.endsWith("\n") ? diff.slice(0, -1) : diff;
  return text.split("\n").map((line): DiffLine => {
    if (line.startsWith("--- ") || line.startsWith("+++ ")) {
      return { kind: "header", text: line };
    }
    if (line.startsWith("@@")) {
      return { kind: "hunk", text: line };
    }
    if (line.startsWith("+")) {
      return { kind: "add", text: line };
    }
    if (line.startsWith("-")) {
      return { kind: "remove", text: line };
    }
    return { kind: "context", text: line };
  });
}

/** Says whether a diff changes any line. */
export function hasChange(lines: readonly DiffLine[]): boolean {
  return lines.some((line) => line.kind === "add" || line.kind === "remove");
}

/** Says whether an apply was refused because its preview is no longer valid. */
export function isTokenInvalid(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeIntegrationTokenInvalid;
}

/** Reads GET /api/v1/integrations while signed in. */
export function useIntegrations(): UseQueryResult<IntegrationList> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.integrations,
    queryFn: ({ signal }) => client.request<IntegrationList>("GET", "/integrations", { signal }),
    enabled: state.kind === "signedIn",
  });
}

function path(id: string, step: string): string {
  return `/integrations/${encodeURIComponent(id)}/${step}`;
}

/** POST .../preview. The variable is the integration ID. Nothing changes. */
export function usePreviewIntegration(): UseMutationResult<IntegrationPreview, unknown, string> {
  const client = useApiClient();
  return useMutation({ mutationFn: (id: string) => client.request<IntegrationPreview>("POST", path(id, "preview")) });
}

/** The variables of an apply. */
export interface ApplyVars {
  readonly id: string;
  readonly token: string;
}

/** POST .../apply with the token of the preview. The list is read again afterwards. */
export function useApplyIntegration(): UseMutationResult<IntegrationResult, unknown, ApplyVars> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, token }: ApplyVars) =>
      client.request<IntegrationResult>("POST", path(id, "apply"), { body: { token } satisfies IntegrationApplyRequest }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.integrations }),
  });
}

/** POST .../undo. The list is read again afterwards. */
export function useUndoIntegration(): UseMutationResult<IntegrationResult, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => client.request<IntegrationResult>("POST", path(id, "undo")),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.integrations }),
  });
}

/** POST .../test. A test changes nothing, so the list is not read again. */
export function useTestIntegration(): UseMutationResult<IntegrationTestResult, unknown, string> {
  const client = useApiClient();
  return useMutation({ mutationFn: (id: string) => client.request<IntegrationTestResult>("POST", path(id, "test")) });
}
