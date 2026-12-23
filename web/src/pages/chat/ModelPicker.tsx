// The model list of the Chat page. It reads the models, the fit, the engines
// and the downloads only while it is mounted, so a closed list costs no request.

import { useEffect, useMemo, useRef, type KeyboardEvent } from "react";

import { useQuery } from "@tanstack/react-query";

import { useApiClient, useMeta, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  EngineStateWorking,
  FitLabelWillNotFit,
  InstanceQueued,
  InstanceReady,
  InstanceStarting,
  InstanceLoading,
  InstanceStopping,
  PrepJobRunning,
  type EnginesResponse,
  type HubDownload,
  type Instance,
  type Model,
  type PrepOverview,
} from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { Link } from "../../ui/Link";
import { sizeText } from "../../ui/format";
import { DOWNLOADS_FEATURE, useHubDownloads } from "../discover/downloadData";
import { useEngines } from "../engines/engineData";
import { useEngineChecks, useFitList, labelsOf, labelWord } from "../serve/fit";
import { isActive, unconfirmedOf, useModels, useUnloadInstance, withoutDrafts } from "../serve/fleet";
import { messageOf } from "../serve/messages";
import type { LoadInput } from "../serve/swap";
import { PREP_KEY, usePrep } from "../models/prep/prepData";
import { activeDownloads, rowStateOf, stateText, withoutDownloading, type RowKind } from "../models/rows";
import { ModelList, type ModelRow } from "./ModelChoice";
import styles from "./ModelChoice.module.css";

// The states of a row in which its model holds the engine for a load or an unload: it is the one that can be chosen.
const ACTIVE_KINDS: readonly RowKind[] = ["starting", "waiting", "unloadingFirst", "progress"];

// The states of an instance in which another load or an unload runs. No other row can be chosen then.
const BUSY_STATES: readonly string[] = [InstanceQueued, InstanceStarting, InstanceLoading, InstanceStopping];

/** A model that a row can show: a model of the list, or the model of an instance that the list lacks. */
interface Candidate {
  readonly id: string;
  readonly name: string;
  /** The model of the list, or null for an instance that the list does not hold. */
  readonly model: Model | null;
  readonly engine: string | null;
  readonly size: number | null;
}

/** What the rows are built from. */
export interface PickerInput {
  /** The loadable models of the list, without the downloads that show as rows. Undefined while the list is not read. */
  readonly models: readonly Model[] | undefined;
  readonly instances: readonly Instance[];
  /** The request on its way, or null. */
  readonly pending: LoadInput | null;
  /** The ID of the chosen model, or null. */
  readonly chosenId: string | null;
  /** The fit label of each model, by model ID. A model without one is absent. */
  readonly labels: ReadonlyMap<string, string>;
  /** The state and the name of each engine, by engine ID. Undefined while the engines are not read: then no row is blocked by an engine. */
  readonly engines: ReadonlyMap<string, { readonly state: string; readonly name: string }> | undefined;
  /** The IDs of the models that a conversion works on now. Their rows are off. */
  readonly converting: ReadonlySet<string>;
}

/** What decides whether a model can be chosen, as the list shows it. */
export interface OffFacts {
  readonly unsupported: { readonly message: string } | undefined;
  readonly label: string | null;
  readonly engine: { readonly state: string; readonly name: string } | undefined;
  readonly converting: boolean;
  /** True when the unload of the model is not confirmed: the daemon refuses every start of it. */
  readonly notConfirmed: boolean;
  /** The name of the model whose unload is not confirmed, or null. The daemon refuses every load until it is. */
  readonly unloadFirst: string | null;
}

export { unconfirmedOf } from "../serve/fleet";

/**
 * The reason that a model cannot be chosen, or null when it can. The list and
 * the default of a send both use this rule, so a model that the list shows as
 * off is never the target either.
 */
