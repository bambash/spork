// The fit of a model before a load, as the Serve page reads it. Go sends the
// codes of a verdict; this file picks the string of each code and reads the
// two routes: the list of labels and the verdict of one set of settings.

import { keepPreviousData, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";

import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  FitUnavailableEngineNotChecked,
  type FitAnswer,
  type FitListResponse,
  type FitRequest,
  type Model,
  type ModelSettingsResponse,
} from "../../api/types.gen";
import { type StringKey, type Translate } from "../../strings";
import { formatAmount } from "../../ui/format";
import type { StartOptions } from "./settings";

/** The query key of a verdict. The query adds the model ID, the options and the settings read. */
export const FIT_MODEL_KEY = "fit.model";

/** The wait after an edit of the settings before the page asks for a verdict. */
export const FIT_DEBOUNCE_MS = 400;

/** The wait between two asks while the daemon has no reading yet. */
export const FIT_SETTLING_MS = 3000;

/** The number of answers that a daemon with no reading yet may send before the page stops asking. */
const FIT_SETTLING_ANSWERS = 6;

// The words of the codes. Each map names the key of a string in the table, in
// full, so that TypeScript checks the key and the table test finds it. A code
// that a map lacks shows the fallback of its family.

/** The key of the words of each code of one family. */
export type WordMap = Readonly<Record<string, StringKey>>;

export const labelWords: WordMap = {
  fits: "serve.fit.label.fits",
  streams_from_disk: "serve.fit.label.streams_from_disk",
  tight: "serve.fit.label.tight",
  will_not_fit: "serve.fit.label.will_not_fit",
};

export const limitNameWords: WordMap = {
  gpu_memory: "serve.fit.limitName.gpu_memory",
  windows_ram: "serve.fit.limitName.windows_ram",
  locked_ram: "serve.fit.limitName.locked_ram",
  commit_limit: "serve.fit.limitName.commit_limit",
  disk: "serve.fit.limitName.disk",
  model_context: "serve.fit.limitName.model_context",
  settings_context: "serve.fit.limitName.settings_context",
};

/** The sentence of a limit, by its code and then its status. */
export const limitWords: Readonly<Record<string, WordMap>> = {
  gpu_memory: {
    over: "serve.fit.limit.gpu_memory.over",
    tight: "serve.fit.limit.gpu_memory.tight",
  },
  windows_ram: {
    over: "serve.fit.limit.windows_ram.over",
    tight: "serve.fit.limit.windows_ram.tight",
  },
  locked_ram: {
    over: "serve.fit.limit.locked_ram.over",
    tight: "serve.fit.limit.locked_ram.tight",
  },
  commit_limit: {
    over: "serve.fit.limit.commit_limit.over",
    tight: "serve.fit.limit.commit_limit.tight",
  },
  disk: {
    over: "serve.fit.limit.disk.over",
    tight: "serve.fit.limit.disk.tight",
  },
};

export const reasonWords: WordMap = {
  input_invalid: "serve.fit.reason.input_invalid",
  setting_not_modeled: "serve.fit.reason.setting_not_modeled",
  expert_share_unknown: "serve.fit.reason.expert_share_unknown",
  ram_tier_engine_decides: "serve.fit.reason.ram_tier_engine_decides",
  context_unknown: "serve.fit.reason.context_unknown",
  kv_type_unknown: "serve.fit.reason.kv_type_unknown",
  kv_geometry_unknown: "serve.fit.reason.kv_geometry_unknown",
  kv_inside_reserve: "serve.fit.reason.kv_inside_reserve",
  kv_cache_too_small: "serve.fit.reason.kv_cache_too_small",
  coefficient_missing: "serve.fit.reason.coefficient_missing",
  split_untested: "serve.fit.reason.split_untested",
  page_file_below_share: "serve.fit.reason.page_file_below_share",
  reading_missing: "serve.fit.reason.reading_missing",
  plan_gpu_busy: "serve.fit.reason.plan_gpu_busy",
  no_context_fits: "serve.fit.reason.no_context_fits",
  limit_ignores_context: "serve.fit.reason.limit_ignores_context",
  weights_gpu_only: "serve.fit.reason.weights_gpu_only",
  weights_exceed_memory: "serve.fit.reason.weights_exceed_memory",
};

