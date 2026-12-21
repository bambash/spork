// The first-run setup, worked out from the reads that the workbench already
// makes. A step is done when the data says so. The only stored choices are
// the ones that the page passes in: the skipped steps and a first reply of
// this visit. Nothing here reads the network.

import {
  CatalogWorkloadConversation,
  EngineStateWorking,
  HubDownloadFailed,
  HubDownloadPaused,
  HubDownloadQueued,
  HubDownloadRunning,
  IntegrationApplied,
  MachineFolderModels,
  type Catalog,
  type CatalogDownload,
  type CatalogFamily,
  type CatalogProvenance,
  type CatalogVariant,
  type EnginesResponse,
  type Engine,
  type FleetResponse,
  type HubDownload,
  type HubDownloadList,
  type HubDownloadRequest,
  type Instance,
  type Integration,
  type IntegrationList,
  type MachineProfile,
  type Meta,
  type Model,
  type ModelFolders,
  type ModelsResponse,
} from "../../api/types.gen";
import { speedOf } from "../discover/catalogData";
import { readyInstance, loadingInstance, currentInstance } from "../serve/fleet";
import { orderModels } from "../serve/list";

/** The steps, in the order of the path. */
export const STEP_IDS = ["engine", "folder", "model", "load", "reply", "connect"] as const;
export type StepId = (typeof STEP_IDS)[number];

/** The engine that setup offers. It is the only engine that setup installs. */
export const SETUP_ENGINE = "basalt";

/** At most this many catalog picks are offered. */
export const MAX_PICKS = 3;

/** The other picks that show in a closed disclosure. */
const OTHER_PICKS = 2;

/** The result of one read of the workbench: its data once it answers, and whether it failed. */
export interface Read<T> {
  readonly data: T | undefined;
  readonly failed: boolean;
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
  /** The steps that the person skipped in this visit. */
  readonly skipped: readonly StepId[];
  /** A first reply came in this visit. */
  readonly replied: boolean;
}

/** What the steps know: the facts of the reads, in the shape the steps use. */
export interface SetupFacts {
  readonly demo: boolean;
  readonly engines: readonly Engine[];
  /** The first engine that works, or null. */
  readonly workingEngine: Engine | null;
  readonly folder: string;
  /** The saved folders of the models: the main one and the others. */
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
  readonly replied: boolean;
}

/** One step and whether it is done. The page adds the skipped state. */
export interface SetupStep {
  readonly id: StepId;
  readonly done: boolean;
}

/** What the page shows: a read that waits, a read that failed, or the steps. */
export type SetupView =
  | { readonly kind: "loading" }
  | { readonly kind: "failed" }
  | {
      readonly kind: "steps";
      readonly facts: SetupFacts;
      readonly steps: readonly SetupStep[];
      /** The first step that is neither done nor skipped, or null when none is left. */
      readonly current: StepId | null;
    };

/** Returns the free space of the disk that holds the models folder, or null. */
export function freeBytesOf(machine: MachineProfile | undefined): number | null {
  const disk = machine?.disks.find((item) => item.folders.some((folder) => folder.role === MachineFolderModels));
  return disk === undefined ? null : disk.free_bytes;
}

/**
 * Works out the steps from the reads. A required read that failed with no
 * data gives the failed view. A required read that has not answered gives
 * the loading view, and nothing shows. The machine read is optional: its
 * absence only means that the free space is not known.
 */
