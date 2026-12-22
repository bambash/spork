// The first steps on Home, worked out from the data that the workbench
// already reads. Nothing is stored: a step is done when the data says so,
// and the list leaves by itself once an engine works and a model it serves
// is there.

import {
  EngineStateFailed,
  EngineStateWorking,
  IntegrationApplied,
  type EnginesResponse,
  type FleetResponse,
  type IntegrationList,
  type Meta,
  type ModelFolders,
  type ModelsResponse,
} from "../../api/types.gen";
import type { StringKey, StringVars } from "../../strings";
import { readyInstance, withoutDrafts } from "../serve/fleet";

/** The four steps, in the order of the path. */
export type StepId = "engine" | "model" | "load" | "connect";

/** Where a step stands: done, the one next step, or a step later on. */
export type StepState = "done" | "next" | "later";

/** A sentence of a step, with the values of its marks. */
export interface StepText {
  readonly key: StringKey;
  readonly vars?: StringVars;
}

/** The one action of a step, a link inside the workbench. */
export interface StepAction {
  readonly key: StringKey;
  readonly href: string;
}

/** One step of the list. */
export interface FirstStep {
  readonly id: StepId;
  readonly state: StepState;
  readonly title: StringKey;
  readonly detail: StepText;
  /** Set only on the next step, so the list has one action. */
  readonly action?: StepAction;
}

/** The result of one read of the workbench: its data once it answers, and whether it failed. */
export interface Read<T> {
  readonly data: T | undefined;
  readonly failed: boolean;
}

/** Every read that the steps need. */
export interface FirstStepsInput {
  readonly meta: Read<Meta>;
  readonly engines: Read<EnginesResponse>;
  readonly models: Read<ModelsResponse>;
  readonly folders: Read<ModelFolders>;
  readonly fleet: Read<FleetResponse>;
  readonly integrations: Read<IntegrationList>;
}

/**
 * What Home shows of the steps. `loading` shows nothing until the reads
 * answer. `failed` says so plainly. `hidden` is demo mode, which has the
 * pretend engine and the pretend models.
 */
export type FirstStepsView =
  | { readonly kind: "loading" }
  | { readonly kind: "hidden" }
  | { readonly kind: "failed" }
  | { readonly kind: "steps"; readonly steps: readonly FirstStep[] };

const loading: FirstStepsView = { kind: "loading" };
const hidden: FirstStepsView = { kind: "hidden" };
const failed: FirstStepsView = { kind: "failed" };

/**
 * Works out the steps from the reads. A read that has data uses its data,
 * even when a later refetch failed. A read that failed with no data stops
 * the list only for the engines, the models, the folders and the meta. The
 * fleet and the integrations feed steps 3 and 4 alone: when one of them has
 * failed, its step is plain text with no action and no done mark.
 */
