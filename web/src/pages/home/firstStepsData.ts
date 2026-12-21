// The first steps on Home, worked out from the data that the workbench
// already reads. Nothing is stored: a step is done when the data says so,
// and the list leaves by itself once the engine and a model are there.

import {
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
import { readyInstance } from "../serve/fleet";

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
 * What Home shows of the steps. `loading` shows nothing until every read
 * answers. `failed` says so plainly. `hidden` is demo mode, which has the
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

/** Works out the steps from the reads. */
export function firstSteps(input: FirstStepsInput): FirstStepsView {
  if (input.meta.data?.demo === true) {
    return hidden;
  }
  const { meta, engines, models, folders, fleet, integrations } = input;
  if (meta.failed || engines.failed || models.failed || folders.failed || fleet.failed || integrations.failed) {
    return failed;
  }
  const metaData = meta.data;
  const engineData = engines.data;
  const modelData = models.data;
  const folderData = folders.data;
  const fleetData = fleet.data;
  const integrationData = integrations.data;
  if (!metaData || !engineData || !modelData || !folderData || !fleetData || !integrationData) {
    return loading;
  }

  const working = engineData.engines.find((engine) => engine.state === EngineStateWorking) ?? null;
  const hasModel = modelData.models.length > 0;
  const hasFolder = folderData.dir !== "";
  const ready = readyInstance(fleetData.instances);
  const applied = integrationData.integrations.find((integration) => integration.state === IntegrationApplied) ?? null;

  // Each step: whether it is done, what it says when done, what it says while
  // not done, and the action that the next step shows.
  const facts: readonly {
    readonly id: StepId;
    readonly title: StringKey;
    readonly done: boolean;
    readonly doneText: StepText;
    readonly todoText: StepText;
    readonly action: StepAction;
  }[] = [
    {
      id: "engine",
      title: "home.start.engine",
      done: working !== null,
      doneText: { key: "home.start.engine.done", vars: { engine: working?.name ?? "" } },
      todoText: { key: "home.start.engine.todo" },
      action: { key: "action.openEngines", href: "/engines" },
    },
    {
      id: "model",
      title: "home.start.model",
      done: hasModel,
      doneText: { key: "home.start.model.done", vars: { count: modelData.models.length } },
      todoText: { key: hasFolder ? "home.start.model.todo" : "home.start.model.noFolder" },
      action: hasFolder
        ? { key: "action.findModel", href: "/discover" }
        : { key: "action.chooseModelsFolder", href: "/models#folders" },
    },
    {
      id: "load",
      title: "home.start.load",
      done: ready !== null,
      doneText: { key: "home.start.load.done", vars: { model: ready?.model_name ?? "" } },
      todoText: { key: "home.start.load.todo" },
      action: { key: "action.openServe", href: "/serve" },
    },
    {
      id: "connect",
      title: "home.start.connect",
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
    if (!nextFound) {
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

/** Reports whether an engine and a model are there, so Serve can load a model. */
export function servable(view: FirstStepsView): boolean {
  if (view.kind !== "steps") {
    return false;
  }
  return view.steps
    .filter((step) => step.id === "engine" || step.id === "model")
    .every((step) => step.state === "done");
}