export function setupView(input: SetupInput): SetupView {
  const { meta, engines, models, folders, fleet, integrations } = input;
  const required = [meta, engines, models, folders];
  if (required.some((read) => read.data === undefined && read.failed)) {
    return { kind: "failed" };
  }
  const engineData = engines.data;
  const modelData = models.data;
  const folderData = folders.data;
  const metaData = meta.data;
  if (metaData === undefined || !engineData || !modelData || !folderData) {
    return { kind: "loading" };
  }
  const fleetData = fleet.data;
  const integrationData = integrations.data;
  if ((fleetData === undefined && !fleet.failed) || (integrationData === undefined && !integrations.failed)) {
    return { kind: "loading" };
  }

  const working = engineData.engines.filter((engine) => engine.state === EngineStateWorking);
  const workingIds = new Set(working.map((engine) => engine.id));
  const served = modelData.models.filter((model) => workingIds.has(model.engine));
  const instances = fleetData?.instances ?? [];
  const newest = currentInstance(instances);
  const facts: SetupFacts = {
    demo: metaData.demo === true,
    engines: engineData.engines,
    workingEngine: working[0] ?? null,
    folder: folderData.dir,
    folders: folderData,
    served,
    instances,
    loading: loadingInstance(instances),
    failed: newest?.state === "failed" ? newest : null,
    ready: readyInstance(instances),
    applied: integrationData?.integrations.find((item) => item.state === IntegrationApplied) ?? null,
    freeBytes: freeBytesOf(input.machine),
    replied: input.replied,
  };

  // Demo mode has the pretend engine and models, so its first three steps are done.
  const done: Readonly<Record<StepId, boolean>> = {
    engine: facts.demo || facts.workingEngine !== null,
    folder: facts.demo || facts.folder !== "" || served.length > 0,
    model: facts.demo || served.length > 0,
    load: facts.ready !== null,
    reply: facts.replied,
    connect: facts.applied !== null,
  };
  const steps = STEP_IDS.map((id) => ({ id, done: done[id] }));
  const current = STEP_IDS.find((id) => !done[id] && !input.skipped.includes(id)) ?? null;
  return { kind: "steps", facts, steps, current };
}

/** One catalog pick that setup offers: a variant with a download source. */
export interface CatalogPick {
  readonly family: CatalogFamily;
  readonly variant: CatalogVariant;
  readonly download: CatalogDownload;
  /** The download fits the free space of the disk. Unknown space counts as a fit. */
  readonly fits: boolean;
}

/**
 * The picks of the first model: the variants with a download source, whose
 * engine works or is Basalt, in the order of the catalog, at most three.
 * A pick larger than the free space is kept, with `fits` false.
 */
export function catalogPicks(catalog: Catalog | undefined, engines: readonly Engine[], freeBytes: number | null): CatalogPick[] {
  if (catalog === undefined) {
    return [];
  }
  const working = new Set(engines.filter((engine) => engine.state === EngineStateWorking).map((engine) => engine.id));
  const picks: CatalogPick[] = [];
  for (const family of catalog.families) {
    for (const variant of family.variants) {
      const download = variant.download;
      if (download === null || (variant.engine !== SETUP_ENGINE && !working.has(variant.engine))) {
        continue;
      }
      picks.push({ family, variant, download, fits: freeBytes === null || download.size_bytes <= freeBytes });
    }
  }
  return picks.slice(0, MAX_PICKS);
}

/** What the model step shows: the first pick that fits, and up to two others. */
export interface PickView {
  readonly primary: CatalogPick | null;
  readonly others: readonly CatalogPick[];
}

/** Splits the picks into the primary one and the others. The primary is the first pick that fits the disk. */
export function pickView(picks: readonly CatalogPick[]): PickView {
  const primary = picks.find((pick) => pick.fits) ?? null;
  return { primary, others: picks.filter((pick) => pick !== primary).slice(0, OTHER_PICKS) };
}

/** The speed of the first measurement of a variant for a conversation, or null. */
export function measuredSpeed(variant: CatalogVariant): { readonly device: string; readonly tokens: number; readonly source: CatalogProvenance } | null {
  for (const measurement of variant.measurements) {
    const speed = speedOf(measurement, CatalogWorkloadConversation);
    if (speed !== undefined && Number.isFinite(speed.tokens_per_second)) {
      return { device: measurement.device, tokens: speed.tokens_per_second, source: measurement.provenance };
    }
  }
  return null;
}

const ACTIVE: readonly string[] = [HubDownloadQueued, HubDownloadRunning, HubDownloadPaused];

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
    downloads.find((job) => same(job) && ACTIVE.includes(job.state)) ??
    downloads.find((job) => same(job) && job.state === HubDownloadFailed) ??
    null
  );
}

/** The models that a load offers first: the ones with an active instance, in the daemon's order. */
export function loadOrder(served: readonly Model[], instances: readonly Instance[]): Model[] {
  return orderModels([...served], [...instances]);
}
