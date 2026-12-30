// The benchmarks as the Bench page reads them: the list with the run that
// measures, a saved run, the start and the cancel, and the rules that turn a
// result into the text of the tables.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  BenchKindPrompt,
  BenchDone,
  MachineMemoryDiscrete,
  MachineMemoryUnified,
  MachineMemoryUnknown,
  MachineOSLinux,
  MachineOSWindows,
  type BenchCaseResult,
  type BenchListResponse,
  type BenchMachine,
  type BenchReport,
  type BenchReportRequest,
  type BenchRun,
  type BenchSummary,
  type BenchTarget,
} from "../../api/types.gen";
import type { StringKey, Translate } from "../../strings";
import { formatAmount, sizeText } from "../../ui/format";
import { usePageVisible } from "../../vitals/vitalsData";

/** How often the page reads the list while a run measures, in milliseconds. */
export const BENCH_POLL_MS = 1000;

/** The most results that one device report holds, as internal/bench says. */
export const REPORT_MAX_RUNS = 10;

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
    queryFn: ({ signal }) => client.call("benchList", { signal }),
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
    queryFn: ({ signal }) => client.call("benchGet", { params: { id: id ?? "" }, signal }),
    enabled: state.kind === "signedIn" && id !== null,
  });
}

/** Starts a run on the loaded model. The list is read again when the start settles. */
export function useStartBench(): UseMutationResult<BenchRun, unknown, void> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => client.call("benchStart"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.bench }),
  });
}

/** Cancels the run with the ID. The list is read again when the cancel settles. */
export function useCancelBench(): UseMutationResult<BenchRun, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => client.call("benchCancel", { params: { id } }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.bench }),
  });
}

/** Makes a device report of the runs with the IDs. Spork sends the report nowhere. */
export function useBenchReport(): UseMutationResult<BenchReport, unknown, readonly string[]> {
  const client = useApiClient();
  return useMutation({
    mutationFn: (runs) =>
      client.call("benchReport", { body: { runs: [...runs] } satisfies BenchReportRequest }),
  });
}

/** Returns the saved runs that a report can hold: the finished ones, newest first, at most REPORT_MAX_RUNS. */
export function reportChoices(results: readonly BenchSummary[]): BenchSummary[] {
  return results.filter((result) => result.state === BenchDone).slice(0, REPORT_MAX_RUNS);
}

const choiceTime = new Intl.DateTimeFormat("en", {
  year: "numeric",
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
});

/**
 * Returns the label of a saved run in a list of choices. The start of the run
 * in local time comes first, to the second: "Jan 2, 2026, 05:06:07". A narrow
 * select cuts the end of the label, and the start is what tells two runs of
 * one day and one model apart.
 */