export const stepWords: WordMap = {
  shorter_context: "serve.fit.step.shorter_context",
  smaller_model: "serve.fit.step.smaller_model",
  free_ram: "serve.fit.step.free_ram",
  lower_ram_tier: "serve.fit.step.lower_ram_tier",
  larger_page_file: "serve.fit.step.larger_page_file",
  free_disk: "serve.fit.step.free_disk",
  set_ram_tier: "serve.fit.step.set_ram_tier",
  set_expert_cache: "serve.fit.step.set_expert_cache",
  set_context: "serve.fit.step.set_context",
  check_settings: "serve.fit.step.check_settings",
  remove_setting: "serve.fit.step.remove_setting",
  keep_default_context: "serve.fit.step.keep_default_context",
  larger_kv_cache: "serve.fit.step.larger_kv_cache",
  watch_first_load: "serve.fit.step.watch_first_load",
  open_doctor: "serve.fit.step.open_doctor",
  expect_slower: "serve.fit.step.expect_slower",
  choose_model: "serve.fit.step.choose_model",
  expect_slow_replies: "serve.fit.step.expect_slow_replies",
};

export const termWords: WordMap = {
  weights_gpu: "serve.fit.term.weights_gpu",
  expert_cache: "serve.fit.term.expert_cache",
  expert_cache_reserve: "serve.fit.term.expert_cache_reserve",
  kv_cache: "serve.fit.term.kv_cache",
  gpu_overhead: "serve.fit.term.gpu_overhead",
  ram_tier: "serve.fit.term.ram_tier",
  kv_locked: "serve.fit.term.kv_locked",
  kv_ram: "serve.fit.term.kv_ram",
  weights_ram: "serve.fit.term.weights_ram",
  engine_process: "serve.fit.term.engine_process",
  ram_floor: "serve.fit.term.ram_floor",
  commit_charge: "serve.fit.term.commit_charge",
  gpu_allocations: "serve.fit.term.gpu_allocations",
  engine_ram: "serve.fit.term.engine_ram",
  download: "serve.fit.term.download",
  engine_cache: "serve.fit.term.engine_cache",
  kv_cache_shortfall: "serve.fit.term.kv_cache_shortfall",
};

export const sourceWords: WordMap = {
  measured: "serve.fit.source.measured",
  engine: "serve.fit.source.engine",
  setting: "serve.fit.source.setting",
  estimate: "serve.fit.source.estimate",
};

export const statusWords: WordMap = {
  pass: "serve.fit.status.pass",
  tight: "serve.fit.status.tight",
  over: "serve.fit.status.over",
  unknown: "serve.fit.status.unknown",
};

export const planWords: WordMap = {
  none: "serve.fit.plan.none",
  used: "serve.fit.plan.used",
  ignored_gpu_busy: "serve.fit.plan.ignored_gpu_busy",
};

export const basisWords: WordMap = {
  current: "serve.fit.basis.current",
  before_load: "serve.fit.basis.before_load",
};

export const unavailableWords: WordMap = {
  prep_running: "serve.fit.unavailable.prepRunning",
  engine_not_checked: "serve.fit.unavailable.engineNotChecked",
  engine_not_modeled: "serve.fit.unavailable.engineNotModeled",
  no_idle_reading: "serve.fit.unavailable.noIdleReading",
  machine_settling: "serve.fit.unavailable.machineSettling",
  check_failed: "serve.fit.unavailable.checkFailed",
};

/** The fallback keys: a code that a map lacks reads as one of these. */
const unknownWord: StringKey = "serve.fit.unknown";
const unknownLine: StringKey = "serve.fit.unknown.line";

/** Returns the string of the code in the map, or the fallback when the map lacks the code. */
function wordOf(t: Translate, map: WordMap, code: string, fallback: StringKey): string {
  return Object.prototype.hasOwnProperty.call(map, code) ? t(map[code] ?? fallback) : t(fallback);
}

