// The first-run setup, worked out from the reads that the workbench already
// makes. A step is done when the data says so. The choices come in from
// the page, which keeps them on the daemon: the skipped steps, and a first
// reply in setup. Nothing here reads the network.
//
// A read can be off on this daemon: the daemon answers not_available for a
// service that it does not offer. An off read is not a failure. Its step
// shows as not offered, and the other steps work. A read that is offered and
// fails gives its own step the failure.

import {
  CatalogFailureLongPrompt,
  CatalogWorkloadConversation,
  EngineStateWorking,
  FitLabelWillNotFit,
  FitReasonWeightsExceedMemory,
  HubDownloadFailed,
  HubDownloadPaused,
  HubDownloadQueued,
  HubDownloadRunning,
  IntegrationApplied,
  MachineFolderModels,
  MachineMemoryDiscrete,
  MachineMemoryUnified,
  type Catalog,
  type CatalogDownload,
  type CatalogFamily,
  type CatalogMeasurement,
  type CatalogProvenance,
  type CatalogSpeed,
  type CatalogVariant,
  type Engine,
  type EnginesResponse,
  type FitListEntry,
  type FleetResponse,
  type HubDownload,
  type HubDownloadList,
  type HubDownloadRequest,
  type Instance,
  type Integration,
  type IntegrationList,
  type MachineMemoryKind,
  type MachineProfile,
  type Meta,
  type Model,
  type ModelFolders,
  type ModelsResponse,
} from "../../api/types.gen";
import type { Translate } from "../../strings";
import { sizeText } from "../../ui/format";
import { speedOf } from "../discover/catalogData";
import { readyInstance, loadingInstance, currentInstance, withoutDrafts } from "../serve/fleet";
import { orderModels } from "../serve/list";

/** The steps, in the order of the path. */
export const STEP_IDS = ["engine", "folder", "model", "load", "reply", "connect"] as const;
export type StepId = (typeof STEP_IDS)[number];

/** The engine that setup offers. It is the only engine that setup installs. */
export const SETUP_ENGINE = "basalt";

/** The feature of the chat route in the meta. */
export const CHAT_FEATURE = "chat";

/**
 * At most this many catalog picks are offered: one for each family of the
 * owner's list. The first is the primary pick, and the rest show in a
 * closed disclosure.
 */
export const MAX_PICKS = 4;

/** The other picks that show in a closed disclosure: every pick but the primary one. */
const OTHER_PICKS = MAX_PICKS - 1;

/** The result of one read of the workbench. */
export interface Read<T> {
  readonly data: T | undefined;
  /** The read was offered and failed. */
  readonly failed: boolean;
  /** The daemon does not offer the read's service: it answers not_available. */
  readonly off?: boolean;
  /** The error of a failed read, for its message. */
  readonly error?: unknown;
}

/** Every read that the steps need, and what the page passes in. */
export interface SetupInput {
  readonly meta: Read<Meta>;
  readonly engines: Read<EnginesResponse>;
  readonly models: Read<ModelsResponse>;
  readonly folders: Read<ModelFolders>;
  readonly fleet: Read<FleetResponse>;
  readonly integrations: Read<IntegrationList>;
  /** The machine profile, when the daemon has one. It gives the free space. */
  readonly machine: MachineProfile | undefined;
  /** The steps that the person skipped. */
  readonly skipped: readonly StepId[];
  /** The person got a first reply in setup. */
  readonly replied: boolean;
}

/** What the steps know: the facts of the reads, in the shape the steps use. */
export interface SetupFacts {
  readonly engines: readonly Engine[];
  /** The first engine that works, or null. */
  readonly workingEngine: Engine | null;
  readonly folder: string;
  /** The saved folders of the models. Empty when the read is not there. */
  readonly folders: ModelFolders;
  /** The models that a working engine serves. */
  readonly served: readonly Model[];
  readonly instances: readonly Instance[];
  readonly loading: Instance | null;
  readonly failed: Instance | null;
  readonly ready: Instance | null;
  readonly applied: Integration | null;
  /** The free space of the disk that holds the models folder, or null when it is not known. */
  readonly freeBytes: number | null;
  /** The memory of the GPU when it has memory of its own, or null. See dedicatedGpuBytesOf. */
  readonly gpuBytes: number | null;
  readonly replied: boolean;
}

/** One step: whether it is done, whether the daemon offers it, and whether its read failed. */
export interface SetupStep {
  readonly id: StepId;
  readonly done: boolean;
  readonly offered: boolean;
  /** The error of the read that failed, or undefined when the step did not fail. */
  readonly failure: { readonly error: unknown } | undefined;
}

