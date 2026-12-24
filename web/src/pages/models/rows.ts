// The rows of the Models page as code: what a row shows and which button it
// has, the facts of a row, and the order of the rows.

import { HubDownloadFailed, HubDownloadPaused, HubDownloadQueued, HubDownloadRunning, InstanceFailed, InstanceQueued, InstanceReady, InstanceStarting, InstanceLoading, InstanceStopping, ReplaceUnloadNotStarted, type HubDownload, type Instance, type Model } from "../../api/types.gen";
import type { Translate } from "../../strings";
import { formatAmount, sizeText } from "../../ui/format";
import { faultWord } from "./engineFault";
import { stateView } from "../serve/InstanceTicket";
import { canLoad, isActive, isDraft, isOther } from "../serve/fleet";
import type { LoadInput } from "../serve/swap";

/** The states of a row. Each one has its own text and button. */
export type RowKind =
  | "waiting"
  | "unloadingFirst"
  | "starting"
  | "progress"
  | "loaded"
  | "notConfirmed"
  | "failed"
  | "onDisk";

/** The button of a row: Load, Unload, Cancel, or none. */
export type RowAction = "load" | "unload" | "cancel" | "wait" | "none";

/** What a row shows, and what its one button does. */
export interface RowState {
  readonly kind: RowKind;
  readonly action: RowAction;
  /** The instance that the row shows, or null. */
  readonly instance: Instance | null;
  /** The replies that the loaded model answers, while this row waits for them. */
  readonly replies: number;
  /** The name of the loaded model that this row unloads first, or null. */
  readonly replaces: string | null;
  /** True when Load is off because another model is queued, starting, loading or stopping, or a load is pending. */
  readonly locked: boolean;
  /** True while the button shows that its action runs. */
  readonly busy: boolean;
}

// The states of an instance that hold the engine but are not ready.
const BUSY_STATES: readonly string[] = [InstanceQueued, InstanceStarting, InstanceLoading, InstanceStopping];

/**
 * Reports whether another model holds the engine, or a load of another model
 * is pending. Load of this row is off then, so a swap never cuts a load.
 */
function otherBusy(model: string, instances: readonly Instance[], pending: LoadInput | null): boolean {
  if (pending !== null && pending.model !== model) {
    return true;
  }
  return instances.some((instance) => instance.model !== model && BUSY_STATES.includes(instance.state));
}

/**
 * Returns the state of the row of a model, and its button. The first rule
 * that holds decides. A load of this row that waits or unloads comes first,
 * then the instance of the model, then the files on the disk.
 */
export function rowStateOf(model: Pick<Model, "id" | "kind">, instances: readonly Instance[], pending: LoadInput | null): RowState {
  const locked = otherBusy(model.id, instances, pending);
  const base = { instance: null, replies: 0, replaces: null, locked, busy: false } as const;

  // The request on its way: the daemon has not answered yet.
  if (pending !== null && pending.model === model.id) {
    return { ...base, kind: "starting", action: "load", busy: true, locked: false };
  }

  // A queued load: the daemon waits for the replies, unloads the replaced model, and loads this one.
  const queued = instances.find((instance) => instance.model === model.id && instance.state === InstanceQueued) ?? null;
  if (queued !== null) {
    const replaces = queued.replaces ?? null;
    const name = replaces?.model_name ?? null;
    // Cancel works until the unload starts. After that the unload runs to its end.
    if (replaces !== null && replaces.unload === ReplaceUnloadNotStarted) {
      const replies = instances.find((instance) => instance.id === replaces.instance)?.in_flight ?? 0;
      if (replies > 0) {
        return { ...base, kind: "waiting", action: "cancel", instance: queued, replies, replaces: name, locked: false };
      }
      return { ...base, kind: "unloadingFirst", action: "cancel", instance: queued, replaces: name, locked: false };
    }
    return { ...base, kind: "unloadingFirst", action: "wait", instance: queued, replaces: name, locked: false, busy: true };
  }

  const active = instances.find((instance) => instance.model === model.id && isActive(instance)) ?? null;
  if (active !== null) {
    if (active.state === InstanceReady) {
      return { ...base, kind: "loaded", action: "unload", instance: active, replies: active.in_flight };
    }
    return {
      ...base,
      kind: "progress",
      action: "unload",
      instance: active,
      replies: active.in_flight,
      busy: active.state === InstanceStopping,
    };
  }

  // A stuck instance of this model holds its row, also when a newer failed load comes after it.
  const stuck = instances.find((instance) => instance.model === model.id && instance.stop_unconfirmed !== undefined) ?? null;
  if (stuck !== null) {
    return { ...base, kind: "notConfirmed", action: "unload", instance: stuck, busy: stuck.stop_unconfirmed?.retrying === true };
  }
  const newest = instances.find((instance) => instance.model === model.id) ?? null;
  if (newest !== null && newest.state === InstanceFailed) {
    return { ...base, kind: "failed", action: "load", instance: newest };
  }
  if (!canLoad(model)) {
    return { ...base, kind: "onDisk", action: "none" };
  }
  return { ...base, kind: "onDisk", action: "load" };
}