/** The words of a label. A label the page does not know reads as not known. */
export function labelWord(t: Translate, label: string): string {
  return wordOf(t, labelWords, label, unknownWord);
}

/** Reports whether the page has a name for the limit. */
export function isKnownLimit(code: string): boolean {
  return Object.prototype.hasOwnProperty.call(limitNameWords, code);
}

/** The sentence of a limit with its status, or the fallback sentence. */
export function limitSentence(t: Translate, code: string, status: string): string {
  const byStatus = Object.prototype.hasOwnProperty.call(limitWords, code) ? limitWords[code] : undefined;
  return wordOf(t, byStatus ?? {}, status, unknownLine);
}

/** The words of a reason. */
export function reasonSentence(t: Translate, reason: string): string {
  return wordOf(t, reasonWords, reason, unknownLine);
}

/** The words of the next step. The shorter context names its tokens; without them, the step is the fallback. */
export function stepSentence(t: Translate, step: string, tokens: number | null): string {
  if (step === "shorter_context") {
    return tokens === null ? t(unknownLine) : t("serve.fit.step.shorter_context", { tokens: formatAmount(tokens) });
  }
  return wordOf(t, stepWords, step, unknownLine);
}

/** The words of an unavailable code. */
export function unavailableSentence(t: Translate, code: string): string {
  return wordOf(t, unavailableWords, code, unknownLine);
}

/** The name of a limit, in the arithmetic. */
export function limitName(t: Translate, code: string): string {
  return wordOf(t, limitNameWords, code, unknownWord);
}

/** The words of a status of a limit, in the arithmetic. */
export function statusWord(t: Translate, status: string): string {
  return wordOf(t, statusWords, status, unknownWord);
}

/** The words of a source of a number, in the arithmetic. */
export function sourceWord(t: Translate, source: string): string {
  return wordOf(t, sourceWords, source, unknownWord);
}

/** The words of a part of a sum, in the arithmetic. */
export function termWord(t: Translate, term: string): string {
  return wordOf(t, termWords, term, unknownWord);
}

/** The words of the engine's plan for a verdict. */
export function planWord(t: Translate, plan: string): string {
  return wordOf(t, planWords, plan, unknownLine);
}

/** The words of a basis: the reading that the verdict uses. A basis the page does not know gives null. */
export function basisWord(t: Translate, basis: string): string | null {
  return Object.prototype.hasOwnProperty.call(basisWords, basis) ? t(basisWords[basis] ?? unknownLine) : null;
}

/** The label of each model of the list, by model ID. A model with no label is absent from the map. */
export function labelsOf(list: FitListResponse | undefined): Map<string, string> {
  const labels = new Map<string, string>();
  for (const entry of list?.models ?? []) {
    if (entry.label !== null) {
      labels.set(entry.model, entry.label);
    }
  }
  return labels;
}

/** The key of the options that the page sends: the form's options when they changed, else none. Null while the form holds no readable value. */
export function optionsKeyOf(options: StartOptions | null, changed: boolean): string | null {
  return options === null ? null : JSON.stringify(changed ? options : {});
}

/** The engines whose listed models all say that no copy of the engine is kept, with one model of each. */
export function uncheckedEngines(models: readonly Model[], list: FitListResponse): Map<string, string> {
  const byId = new Map(list.models.map((entry) => [entry.model, entry]));
  const groups = new Map<string, { first: string; all: boolean }>();
  for (const model of models) {
    const entry = byId.get(model.id);
    if (entry === undefined) {
      continue;
    }
    const group = groups.get(model.engine) ?? { first: model.id, all: true };
    group.all = group.all && entry.unavailable === FitUnavailableEngineNotChecked;
    groups.set(model.engine, group);
  }
  const result = new Map<string, string>();
  for (const [engine, group] of groups) {
    if (group.all) {
      result.set(engine, group.first);
    }
  }
  return result;
}

