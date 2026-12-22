import { describe, expect, test } from "vitest";

import type { Engine, Instance, Integration, Meta, Model } from "../../api/types.gen";
import { ModelKindDraft } from "../../api/types.gen";
import { fakeEngine, fakeInstance, fakeIntegration, fakeMeta, fakeModel } from "../../test/fakeDaemon";
import {
  firstSteps,
  servable,
  showFirstSteps,
  type FirstStepsInput,
  type FirstStepsView,
  type Read,
  type StepState,
} from "./firstStepsData";

/** A read that has answered with the data. */
function answered<T>(data: T): Read<T> {
  return { data, failed: false };
}

/** A read that has not answered yet. */
const pending: Read<never> = { data: undefined, failed: false };

/** A read that has failed. */
const broken: Read<never> = { data: undefined, failed: true };

/** A machine with nothing set up: no engine, no model, no main folder, nothing loaded. */
function firstRun(overrides: Partial<FirstStepsInput> = {}): FirstStepsInput {
  const notDemo: Meta = { ...fakeMeta, demo: false };
  return {
    meta: answered(notDemo),
    engines: answered({ engines: [{ ...fakeEngine, state: "not_found", folder: "", program: "", version: "" } as Engine] }),
    models: answered({ models: [] as Model[] }),
    folders: answered({ dir: "", extra_dirs: [] }),
    fleet: answered({ instances: [] as Instance[] }),
    integrations: answered({ integrations: [] as Integration[], gateway_url: "", read_only: false }),
    ...overrides,
  };
}

/** The states of the steps, in order, from a steps view. */
function statesOf(view: FirstStepsView): StepState[] {
  if (view.kind !== "steps") {
    throw new Error(`expected steps, got ${view.kind}`);
  }
  return view.steps.map((step) => step.state);
}

/** The step of the given ID, from a steps view. */
function stepOf(view: FirstStepsView, id: string) {
  if (view.kind !== "steps") {
    throw new Error(`expected steps, got ${view.kind}`);
  }
  const step = view.steps.find((item) => item.id === id);
  if (!step) {
    throw new Error(`no step ${id}`);
  }
  return step;
}

const working: Engine = { ...fakeEngine, state: "working" };

