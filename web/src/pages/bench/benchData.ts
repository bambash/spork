// The benchmarks as the Bench page reads them: the list with the run that
// measures, a saved run, the start and the cancel, and the rules that turn a
// result into the text of the tables.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  BenchKindPrompt,
  type BenchCaseResult,
  type BenchListResponse,
  type BenchMachine,
  type BenchRun,
  type BenchTarget,
} from "../../api/types.gen";
import type { StringKey, Translate } from "../../strings";
import { formatAmount, sizeText } from "../../ui/format";
import { usePageVisible } from "../home/vitalsData";

/** How often the page reads the list while a run measures, in milliseconds. */
export const BENCH_POLL_MS = 1000;

/** Returns the interval of the list query: each second while a run measures and the page is shown, and none otherwise. */
export function pollInterval(list: BenchListResponse | undefined, visible: boolean): number | false {
  return visible && list?.running ? BENCH_POLL_MS : false;
}

/** Reads GET /api/v1/bench while signed in, each second while a run measures and the page is shown. */
export function useBenchList(): UseQueryResult<BenchListResponse> {
  const client = useApiClient();
  const state = useSessionState();
  const visible = usePageVisible();
  return useQuery({
    queryKey: queryKeys.bench,
    queryFn: ({ signal }) => client.request<BenchListResponse>("GET", "/bench", { signal }),
    enabled: state.kind === "signedIn",
    refetchInterval: (query) => pollInterval(query.state.data, visible),
  });
}

/** Reads GET /api/v1/bench/{id} while signed in and while id is not null. A saved run does not change. */
export function useBenchRun(id: string | null): UseQueryResult<BenchRun> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.benchRun, id ?? ""],
    queryFn: ({ signal }) => client.request<BenchRun>("GET", `/bench/${encodeURIComponent(id ?? "")}`, { signal }),
    enabled: state.kind === "signedIn" && id !== null,
  });
}

/** Starts a run on the loaded model. The list is read again when the start settles. */
export function useStartBench(): UseMutationResult<BenchRun, unknown, void> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => client.request<BenchRun>("POST", "/bench"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.bench }),
  });
}

/** Cancels the run with the ID. The list is read again when the cancel settles. */
export function useCancelBench(): UseMutationResult<BenchRun, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => client.request<BenchRun>("POST", `/bench/${encodeURIComponent(id)}/cancel`),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.bench }),
  });
}

/** Returns a speed with its unit, or the words for a speed that was not measured. */
export function speedText(t: Translate, value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value) || value < 0) {
    return t("bench.noValue");
  }
  return t("amount.unit", { amount: formatAmount(value), unit: t("unit.tokensPerSecond") });
}

/** Returns a time in seconds with its unit, or the words for a time that was not measured. */
export function secondsText(t: Translate, value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value) || value < 0) {
    return t("bench.noValue");
  }
  return t("amount.unit", { amount: formatAmount(value), unit: t("unit.seconds") });
}

const CASE_NAMES: Readonly<Record<string, StringKey>> = {
  conversation: "bench.case.conversation",
  structured: "bench.case.structured",
  prose: "bench.case.prose",
};

/** Returns the name of a case. A case that this workbench does not know shows its ID. */
export function caseLabel(t: Translate, item: Pick<BenchCaseResult, "id" | "kind" | "prompt_words">): string {
  const key = CASE_NAMES[item.id];
  if (key) {
    return t(key);
  }
  if (item.kind === BenchKindPrompt) {
    return t("bench.case.prompt", { words: formatAmount(item.prompt_words) });
  }
  return item.id;
}

/** Returns the launch settings of a target by name, or the words for the engine defaults. */
export function settingsText(t: Translate, target: BenchTarget): string {
  const entries = Object.entries(target.launch_settings).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) {
    return t("bench.settings.defaults");
  }
  return entries.map(([name, value]) => `${name} ${String(value)}`).join(", ");
}

/** Returns the engine with its version, or the name alone when the version is not known. */
export function engineText(target: BenchTarget): string {
  return target.engine_version ? `${target.engine_name} ${target.engine_version}` : target.engine_name;
}

/** Returns the machine in one line: the product name, the GPU memory share and the driver. */
export function machineText(t: Translate, machine: BenchMachine): string {
  const parts = [machine.product || t("bench.machine.unknown")];
  const size = machine.gpu_memory_share_bytes > 0 ? sizeText(t, machine.gpu_memory_share_bytes) : null;
  if (size) {
    parts.push(t("bench.machine.share", { size }));
  }
  if (machine.driver_version) {
    parts.push(t("bench.machine.driver", { version: machine.driver_version }));
  }
  return parts.join(", ");
}

/** Returns the sentence that names what a result was measured on: the machine, the model, the engine and the settings. */
export function measuredOn(t: Translate, run: Pick<BenchRun, "target" | "machine">): string {
  return t("bench.measuredOn", {
    machine: machineText(t, run.machine),
    model: run.target.model_name || run.target.model,
    engine: engineText(run.target),
    settings: settingsText(t, run.target),
  });
}

/** Returns the line of the progress of a running run. */
export function progressText(t: Translate, run: BenchRun): string {
  const p = run.progress;
  if (p.run === 0) {
    return t("bench.progress.warmup", { step: p.step, steps: p.steps });
  }
  const item = run.cases.find((c) => c.id === p.case);
  return t("bench.progress.case", {
    step: p.step, steps: p.steps, case: item ? caseLabel(t, item) : p.case, run: p.run, runs: p.runs,
  });
}

const STATE_NAMES: Readonly<Record<string, StringKey>> = {
  running: "bench.state.running",
  done: "bench.state.done",
  cancelled: "bench.state.cancelled",
  failed: "bench.state.failed",
};

/** Returns the state of a run in words. A state that this workbench does not know shows as it is. */
export function stateText(t: Translate, state: string): string {
  const key = STATE_NAMES[state];
  return key ? t(key) : state;
}

/** One case of a comparison: the case of each run, or null when that run does not have it. */
export interface CompareRow {
  readonly id: string;
  readonly a: BenchCaseResult | null;
  readonly b: BenchCaseResult | null;
}

/** Returns the cases of two runs side by side: the cases of the first in order, then those only the second has. */
export function compareRows(a: BenchRun, b: BenchRun): CompareRow[] {
  const ids = [...a.cases.map((c) => c.id), ...b.cases.map((c) => c.id).filter((id) => !a.cases.some((c) => c.id === id))];
  return ids.map((id) => ({
    id,
    a: a.cases.find((c) => c.id === id) ?? null,
    b: b.cases.find((c) => c.id === id) ?? null,
  }));
}