/** Returns the value after it has held still for the given time. */
export function useDebounced<T>(value: T, ms: number): T {
  const [shown, setShown] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setShown(value), ms);
    return () => clearTimeout(timer);
  }, [value, ms]);
  return shown;
}

// A fit is a read of the daemon. The page asks when it opens, when the fleet
// turns idle, when the list changes, and when the settings change. It never
// asks on a vitals sample.
const FIT_READS = {
  staleTime: Number.POSITIVE_INFINITY,
  refetchOnWindowFocus: false,
  refetchOnMount: "always" as const,
  retry: false,
};

/** The query key of the list of labels. The page invalidates it when the engine reads settle. */
export const FIT_LIST_KEY = "fit.list";

/** Reads GET /api/v1/models/fit while signed in. A daemon without the route gives an error, and the page shows no label. */
export function useFitList(models: readonly string[] | undefined, busy: boolean): UseQueryResult<FitListResponse> {
  const client = useApiClient();
  const state = useSessionState();
  const ids = models?.join("\n") ?? "";
  return useQuery({
    queryKey: [FIT_LIST_KEY, busy, ids],
    queryFn: ({ signal }) => client.request<FitListResponse>("GET", "/models/fit", { signal }),
    enabled: state.kind === "signedIn" && models !== undefined && models.length > 0,
    ...FIT_READS,
    // A kept list of an earlier state would show again when the key returns.
    gcTime: 0,
    refetchInterval: (query) =>
      query.state.data?.models.some((entry) => entry.unavailable === "machine_settling") === true &&
      query.state.dataUpdateCount < FIT_SETTLING_ANSWERS
        ? FIT_SETTLING_MS
        : false,
  });
}

/**
 * Reads the verdict of one model with the settings of the form, from
 * POST /api/v1/models/{id}/fit. Each set of settings has its own cache entry,
 * and the query of a request that a newer one replaces is cancelled, so an
 * answer for older settings never replaces a newer one. The caller checks
 * that the answer names the model.
 */
export function useModelFit(
  id: string | null,
  optionsKey: string | null,
  settingsRead: boolean,
): UseQueryResult<FitAnswer> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [FIT_MODEL_KEY, id ?? "", optionsKey ?? "", settingsRead],
    queryFn: ({ signal }) =>
      client.request<FitAnswer>("POST", `/models/${encodeURIComponent(id ?? "")}/fit`, {
        body: { options: JSON.parse(optionsKey ?? "{}") as FitRequest["options"] } satisfies Partial<FitRequest>,
        signal,
      }),
    enabled: state.kind === "signedIn" && id !== null && optionsKey !== null,
    placeholderData: keepPreviousData,
    ...FIT_READS,
    refetchInterval: (query) =>
      query.state.data?.unavailable === "machine_settling" && query.state.dataUpdateCount < FIT_SETTLING_ANSWERS
        ? FIT_SETTLING_MS
        : false,
  });
}

/**
 * Reads the settings of one model of each engine whose copy the list does not
 * know yet. The read finds the copy, so the list is read again once the
 * reads have settled. It runs once per engine and per page mount.
 */
export function useEngineChecks(models: readonly Model[] | undefined, list: FitListResponse | undefined): void {
  const client = useApiClient();
  const queryClient = useQueryClient();
  const state = useSessionState();
  const started = useRef(new Set<string>());
  useEffect(() => {
    if (state.kind !== "signedIn" || models === undefined || list === undefined) {
      return;
    }
    for (const [engine, modelId] of uncheckedEngines(models, list)) {
      if (started.current.has(engine)) {
        continue;
      }
      started.current.add(engine);
      void queryClient
        .fetchQuery({
          queryKey: [...queryKeys.modelSettings, modelId],
          queryFn: ({ signal }) =>
            client.request<ModelSettingsResponse>("GET", `/models/${encodeURIComponent(modelId)}/settings`, { signal }),
        })
        .catch(() => undefined)
        .finally(() => void queryClient.invalidateQueries({ queryKey: [FIT_LIST_KEY] }));
    }
  }, [client, models, list, queryClient, state.kind]);
}
