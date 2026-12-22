// The model list of the Chat page. It reads the models, the fit, the engines
// and the downloads only while it is mounted, so a closed list costs no request.

import { useEffect, useMemo, useRef } from "react";

import { useMeta } from "../../api/provider";
import {
  EngineStateWorking,
  FitLabelWillNotFit,
  InstanceQueued,
  InstanceReady,
  InstanceStarting,
  InstanceLoading,
  InstanceStopping,
  type Instance,
  type Model,
} from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Link } from "../../ui/Link";
import { sizeText } from "../../ui/format";
import { DOWNLOADS_FEATURE, useHubDownloads } from "../discover/downloadData";
import { useEngines } from "../engines/engineData";
import { useEngineChecks, useFitList, labelsOf, labelWord } from "../serve/fit";
import { isActive, useModels, withoutDrafts } from "../serve/fleet";
import type { LoadInput } from "../serve/swap";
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
        : candidate.model?.unsupported
          ? candidate.model.unsupported.message
          : label === FitLabelWillNotFit
            ? t("chat.model.willNotFit")
            : engine !== undefined && engine.state !== EngineStateWorking
              ? t("chat.model.engineMissing", { engine: engine.name })
              : null;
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
  const view = useMemo(
    () => pickerRows(t, { models: shown, instances, pending, chosenId, labels, engines: engineStates }),
    [t, shown, instances, pending, chosenId, labels, engineStates],
  );

  // The focus goes to the checked row, else the first one, when the rows arrive while the menu has the focus.
  const wrap = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const menu = wrap.current?.closest<HTMLElement>('[role="menu"]');
    const active = document.activeElement;
    if (menu === null || menu === undefined || (active !== null && active !== document.body && active !== menu)) {
      return;
    }
    (menu.querySelector<HTMLElement>('[aria-checked="true"]') ?? menu.querySelector<HTMLElement>('[role="menuitemradio"]'))?.focus({
      preventScroll: true,
    });
  }, [view.rows]);

  return (
    <div ref={wrap}>
      <ModelList rows={view.rows} line={view.line} onChoose={onChoose}>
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