/** What the page shows: a read that waits, a failed meta read, or the steps. */
export type SetupView =
  | { readonly kind: "loading" }
  | { readonly kind: "failed"; readonly error: unknown }
  | {
      readonly kind: "steps";
      readonly facts: SetupFacts;
      readonly steps: readonly SetupStep[];
      /** The first step that is done, skipped or not offered is passed over. Null when none is left. */
      readonly current: StepId | null;
    };

/** Returns the free space of the disk that holds the models folder, or null. */
export function freeBytesOf(machine: MachineProfile | undefined): number | null {
  const disk = machine?.disks.find((item) => item.folders.some((folder) => folder.role === MachineFolderModels));
  return disk === undefined ? null : disk.free_bytes;
}

/**
 * The size of the GPU memory of a machine whose GPU has memory of its own, or
 * null: shared memory, or not known.
 */
export function dedicatedGpuBytesOf(machine: MachineProfile | undefined): number | null {
  if (machine?.memory_kind !== MachineMemoryDiscrete) {
    return null;
  }
  const bytes = machine.gpu?.memory_share_bytes;
  return bytes !== undefined && bytes > 0 ? bytes : null;
}

/** Reports whether a read still waits for its answer: not answered, not failed, and offered. */
function waiting(read: { readonly data: unknown; readonly failed: boolean; readonly off?: boolean }): boolean {
  return read.data === undefined && !read.failed && read.off !== true;
}

/**
 * Works out the steps from the reads. A failed meta read with no data gives
 * the failed view: the whole page cannot tell the state. A read that is off
 * makes its step not offered. A read that failed makes its step fail. A read
 * that has not answered gives the loading view, and nothing shows.
 */
export function setupView(input: SetupInput): SetupView {
  const { meta, engines, models, folders, fleet, integrations } = input;
  if (meta.data === undefined && meta.failed) {
    return { kind: "failed", error: meta.error };
  }
  if ([meta, engines, models, folders, fleet, integrations].some((item) => waiting(item)) || meta.data === undefined) {
    return { kind: "loading" };
  }
  const features = meta.data.features;
  const engineList = engines.data?.engines ?? [];
  const working = engineList.filter((engine) => engine.state === EngineStateWorking);
  const workingIds = new Set(working.map((engine) => engine.id));
  // A draft model does not load alone: it never makes the model step done, and the load step never picks it.
  const served = withoutDrafts(models.data?.models ?? []).filter((model) => workingIds.has(model.engine));
  const instances = fleet.data?.instances ?? [];
  const newest = currentInstance(instances);
  const folderData = folders.data ?? { dir: "", extra_dirs: [] };
  const facts: SetupFacts = {
    engines: engineList,
    workingEngine: working[0] ?? null,
    folder: folderData.dir,
    folders: folderData,
    served,
    instances,
    loading: loadingInstance(instances),
    failed: newest?.state === "failed" ? newest : null,
    ready: readyInstance(instances),
    applied: integrations.data?.integrations.find((item) => item.state === IntegrationApplied) ?? null,
    freeBytes: freeBytesOf(input.machine),
    gpuBytes: dedicatedGpuBytesOf(input.machine),
    replied: input.replied,
  };

  // A step is done only from its own data. The folder step needs a folder
  // that the daemon offers: a folder that is not offered is not done, and a
  // model in another folder does not make the folder step done.
  const steps: SetupStep[] = [
    stepOf("engine", facts.workingEngine !== null, engines.off !== true, engines),
    stepOf("folder", folders.off !== true && facts.folder !== "", folders.off !== true, folders),
    stepOf("model", served.length > 0, models.off !== true, models),
    stepOf("load", facts.ready !== null, fleet.off !== true, fleet),
    stepOf("reply", facts.replied, features.includes(CHAT_FEATURE), undefined),
    stepOf("connect", facts.applied !== null, integrations.off !== true, integrations),
  ];
  const current = steps.find((step) => !step.done && step.offered && !input.skipped.includes(step.id))?.id ?? null;
  return { kind: "steps", facts, steps, current };
}

/** One step from its done state, whether its daemon offers it, and the read that it shows. */
function stepOf(id: StepId, done: boolean, offered: boolean, read: { readonly failed: boolean; readonly error?: unknown } | undefined): SetupStep {
  const failure = read?.failed === true ? { error: read.error } : undefined;
  return { id, done, offered, failure };
}