export function offReasonOf(t: Translate, facts: OffFacts): string | null {
  if (facts.notConfirmed) {
    return t("models.state.notConfirmed");
  }
  if (facts.unloadFirst !== null) {
    return t("chat.model.unloadFirstRow");
  }
  if (facts.unsupported !== undefined) {
    return facts.unsupported.message;
  }
  if (facts.label === FitLabelWillNotFit) {
    return t("chat.model.willNotFit");
  }
  if (facts.engine !== undefined && facts.engine.state !== EngineStateWorking) {
    return t("chat.model.engineMissing", { engine: facts.engine.name });
  }
  if (facts.converting) {
    return t("chat.model.converting");
  }
  return null;
}

/**
 * The reads that the default of a send needs while nothing is loaded: the fit,
 * the engines, the downloads and the conversions. A read that is out or failed
 * gives no default at all, so the box asks for a choice.
 */
export interface DefaultReads {
  /** True once every read that is needed has answered. */
  readonly ready: boolean;
  readonly labels: ReadonlyMap<string, string>;
  readonly engines: ReadonlyMap<string, { readonly state: string; readonly name: string }> | undefined;
  readonly jobs: readonly HubDownload[];
  readonly converting: ReadonlySet<string>;
}

/**
 * Reads the fit, the engines, the downloads and the conversions for the default,
 * only while `enabled` holds. The models are those of the list.
 */
export function useDefaultReads(models: readonly Model[] | undefined, enabled: boolean): DefaultReads {
  const client = useApiClient();
  const state = useSessionState();
  const ids = useMemo(() => (enabled && models !== undefined ? models.map((model) => model.id) : undefined), [enabled, models]);
  const fit = useFitList(ids, false);
  useEngineChecks(enabled ? models : undefined, fit.data);
  const engines = useQuery({
    queryKey: queryKeys.engines,
    queryFn: ({ signal }) => client.request<EnginesResponse>("GET", "/engines", { signal }),
    enabled: state.kind === "signedIn" && enabled,
  });
  const meta = useMeta();
  const downloadsOn = meta.data?.features.includes(DOWNLOADS_FEATURE) ?? false;
  const hub = useHubDownloads(enabled && downloadsOn);
  const prep = useQuery({
    queryKey: PREP_KEY,
    queryFn: ({ signal }) => client.request<PrepOverview>("GET", "/prep", { signal }),
    enabled: state.kind === "signedIn" && enabled,
  });
  const jobs = useMemo(() => activeDownloads(hub.data?.downloads ?? []), [hub.data]);
  const labels = useMemo(() => labelsOf(fit.data), [fit.data]);
  const engineStates = useMemo(
    () =>
      engines.data === undefined
        ? undefined
        : new Map(engines.data.engines.map((entry) => [entry.id, { state: entry.state, name: entry.name }])),
    [engines.data],
  );
  const converting = useMemo(
    () => new Set((prep.data?.jobs ?? []).filter((job) => job.state === PrepJobRunning).map((job) => job.model_id)),
    [prep.data],
  );
  return {
    // A failed conversion read counts as no conversion: a daemon without the route, or one that answers 503 in
    // demo mode, runs none. Only a read that is out holds the default back. The fit and the engines have no
    // such fallback, so their failure gives no default.
    ready:
      enabled &&
      models !== undefined &&
      (models.length === 0 || fit.isSuccess) &&
      engines.isSuccess &&
      (!downloadsOn || hub.isSuccess) &&
      !prep.isPending,
    labels,
    engines: engineStates,
    jobs,
    converting,
  };
}

/** The rows and the line of the list. */
export interface PickerView {
  readonly rows: readonly ModelRow[];
  /** The line of the whole list, or null when it says nothing. */
  readonly line: string | null;
}

/**
 * The rows of the model list, in the order that the list shows: the models
 * that hold the engine first, then the loaded model, then the others in the
 * order of the daemon. A row that cannot be chosen says why. The line states
 * what a send does to the other models.
 */
export function pickerRows(t: Translate, input: PickerInput): PickerView {
  const candidates = candidatesOf(input.models ?? [], input.instances);
  const busy = input.pending !== null || input.instances.some((instance) => BUSY_STATES.includes(instance.state));
  const built = candidates.map((candidate) => rowOf(t, candidate, input, busy));
  // The model that loads or unloads leads, then the loaded model, then the others in the order of the daemon.
  const rows = [
    ...built.filter((entry) => entry.group === 0),
    ...built.filter((entry) => entry.group === 1),
    ...built.filter((entry) => entry.group === 2),
  ].map((entry) => entry.row);
  const loaded = input.instances.find((instance) => instance.state === InstanceReady);
  const others = rows.some((row) => row.load !== null);
  let line: string | null = null;
  if (busy) {
    line = t("models.load.locked");
  } else if (others) {
    line = loaded === undefined ? t("chat.model.others.load") : t("chat.model.others.replace", { model: loaded.model_name });
  }
  return { rows, line };
}