/** The word of a row's state: the count of a wait, the state of the instance, or the state of the files. */
export function stateText(t: Translate, state: RowState): string {
  switch (state.kind) {
    case "waiting":
      return state.replies === 1
        ? t("models.state.waiting.one", { model: state.replaces ?? "" })
        : t("models.state.waiting.other", { count: formatAmount(state.replies), model: state.replaces ?? "" });
    case "unloadingFirst":
      return t("models.state.unloadingFirst", { model: state.replaces ?? "" });
    case "starting":
      return t("instance.state.starting");
    case "loaded":
      return t(faultWord(state.instance) ?? "models.state.loaded");
    case "notConfirmed":
      return t("models.state.notConfirmed");
    case "failed":
      return t("instance.state.failed");
    case "progress":
      return state.instance === null ? "" : t(stateView[state.instance.state]?.text ?? "instance.state.unknown");
    default:
      return t("models.state.onDisk");
  }
}

/**
 * Returns the short facts of a row: the format, the context and whether the
 * model reads images. The context is the one of the instance when it runs.
 */
export function rowFacts(t: Translate, model: Model, instance: Instance | null): string[] {
  const parts: string[] = [];
  if (model.format !== "") {
    parts.push(model.format.toUpperCase());
  }
  const context = instance !== null && instance.context_length > 0 ? instance.context_length : model.context_length;
  if (context > 0) {
    parts.push(t("serve.context.tokens", { amount: formatAmount(context) }));
  }
  if (model.vision) {
    parts.push(t("models.facts.vision"));
  }
  // The GPU memory that a ready engine holds. Without a reading there is no fact.
  const held = instance !== null && instance.state === InstanceReady ? sizeText(t, instance.gpu_memory_bytes) : null;
  if (held !== null) {
    parts.push(t("instance.held.gpu", { size: held }));
  }
  return parts;
}

/**
 * Returns the models in the order of their rows: the favorites first, then the
 * other models, then the drafts, then the files of an unknown type. Each part
 * keeps the order of the daemon. A loaded model keeps its place: a row that
 * moves under the pointer would swap a model by a second press.
 */
export function orderRows(models: readonly Model[], favorites: ReadonlySet<string>): Model[] {
  const loadable = models.filter((model) => canLoad(model) && !isDraft(model) && !isOther(model));
  const fav = loadable.filter((model) => favorites.has(model.id));
  const rest = loadable.filter((model) => !favorites.has(model.id));
  return [
    ...fav,
    ...rest,
    ...models.filter((model) => isDraft(model)),
    ...models.filter((model) => isOther(model)),
  ];
}

/** The download states that show as rows: the ones that are not finished. A finished download is a model. */
const SHOWN_STATES: readonly string[] = [HubDownloadRunning, HubDownloadQueued, HubDownloadPaused, HubDownloadFailed];

/**
 * Returns the downloads that show as rows of the table: queued, running, paused
 * and failed ones. A finished download is a model by then. A cancelled one stays
 * on Discover.
 */
export function activeDownloads(jobs: readonly HubDownload[]): HubDownload[] {
  return jobs.filter((job) => SHOWN_STATES.includes(job.state));
}

/** Reports whether a path is inside a folder. The separators of Windows and of other systems both count. */
function insideFolder(path: string, folder: string): boolean {
  if (folder === "") {
    return false;
  }
  return path === folder || path.startsWith(`${folder}/`) || path.startsWith(`${folder}\\`);
}

/**
 * Returns the models that are not in the folder of a download that shows as a row.
 * The row shows the download, so the model is left out and nothing shows twice.
 */
export function withoutDownloading(models: readonly Model[], jobs: readonly HubDownload[]): Model[] {
  const folders = activeDownloads(jobs).map((job) => job.folder);
  return models.filter((model) => !folders.some((folder) => insideFolder(model.path, folder)));
}