export function choiceLabel(t: Translate, result: BenchSummary): string {
  const started = new Date(result.started_at);
  const time = Number.isNaN(started.getTime()) ? t("reading.none") : choiceTime.format(started);
  return [time, result.target.model_name || result.target.model, engineText(result.target), result.id].join(" · ");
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

/** Returns the name of a machine: the product, else the GPU, else the words for an unknown machine. */
export function machineName(t: Translate, machine: BenchMachine): string {
  return machine.product || machine.gpu || t("bench.machine.unknown");
}

/** Returns true when two texts are the same once they are trimmed and their case is ignored. */
function sameText(a: string, b: string): boolean {
  return a.trim().toLowerCase() === b.trim().toLowerCase();
}

/**
 * Returns the machine in one line: its name, the GPU name of a discrete GPU
 * that the name does not already hold, the GPU memory share and the driver.
 * The GPU name of a shared memory stays out of the line; the details show it.
 */
export function machineText(t: Translate, machine: BenchMachine): string {
  const name = machineName(t, machine);
  const parts = [name];
  if (machine.memory_kind === MachineMemoryDiscrete && machine.gpu && !sameText(machine.gpu, name)) {
    parts.push(machine.gpu);
  }
  const size = machine.gpu_memory_share_bytes > 0 ? sizeText(t, machine.gpu_memory_share_bytes) : null;
  if (size) {
    parts.push(t("bench.machine.share", { size }));
  }
  if (machine.driver_version) {
    parts.push(t("bench.machine.driver", { version: machine.driver_version }));
  }
  return parts.join(", ");
}

/** Returns the architecture in the product's words, or null when the run does not record it. An architecture that this workbench does not know shows as the API sends it. */
export function archText(t: Translate, arch: string | undefined): string | null {
  const value = textOf(arch);
  if (value === "") {
    return null;
  }
  if (value === "amd64") {
    return t("bench.machine.arch.amd64");
  }
  if (value === "arm64") {
    return t("bench.machine.arch.arm64");
  }
  return value;
}

/** Returns the system with its architecture, or null when the run does not record it. */
export function systemText(t: Translate, machine: BenchMachine): string | null {
  if (!machine.os) {
    return null;
  }
  let system: string;
  if (machine.os === MachineOSWindows) {
    system = t("bench.system.windows");
  } else if (machine.os === MachineOSLinux) {
    system = t(machine.wsl2 ? "bench.system.wsl2" : "bench.system.linux");
  } else {
    system = machine.os;
  }
  const arch = archText(t, machine.arch);
  return arch ? t("bench.system.line", { system, arch }) : system;
}

/** Returns the RAM that the system sees, or null when the run does not record a size above zero. */
export function ramText(t: Translate, machine: BenchMachine): string | null {
  const bytes = machine.ram_bytes ?? 0;
  if (!(bytes > 0)) {
    return null;
  }
  const size = sizeText(t, bytes);
  if (size === null) {
    return null;
  }
  return machine.wsl2 ? t("bench.ram.wsl2", { size }) : size;
}

const MEMORY_KIND_NAMES: Readonly<Record<string, StringKey>> = {
  [MachineMemoryUnified]: "bench.memoryKind.unified",
  [MachineMemoryDiscrete]: "bench.memoryKind.discrete",
  [MachineMemoryUnknown]: "bench.memoryKind.unknown",
};

/** Returns the kind of memory in words, or null when the run does not record it. A kind that this workbench does not know shows as it is. */
export function memoryKindText(t: Translate, machine: BenchMachine): string | null {
  if (!machine.memory_kind) {
    return null;
  }
  const key = MEMORY_KIND_NAMES[machine.memory_kind];
  return key ? t(key) : machine.memory_kind;
}

/** One fact of the details of a result: its label and its value, which reads "Not recorded" when the run does not hold it. */
export interface MachineFact {
  readonly label: string;
  readonly value: string;
}

/** Returns the device as the text of its maker and product, without the empty parts. */
function deviceText(machine: BenchMachine): string {
  return [machine.maker, machine.product]
    .map((part) => part.trim())
    .filter((part) => part !== "")
    .join(", ");
}

/** Returns the facts of a machine for the details of a result, in their order. */
export function machineFacts(t: Translate, machine: BenchMachine): MachineFact[] {
  const missing = t("bench.fact.notRecorded");
  const fact = (key: StringKey, value: string | null): MachineFact => ({
    label: t(key),
    value: value || missing,
  });
  return [
    fact("bench.fact.device", deviceText(machine)),
    fact("bench.fact.gpu", machine.gpu),
    fact("bench.fact.gpuMemory", machine.gpu_memory_share_bytes > 0 ? sizeText(t, machine.gpu_memory_share_bytes) : null),
    fact("bench.fact.driver", machine.driver_version),
    fact("bench.fact.system", systemText(t, machine)),
    fact("bench.fact.ram", ramText(t, machine)),
    fact("bench.fact.memoryKind", memoryKindText(t, machine)),
  ];
}

/** One value that two results hold and that differs, with the label of the value. */
export interface MachineDifference {
  readonly label: string;
  readonly first: string;
  readonly second: string;
}

/** How two results compare as machines: the same, a different system or memory, or a different machine. */
export interface MachineComparison {
  readonly kind: "same" | "setup" | "machine";
  readonly differences: readonly MachineDifference[];
  /** True when one of the two runs does not record its system. */
  readonly incomplete: boolean;
}

/** Returns the text of an optional value, trimmed, with no value as the empty text. */
function textOf(value: string | undefined): string {
  return (value ?? "").trim();
}

/** Returns true when a size and another size differ by more than 2 % of the larger. A size that is not above zero is not compared. */
function sizesDiffer(a: number | undefined, b: number | undefined): boolean {
  if (a === undefined || b === undefined || !(a > 0) || !(b > 0)) {
    return false;
  }
  return Math.abs(a - b) > 0.02 * Math.max(a, b);
}

/**
 * Compares two results as machines. Only a value that both runs hold takes
 * part. A different device, GPU, architecture or kind of memory makes a
 * different machine. A different system or memory on one machine makes a
 * different setup. The driver never counts: the line of the machine shows it.
 */
export function machineDifferences(t: Translate, a: BenchMachine, b: BenchMachine): MachineComparison {
  const differences: MachineDifference[] = [];
  const missing = t("bench.fact.notRecorded");
  let otherMachine = false;
  let otherSetup = false;
  const add = (key: StringKey, first: string, second: string, machine: boolean): void => {
    differences.push({ label: t(key), first, second });
    if (machine) {
      otherMachine = true;
    } else {
      otherSetup = true;
    }
  };

  // A device is compared only when both runs name a product. The maker counts when both have one.
  if (textOf(a.product) !== "" && textOf(b.product) !== "") {
    const makerDiffers = textOf(a.maker) !== "" && textOf(b.maker) !== "" && !sameText(a.maker, b.maker);
    if (!sameText(a.product, b.product) || makerDiffers) {
      add("bench.fact.device", deviceText(a), deviceText(b), true);
    }
  }
  if (textOf(a.gpu) !== "" && textOf(b.gpu) !== "" && !sameText(a.gpu, b.gpu)) {
    add("bench.fact.gpu", textOf(a.gpu), textOf(b.gpu), true);
  }

  // The system is one row. Its architecture makes a different machine; its OS or WSL2 mark makes a different setup.
  const osDiffers = textOf(a.os) !== "" && textOf(b.os) !== "" && !sameText(a.os ?? "", b.os ?? "");
  const archDiffers = textOf(a.arch) !== "" && textOf(b.arch) !== "" && !sameText(a.arch ?? "", b.arch ?? "");
  const wsl2Differs = typeof a.wsl2 === "boolean" && typeof b.wsl2 === "boolean" && a.wsl2 !== b.wsl2;
  if (osDiffers || archDiffers || wsl2Differs) {
    add(
      "bench.fact.system",
      systemText(t, a) ?? missing,
      systemText(t, b) ?? missing,
      archDiffers,
    );
  }

  if (sizesDiffer(a.gpu_memory_share_bytes, b.gpu_memory_share_bytes)) {
    add(
      "bench.fact.gpuMemory",
      sizeText(t, a.gpu_memory_share_bytes) ?? missing,
      sizeText(t, b.gpu_memory_share_bytes) ?? missing,
      false,
    );
  }
  if (sizesDiffer(a.ram_bytes, b.ram_bytes)) {
    add("bench.fact.ram", ramText(t, a) ?? missing, ramText(t, b) ?? missing, false);
  }

  // A kind that is unknown on either side is not compared: Spork could not tell it.
  const kindA = textOf(a.memory_kind);
  const kindB = textOf(b.memory_kind);
  if (kindA !== "" && kindB !== "" && kindA !== MachineMemoryUnknown && kindB !== MachineMemoryUnknown && !sameText(kindA, kindB)) {
    add("bench.fact.memoryKind", memoryKindText(t, a) ?? missing, memoryKindText(t, b) ?? missing, true);
  }

  let kind: MachineComparison["kind"] = "same";
  if (otherMachine) {
    kind = "machine";
  } else if (otherSetup) {
    kind = "setup";
  }
  return { kind, differences, incomplete: textOf(a.os) === "" || textOf(b.os) === "" };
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