// The models of the list, then the instances whose model the list does not hold. Each model appears once.
function candidatesOf(models: readonly Model[], instances: readonly Instance[]): Candidate[] {
  const listed: Candidate[] = models.map((model) => ({
    id: model.id,
    name: model.name,
    model,
    engine: model.engine === "" ? null : model.engine,
    size: model.size_bytes,
  }));
  const known = new Set(models.map((model) => model.id));
  const extra: Candidate[] = [];
  for (const instance of instances) {
    if (known.has(instance.model) || !(instance.state === InstanceReady || isActive(instance))) {
      continue;
    }
    known.add(instance.model);
    extra.push({ id: instance.model, name: instance.model_name, model: null, engine: null, size: null });
  }
  return [...listed, ...extra];
}

// The row of one candidate, with its state, its facts, its reason and its load. The group orders the rows: 0 for a
// model that loads or unloads, 1 for a loaded one, 2 for the others.
function rowOf(t: Translate, candidate: Candidate, input: PickerInput, busy: boolean): { readonly row: ModelRow; readonly group: number } {
  const state = rowStateOf(candidate.model ?? { id: candidate.id }, input.instances, input.pending);
  const active = ACTIVE_KINDS.includes(state.kind);
  const loaded = state.kind === "loaded";
  const label = input.labels.get(candidate.id) ?? null;
  const engine = candidate.engine === null ? undefined : input.engines?.get(candidate.engine);
  const blocked = active
    ? null
    : busy
      ? t("models.load.locked")
      : loaded
        ? null
        : offReasonOf(t, {
            unsupported: candidate.model?.unsupported,
            label,
            engine,
            converting: input.converting.has(candidate.id),
            notConfirmed: state.kind === "notConfirmed",
            unloadFirst: unconfirmedOf(input.instances)?.model_name ?? null,
          });
  const facts = [
    active || state.kind === "failed" || state.kind === "notConfirmed" ? stateText(t, state) : null,
    sizeText(t, candidate.size),
    label === null ? null : labelWord(t, label),
  ].filter((fact): fact is string => fact !== null && fact !== "");
  const row: ModelRow = {
    id: candidate.id,
    name: candidate.name,
    chosen: input.chosenId === candidate.id,
    badge: loaded ? t("models.state.loaded") : null,
    facts,
    blocked,
    locked: busy && !active,
    load: active || loaded || state.kind === "notConfirmed" || candidate.model === null ? null : candidate.model,
  };
  return { row, group: active ? 0 : loaded || state.kind === "notConfirmed" ? 1 : 2 };
}

/** Props of the model list of the Chat page. */
export interface ModelPickerProps {
  readonly instances: readonly Instance[];
  readonly pending: LoadInput | null;
  readonly chosenId: string | null;
  /** Gets the row that the person chose. */
  readonly onChoose: (row: ModelRow) => void;
}

/**
 * The model list of the Chat page. The page mounts it only while the list is
 * open, so the reads below run only then.
 */