export function firstSteps(input: FirstStepsInput): FirstStepsView {
  const { meta, engines, models, folders, fleet, integrations } = input;
  if (meta.data?.demo === true) {
    return hidden;
  }
  const required = [meta, engines, models, folders];
  if (required.some((read) => read.data === undefined && read.failed)) {
    return failed;
  }
  const engineData = engines.data;
  const modelData = models.data;
  const folderData = folders.data;
  if (meta.data === undefined || !engineData || !modelData || !folderData) {
    return loading;
  }
  const fleetData = fleet.data;
  const integrationData = integrations.data;
  // A read that has not answered yet, and has not failed, shows nothing.
  if ((fleetData === undefined && !fleet.failed) || (integrationData === undefined && !integrations.failed)) {
    return loading;
  }

  const working = engineData.engines.filter((engine) => engine.state === EngineStateWorking);
  const workingIds = new Set(working.map((engine) => engine.id));
  const workingEngine = working[0] ?? null;
  const broken = engineData.engines.find((engine) => engine.state === EngineStateFailed) ?? null;
  // A model counts only when a working engine serves it. A draft model does
  // not load alone, so it never counts, and it never asks for an engine.
  const loadable = withoutDrafts(modelData.models);
  const served = loadable.filter((model) => workingIds.has(model.engine));
  const unserved = loadable.filter((model) => !workingIds.has(model.engine));
  const neededEngine = unserved[0];
  const neededName = neededEngine
    ? (engineData.engines.find((engine) => engine.id === neededEngine.engine)?.name ?? neededEngine.engine)
    : "";
  const hasFolder = folderData.dir !== "";
  const ready = fleetData === undefined ? null : readyInstance(fleetData.instances);
  const applied =
    integrationData === undefined
      ? null
      : (integrationData.integrations.find((integration) => integration.state === IntegrationApplied) ?? null);

  // Each step: whether it is done, whether its data is known, what it says
  // when done and when not, and the action that the next step shows.
  const facts: readonly {
    readonly id: StepId;
    readonly title: StringKey;
    readonly known: boolean;
    readonly done: boolean;
    readonly doneText: StepText;
    readonly todoText: StepText;
    readonly action: StepAction;
  }[] = [
    {
      id: "engine",
      title: "home.start.engine",
      known: true,
      done: workingEngine !== null,
      doneText: { key: "home.start.engine.done", vars: { engine: workingEngine?.name ?? "" } },
      todoText: broken
        ? { key: "home.start.engine.broken", vars: { engine: broken.name } }
        : { key: "home.start.engine.todo" },
      action: { key: "prep.engine.open", href: "/models/engines" },
    },
    {
      id: "model",
      title: "home.start.model",
      known: true,
      done: served.length > 0,
      doneText: { key: "home.start.model.done", vars: { count: served.length } },
      todoText:
        unserved.length > 0
          ? { key: "home.start.model.noEngine", vars: { engine: neededName } }
          : { key: hasFolder ? "home.start.model.todo" : "home.start.model.noFolder" },
      action:
        unserved.length > 0
          ? { key: "prep.engine.open", href: "/models/engines" }
          : hasFolder
            ? { key: "action.findModel", href: "/models/discover" }
            : { key: "action.chooseModelsFolder", href: "/models#folders" },
    },
    {
      id: "load",
      title: "home.start.load",
      known: fleetData !== undefined,
      done: ready !== null,
      doneText: { key: "home.start.load.done", vars: { model: ready?.model_name ?? "" } },
      todoText: { key: "home.start.load.todo" },
      action: { key: "action.openModels", href: "/models" },
    },
    {
      id: "connect",
      title: "home.start.connect",
      known: integrationData !== undefined,
      done: applied !== null,
      doneText: { key: "home.start.connect.done", vars: { tool: applied?.title ?? "" } },
      todoText: { key: "home.start.connect.todo" },
      action: { key: "action.openIntegrations", href: "/integrations" },
    },
  ];

  let nextFound = false;
  const steps = facts.map((fact): FirstStep => {
    if (fact.done) {
      return { id: fact.id, state: "done", title: fact.title, detail: fact.doneText };
    }
    if (fact.known && !nextFound) {
      nextFound = true;
      return { id: fact.id, state: "next", title: fact.title, detail: fact.todoText, action: fact.action };
    }
    return { id: fact.id, state: "later", title: fact.title, detail: fact.todoText };
  });
  return { kind: "steps", steps };
}

/** Reports whether the list shows: while the engine step or the model step is not done. */
export function showFirstSteps(steps: readonly FirstStep[]): boolean {
  return steps.some((step) => (step.id === "engine" || step.id === "model") && step.state !== "done");
}

/** Reports whether the checklist shows at all, with its list or its failure notice. */
export function checklistShows(view: FirstStepsView): boolean {
  if (view.kind === "failed") {
    return true;
  }
  return view.kind === "steps" && showFirstSteps(view.steps);
}

/** Reports whether an engine and a model it serves are there, so Serve can load a model. */
export function servable(view: FirstStepsView): boolean {
  if (view.kind !== "steps") {
    return false;
  }
  return view.steps
    .filter((step) => step.id === "engine" || step.id === "model")
    .every((step) => step.state === "done");
}