describe("firstSteps", () => {
  test("with no engine, Install an engine is next and the rest wait", () => {
    const view = firstSteps(firstRun());
    expect(statesOf(view)).toEqual(["next", "later", "later", "later"]);
    expect(stepOf(view, "engine").action).toEqual({ key: "prep.engine.open", href: "/models/engines" });
    expect(stepOf(view, "model").action).toBeUndefined();
  });

  test("with an engine, no model and no main folder, Get a model points to the model folders", () => {
    const view = firstSteps(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "", extra_dirs: [] }),
      }),
    );
    expect(statesOf(view)).toEqual(["done", "next", "later", "later"]);
    expect(stepOf(view, "model").action).toEqual({ key: "action.chooseModelsFolder", href: "/models#folders" });
    expect(stepOf(view, "model").detail.key).toBe("home.start.model.noFolder");
  });

  test("with an engine, a main folder and no model, Get a model points to Discover", () => {
    const view = firstSteps(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
      }),
    );
    expect(statesOf(view)).toEqual(["done", "next", "later", "later"]);
    expect(stepOf(view, "model").action).toEqual({ key: "action.findModel", href: "/models/discover" });
    expect(stepOf(view, "model").detail.key).toBe("home.start.model.todo");
  });

  test("with a model and nothing loaded, Load a model is next", () => {
    const view = firstSteps(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [fakeModel] }),
      }),
    );
    expect(statesOf(view)).toEqual(["done", "done", "next", "later"]);
    expect(stepOf(view, "load").action).toEqual({ key: "action.openModels", href: "/models" });
  });

  test("a ready model makes Connect a client next, and an applied integration marks it done", () => {
    const base = firstRun({
      engines: answered({ engines: [working] }),
      models: answered({ models: [fakeModel] }),
      fleet: answered({ instances: [fakeInstance({ state: "ready" })] }),
    });
    const next = firstSteps(base);
    expect(statesOf(next)).toEqual(["done", "done", "done", "next"]);
    expect(stepOf(next, "connect").action).toEqual({ key: "action.openIntegrations", href: "/integrations" });

    const applied = firstSteps({
      ...base,
      integrations: answered({
        integrations: [fakeIntegration({ state: "applied" })],
        gateway_url: "http://127.0.0.1:7775",
        read_only: false,
      }),
    });
    expect(statesOf(applied)).toEqual(["done", "done", "done", "done"]);
    expect(stepOf(applied, "connect").detail).toEqual({ key: "home.start.connect.done", vars: { tool: "Claude Code" } });
  });

  test("a query that has not answered gives no steps", () => {
    expect(firstSteps(firstRun({ engines: pending })).kind).toBe("loading");
    expect(firstSteps(firstRun({ meta: pending })).kind).toBe("loading");
    expect(firstSteps(firstRun({ fleet: pending })).kind).toBe("loading");
  });

  test("a query that has failed says so, and gives no steps", () => {
    expect(firstSteps(firstRun({ folders: broken })).kind).toBe("failed");
    expect(firstSteps(firstRun({ engines: broken })).kind).toBe("failed");
    expect(firstSteps(firstRun({ models: broken })).kind).toBe("failed");
    expect(firstSteps(firstRun({ meta: broken })).kind).toBe("failed");
  });

  test("demo mode gives no steps", () => {
    expect(firstSteps(firstRun({ meta: answered({ ...fakeMeta, demo: true }) })).kind).toBe("hidden");
  });

  test("the list shows only while the engine or the model step is not done", () => {
    const noEngine = firstSteps(firstRun());
    expect(noEngine.kind === "steps" && showFirstSteps(noEngine.steps)).toBe(true);

    const noModel = firstSteps(firstRun({ engines: answered({ engines: [working] }) }));
    expect(noModel.kind === "steps" && showFirstSteps(noModel.steps)).toBe(true);

    const withModelNotLoaded = firstSteps(
      firstRun({ engines: answered({ engines: [working] }), models: answered({ models: [fakeModel] }) }),
    );
    expect(withModelNotLoaded.kind === "steps" && showFirstSteps(withModelNotLoaded.steps)).toBe(false);
  });

  test("an engine that does not work counts as no engine", () => {
    const failed: Engine = { ...fakeEngine, state: "failed" };
    const view = firstSteps(firstRun({ engines: answered({ engines: [failed] }) }));
    expect(stepOf(view, "engine").state).toBe("next");
  });

  test("servable is true only when an engine and a model are there", () => {
    expect(servable(firstSteps(firstRun()))).toBe(false);
    const ready = firstSteps(
      firstRun({
        engines: answered({ engines: [working] }),
        models: answered({ models: [fakeModel] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
      }),
    );
    expect(servable(ready)).toBe(true);
    expect(servable({ kind: "loading" })).toBe(false);
  });

  test("the step of a loaded model names the model", () => {
    const view = firstSteps(
      firstRun({
        engines: answered({ engines: [working] }),
        models: answered({ models: [fakeModel] }),
        fleet: answered({ instances: [fakeInstance({ state: "ready" })] }),
      }),
    );
    expect(stepOf(view, "load").detail).toEqual({ key: "home.start.load.done", vars: { model: "Demo Chat 1B" } });
  });
test("a read that has data uses its data, even when a refetch failed", () => {
    const view = firstSteps(
      firstRun({
        engines: { data: { engines: [working] }, failed: true },
        models: { data: { models: [fakeModel] }, failed: true },
        folders: { data: { dir: "/models/main", extra_dirs: [] }, failed: true },
        fleet: { data: { instances: [] }, failed: true },
      }),
    );
    expect(view.kind).toBe("steps");
    expect(statesOf(view)).toEqual(["done", "done", "next", "later"]);
  });

  test("only the meta, the engines, the models and the folders can give the failed view", () => {
    expect(firstSteps(firstRun({ fleet: broken })).kind).toBe("steps");
    expect(firstSteps(firstRun({ integrations: broken })).kind).toBe("steps");
  });

  test("a failed fleet read leaves Load a model as plain to do text, with no action and no done mark", () => {
    const view = firstSteps(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [fakeModel] }),
        fleet: broken,
      }),
    );
    expect(statesOf(view)).toEqual(["done", "done", "later", "next"]);
    expect(stepOf(view, "load").action).toBeUndefined();
    expect(stepOf(view, "load").detail).toEqual({ key: "home.start.load.todo" });
  });

  test("a failed integrations read leaves Connect a client as plain to do text, and the first step stays next", () => {
    const view = firstSteps(firstRun({ integrations: broken }));
    expect(statesOf(view)).toEqual(["next", "later", "later", "later"]);
    expect(stepOf(view, "connect").action).toBeUndefined();
    expect(stepOf(view, "connect").detail).toEqual({ key: "home.start.connect.todo" });
  });

  test("a set-up machine shows no list, whatever the fleet and the integrations return", () => {
    const setUp = {
      engines: answered({ engines: [working] }),
      models: answered({ models: [fakeModel] }),
      folders: answered({ dir: "/models/main", extra_dirs: [] }),
    };
    for (const fleet of [broken, answered({ instances: [] })]) {
      for (const integrations of [broken, answered({ integrations: [], gateway_url: "", read_only: false })]) {
        const view = firstSteps(firstRun({ ...setUp, fleet, integrations }));
        expect(view.kind === "steps" && showFirstSteps(view.steps)).toBe(false);
      }
    }
  });

  test("models that no working engine serves do not count, and the step names the engine", () => {
    const view = firstSteps(
      firstRun({
        engines: answered({ engines: [working, { ...fakeEngine, id: "basalt", name: "Basalt", state: "working" }] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [{ ...fakeModel, engine: "llamacpp" }] }),
      }),
    );
    expect(statesOf(view)).toEqual(["done", "next", "later", "later"]);
    expect(stepOf(view, "model").detail).toEqual({ key: "home.start.model.noEngine", vars: { engine: "llamacpp" } });
    expect(stepOf(view, "model").action).toEqual({ key: "prep.engine.open", href: "/models/engines" });
  });

  test("a library of only draft models has no model to serve", () => {
    const draft: Model = { ...fakeModel, id: "gguf-kestrel-draft-0b5-2b3c4d5e", name: "Kestrel Draft 0.5B", demo: false, kind: ModelKindDraft };
    const view = firstSteps(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [draft, { ...draft, id: "gguf-kestrel-draft-other", engine: "vllm" }] }),
      }),
    );
    expect(statesOf(view)).toEqual(["done", "next", "later", "later"]);
    expect(stepOf(view, "model").detail).toEqual({ key: "home.start.model.todo" });
    expect(servable(view)).toBe(false);
  });

  test("a model that a working engine serves counts, and the other models do not add to the count", () => {
    const view = firstSteps(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [fakeModel, { ...fakeModel, id: "other", engine: "llamacpp" }] }),
      }),
    );
    expect(stepOf(view, "model")).toMatchObject({ state: "done", detail: { key: "home.start.model.done", vars: { count: 1 } } });
  });

  test("an engine that is installed and does not run has its own line", () => {
    const view = firstSteps(firstRun({ engines: answered({ engines: [{ ...fakeEngine, state: "failed" }] }) }));
    expect(stepOf(view, "engine")).toMatchObject({
      state: "next",
      detail: { key: "home.start.engine.broken", vars: { engine: "Fake engine" } },
      action: { key: "prep.engine.open", href: "/models/engines" },
    });
  });
});