export function ModelPicker({ instances, pending, chosenId, onChoose }: ModelPickerProps) {
  const t = useT();
  const models = useModels(true);
  const listed = useMemo(() => (models.data === undefined ? undefined : withoutDrafts(models.data.models)), [models.data]);
  const fit = useFitList(listed?.map((model) => model.id), instances.some(isActive));
  useEngineChecks(listed, fit.data);
  const engines = useEngines();
  const meta = useMeta();
  const downloadsOn = meta.data?.features.includes(DOWNLOADS_FEATURE) ?? false;
  const hub = useHubDownloads(downloadsOn);
  const jobs = useMemo(() => activeDownloads(hub.data?.downloads ?? []), [hub.data]);
  const shown = useMemo(() => (listed === undefined ? undefined : withoutDownloading(listed, jobs)), [listed, jobs]);
  const labels = useMemo(() => labelsOf(fit.data), [fit.data]);
  const engineStates = useMemo(
    () =>
      engines.data === undefined
        ? undefined
        : new Map(engines.data.engines.map((entry) => [entry.id, { state: entry.state, name: entry.name }])),
    [engines.data],
  );
  // A stuck unload is the one thing the list offers: the notice names the model, and its button runs the stop again.
  const unload = useUnloadInstance();
  const stuck = unconfirmedOf(instances);
  const stuckBusy = stuck !== null && (stuck.stop_unconfirmed?.retrying === true || (unload.isPending && unload.variables === stuck.id));
  const retryStuck = (instance: Instance): void => {
    if (unload.isPending || instance.stop_unconfirmed?.retrying === true) {
      return;
    }
    unload.reset();
    unload.mutate(instance.id);
  };
  const stuckButton = useRef<HTMLButtonElement>(null);
  const stuckLine = stuck === null ? "" : t("serve.unconfirmed.body", { model: stuck.model_name });
  // Down from the stuck button reaches the first row; the rows keep the arrows among themselves.
  const onStuckKeyDown = (event: KeyboardEvent<HTMLDivElement>): void => {
    if (event.key !== "ArrowDown" || event.target !== stuckButton.current) {
      return;
    }
    event.preventDefault();
    wrap.current?.querySelector<HTMLElement>('[role="menuitemradio"]')?.focus();
  };
  const prep = usePrep();
  const converting = useMemo(
    () => new Set((prep.data?.jobs ?? []).filter((job) => job.state === PrepJobRunning).map((job) => job.model_id)),
    [prep.data],
  );
  const view = useMemo(
    () => pickerRows(t, { models: shown, instances, pending, chosenId, labels, engines: engineStates, converting }),
    [t, shown, instances, pending, chosenId, labels, engineStates, converting],
  );

  // The focus goes to the checked row, else the first one, when the rows arrive while the menu has the focus.
  const wrap = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const menu = wrap.current?.closest<HTMLElement>('[role="menu"]');
    const active = document.activeElement;
    if (menu === null || menu === undefined || (active !== null && active !== document.body && active !== menu)) {
      return;
    }
    // A stuck unload puts its button first: the list opens on it. Otherwise the checked row, else the first one.
    const first =
      stuckButton.current ??
      menu.querySelector<HTMLElement>('[aria-checked="true"]') ??
      menu.querySelector<HTMLElement>('[role="menuitemradio"]');
    first?.focus({ preventScroll: true });
  }, [view.rows, stuck]);

  // The stuck line stands as the line of the list, so every row is tied to it. The button stands before the list:
  // it is the first item, above the rows, and it has the focus when the list opens in this state.
  return (
    <div ref={wrap} onKeyDown={onStuckKeyDown}>
      {stuck === null ? null : (
        <div>
          <Button
            ref={stuckButton}
            size="small"
            role="menuitem"
            tabIndex={-1}
            busy={stuckBusy}
            aria-label={t("serve.unconfirmed.retryModel", { model: stuck.model_name })}
            onClick={() => retryStuck(stuck)}
          >
            {t("serve.unconfirmed.retry")}
          </Button>
          {stuck.stop_unconfirmed?.retrying === true ? <p className={styles.line}>{t("serve.unconfirmed.trying")}</p> : null}
          {unload.isError ? (
            <p className={styles.line} role="status">
              {messageOf(t, unload.error)}
            </p>
          ) : null}
        </div>
      )}
      <ModelList rows={view.rows} line={stuck === null ? view.line : stuckLine} onChoose={onChoose}>
        {models.isPending ? <p className={styles.line}>{t("chat.model.reading")}</p> : null}
        {models.isError ? (
          <p className={styles.line} role="status">
            {t("chat.model.readFailed")}
          </p>
        ) : null}
        <p className={styles.line}>
          <Link role="menuitem" tabIndex={-1} href="/models">
            {t("action.openModels")}
          </Link>
        </p>
      </ModelList>
    </div>
  );
}