/** One catalog pick that setup offers: a variant with a download source. */
export interface CatalogPick {
  readonly family: CatalogFamily;
  readonly variant: CatalogVariant;
  readonly download: CatalogDownload;
  /**
   * The download fits the free space of the disk. Unknown space counts as a
   * fit. This is disk room only: the fit of the memory is a label, not this flag.
   */
  readonly fits: boolean;
}

/** What a mark beside a pick says. The page writes the words. */
export type PickMark = "longPrompt" | "readsDisk";

/**
 * The mark of a pick on a GPU with memory of its own, or null. A known failure
 * on such a GPU comes before a pack that is read from the disk. A pick that will
 * not fit has its label and no mark. On shared or unknown memory no pick has a
 * mark.
 */
export function markOf(pick: CatalogPick, entry: FitListEntry | undefined, dedicatedGpu: boolean): PickMark | null {
  if (!dedicatedGpu || entry?.label === FitLabelWillNotFit) {
    return null;
  }
  const failures = pick.variant.known_failures ?? [];
  if (failures.some((item) => item.code === CatalogFailureLongPrompt && item.memory_kind === MachineMemoryDiscrete)) {
    return "longPrompt";
  }
  return entry?.reason === FitReasonWeightsExceedMemory ? "readsDisk" : null;
}

/**
 * The picks in the order that setup shows them. On a GPU with memory of its
 * own, the picks with no mark come first, then the picks with a mark, then the
 * picks that will not fit. The order of the catalog stays inside each group, and
 * no pick is left out. On shared or unknown memory the picks come back as they
 * are (D1517-4).
 */
export function orderPicks(
  picks: readonly CatalogPick[],
  entryOf: (pick: CatalogPick) => FitListEntry | undefined,
  dedicatedGpu: boolean,
): readonly CatalogPick[] {
  if (!dedicatedGpu) {
    return picks;
  }
  const groupOf = (pick: CatalogPick): number => {
    const entry = entryOf(pick);
    if (entry?.label === FitLabelWillNotFit) {
      return 2;
    }
    return markOf(pick, entry, dedicatedGpu) === null ? 0 : 1;
  };
  return [0, 1, 2].flatMap((group) => picks.filter((pick) => groupOf(pick) === group));
}

/**
 * The picks in the order of the IDs that the page kept. A pick whose ID is not
 * in the list goes last, in the order it came. The page keeps the order of the
 * first answer, so a later answer changes the labels and the marks, not the
 * places (D1517-4).
 */
export function keepOrder(picks: readonly CatalogPick[], ids: readonly string[]): readonly CatalogPick[] {
  const rank = (pick: CatalogPick): number => {
    const index = ids.indexOf(pick.variant.id);
    return index === -1 ? ids.length : index;
  };
  return [...picks].sort((a, b) => rank(a) - rank(b));
}

/**
 * The picks of the first model: one for each family. A family's pick is its
 * first variant with a download source, whose engine works or is Basalt. The
 * picks keep the order of the catalog, and there are at most MAX_PICKS. A
 * pick larger than the free space is kept, with `fits` false.
 */
export function catalogPicks(catalog: Catalog | undefined, engines: readonly Engine[], freeBytes: number | null): CatalogPick[] {
  if (catalog === undefined) {
    return [];
  }
  const working = new Set(engines.filter((engine) => engine.state === EngineStateWorking).map((engine) => engine.id));
  const picks: CatalogPick[] = [];
  for (const family of catalog.families) {
    const variant = family.variants.find(
      (item) => item.download !== null && (item.engine === SETUP_ENGINE || working.has(item.engine)),
    );
    const download = variant?.download ?? null;
    if (variant === undefined || download === null) {
      continue;
    }
    picks.push({ family, variant, download, fits: freeBytes === null || download.size_bytes <= freeBytes });
  }
  return picks.slice(0, MAX_PICKS);
}

/**
 * Reports whether a pick's download is larger than the GPU memory. It is
 * false when the GPU memory is not known, so a shared or unknown memory keeps
 * its words.
 */
export function largerThanGpu(pick: CatalogPick, gpuBytes: number | null): boolean {
  return gpuBytes !== null && pick.download.size_bytes > gpuBytes;
}

/**
 * Returns the size of a GPU memory in whole GB, as the card is sold: 16 for a
 * card that reports 16,303 MiB. The driver keeps a part back, so the reported
 * size is a little below the whole number. This is the one place that rounds
 * the GPU memory, so the text and the comparison of a pick agree.
 */
export function soldGpuGb(bytes: number): number {
  return Math.round(bytes / 2 ** 30);
}

/**
 * Returns the size of a GPU memory as the card is sold: "16 GB" for a card
 * that reports 16,303 MiB. Below 1 GB it is the plain size.
 */
export function soldGpuText(t: Translate, bytes: number): string | null {
  if (bytes < 2 ** 30) {
    return sizeText(t, bytes);
  }
  return t("amount.unit", { amount: String(soldGpuGb(bytes)), unit: t("unit.gb") });
}

/** What the model step shows: the first pick that fits, and up to OTHER_PICKS others. */
export interface PickView {
  readonly primary: CatalogPick | null;
  readonly others: readonly CatalogPick[];
}

/**
 * Splits the picks into the primary one and the others. Only a pick with disk
 * room can be primary. The first rule that names a pick wins:
 *
 * 1. The held pick: the primary when the person last pressed Download. It
 *    stays primary while it has disk room, so a press never moves a row.
 * 2. The first pick with disk room whose download is listed. A running
 *    download then stays primary when the page opens again, and when a
 *    label arrives.
 * 3. The first pick with disk room whose label is not will_not_fit.
 * 4. The first pick with disk room, or none when no pick has room.
 *
 * A pick with no label counts as possible. Tight keeps its place: the picks come
 * in the order of orderPicks. The labels map holds the label of each pick by
 * variant ID. The started set holds the variant IDs with a download listed.
 */
export function pickView(
  picks: readonly CatalogPick[],
  labels: ReadonlyMap<string, string> = new Map(),
  started: ReadonlySet<string> = new Set(),
  held: string | null = null,
): PickView {
  const room = picks.filter((pick) => pick.fits);
  const primary =
    room.find((pick) => pick.variant.id === held) ??
    room.find((pick) => started.has(pick.variant.id)) ??
    room.find((pick) => labels.get(pick.variant.id) !== FitLabelWillNotFit) ??
    room[0] ??
    null;
  return { primary, others: picks.filter((pick) => pick !== primary).slice(0, OTHER_PICKS) };
}

/** A measured conversation speed, with the machine that it was measured on. */
export interface MeasuredSpeed {
  readonly device: string;
  readonly speed: CatalogSpeed;
  readonly source: CatalogProvenance;
}

/**
 * The conversation speed of a variant on a machine of the given kind of
 * memory, or null. A machine with shared or discrete memory gets the first
 * measurement of its own kind when there is one. Otherwise it gets the first
 * measurement, as a machine whose kind is not known always does.
 */
export function measuredSpeed(variant: CatalogVariant, kind?: MachineMemoryKind): MeasuredSpeed | null {
  const ofKind = kind === MachineMemoryUnified || kind === MachineMemoryDiscrete ? firstSpeed(variant, (m) => m.memory_kind === kind) : null;
  return ofKind ?? firstSpeed(variant, () => true);
}

/** The conversation speed of the first measurement that the keep function accepts, or null. */
function firstSpeed(variant: CatalogVariant, keep: (measurement: CatalogMeasurement) => boolean): MeasuredSpeed | null {
  for (const measurement of variant.measurements) {
    const speed = speedOf(measurement, CatalogWorkloadConversation);
    if (keep(measurement) && speed !== undefined && Number.isFinite(speed.tokens_per_second)) {
      return { device: measurement.device, speed, source: measurement.provenance };
    }
  }
  return null;
}

const ACTIVE: readonly string[] = [HubDownloadQueued, HubDownloadRunning, HubDownloadPaused];

/** Reports whether a download is still under way: queued, running or paused. */
export function isActiveJob(job: HubDownload): boolean {
  return ACTIVE.includes(job.state);
}

/**
 * The download of a request that the list holds: one that is still active
 * first, else one that failed, else null. The repo ID is compared without
 * regard to case, as the download list does.
 */
export function jobOf(list: HubDownloadList | undefined, request: HubDownloadRequest): HubDownload | null {
  const downloads = list?.downloads ?? [];
  const same = (job: HubDownload): boolean =>
    job.repo.toLowerCase() === request.repo.toLowerCase() &&
    job.commit === request.revision &&
    job.choice === request.choice;
  return (
    downloads.find((job) => same(job) && isActiveJob(job)) ??
    downloads.find((job) => same(job) && job.state === HubDownloadFailed) ??
    null
  );
}

/** The models that a load offers first: the ones with an active instance, in the daemon's order. */
export function loadOrder(served: readonly Model[], instances: readonly Instance[]): Model[] {
  return orderModels([...served], [...instances]);
}
