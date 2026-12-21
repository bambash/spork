import { describe, expect, test } from "vitest";

import type { Catalog, CatalogVariant, Engine, Integration, Instance, Model } from "../../api/types.gen";
import { fakeCatalog, fakeEngine, fakeIntegration, fakeInstance, fakeMachine, fakeMeta, fakeModel } from "../../test/fakeDaemon";
import {
  catalogPicks,
  freeBytesOf,
  pickView,
  setupView,
  type Read,
  type SetupInput,
  type SetupView,
  type StepId,
} from "./setupData";

function answered<T>(data: T): Read<T> {
  return { data, failed: false };
}

const notRead = { data: undefined, failed: false };

/** A machine with no engine and no model: the first run. Invented values. */
function firstRun(overrides: Partial<SetupInput> = {}): SetupInput {
  return {
    meta: answered({ ...fakeMeta, demo: false, features: [...fakeMeta.features, "chat"] }),
    engines: answered({ engines: [{ ...fakeEngine, id: "basalt", name: "Basalt", state: "not_found" }] }),
    models: answered({ models: [] }),
    folders: answered({ dir: "", extra_dirs: [] }),
    fleet: answered({ instances: [] }),
    integrations: answered({ integrations: [], gateway_url: "", read_only: false }),
    machine: fakeMachine,
    skipped: [],
    replied: false,
    ...overrides,
  };
}

/** The steps of a view, which must be a view with steps. */
function steps(view: SetupView) {
  if (view.kind !== "steps") {
    throw new Error(`expected steps, got ${view.kind}`);
  }
  return view;
}

/** The first step's state, read from the view: done, or the current one, or neither. */
function stateOf(view: SetupView, id: StepId): "done" | "current" | "other" {
  const shown = steps(view);
  if (shown.steps.find((step) => step.id === id)?.done) {
    return "done";
  }
  return shown.current === id ? "current" : "other";
}

const working: Engine = { ...fakeEngine, id: "basalt", name: "Basalt", state: "working" };
const servedModel: Model = { ...fakeModel, id: "heron", name: "Heron 7B", engine: "basalt" };
const ready: Instance = fakeInstance({ state: "ready", model: "heron", model_name: "Heron 7B", served_name: "heron" });

describe("setupView", () => {
  test("with no engine, the engine step is current and the rest wait", () => {
    const view = setupView(firstRun());
    expect(stateOf(view, "engine")).toBe("current");
    for (const id of ["folder", "model", "load", "reply", "connect"] as const) {
      expect(stateOf(view, id), id).toBe("other");
    }
  });

  test("a working engine makes the folder step current", () => {
    const view = setupView(firstRun({ engines: answered({ engines: [working] }) }));
    expect(stateOf(view, "engine")).toBe("done");
    expect(stateOf(view, "folder")).toBe("current");
  });

  test("a set main folder counts the folder step as done", () => {
    const engines = answered({ engines: [working] });
    expect(stateOf(setupView(firstRun({ engines, folders: answered({ dir: "/models/main", extra_dirs: [] }) })), "folder")).toBe("done");
  });

  test("a model that a working engine serves does not make the folder step done, and the step is to do", () => {
    const view = setupView(firstRun({ engines: answered({ engines: [working] }), models: answered({ models: [servedModel] }) }));
    expect(stateOf(view, "folder")).toBe("current");
  });

  test("a folder step that the daemon does not offer is not done, even with a model served", () => {
    const view = steps(
      setupView(
        firstRun({
          engines: answered({ engines: [working] }),
          folders: { data: undefined, failed: false, off: true },
          models: answered({ models: [servedModel] }),
        }),
      ),
    );
    const folder = view.steps.find((step) => step.id === "folder");
    expect(folder?.done).toBe(false);
    expect(folder?.offered).toBe(false);
    expect(view.current).toBe("load");
  });

  test("a model that no working engine serves does not count", () => {
    const view = setupView(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [{ ...servedModel, engine: "vllm" }] }),
      }),
    );
    expect(stateOf(view, "model")).toBe("current");
  });

  test("a served model makes the load step current", () => {
    const view = setupView(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [servedModel] }),
      }),
    );
    expect(stateOf(view, "model")).toBe("done");
    expect(stateOf(view, "load")).toBe("current");
  });

  test("a ready instance makes the reply step current", () => {
    const view = setupView(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [servedModel] }),
        fleet: answered({ instances: [ready] }),
      }),
    );
    expect(stateOf(view, "load")).toBe("done");
    expect(stateOf(view, "reply")).toBe("current");
  });

  test("an applied integration marks the connect step done", () => {
    const applied: Integration = fakeIntegration({ state: "applied" });
    const view = setupView(firstRun({ integrations: answered({ integrations: [applied], gateway_url: "", read_only: false }) }));
    expect(stateOf(view, "connect")).toBe("done");
  });

  test("a step skipped in this visit makes the next one current", () => {
    const view = setupView(firstRun({ engines: answered({ engines: [working] }), skipped: ["folder"] }));
    expect(stateOf(view, "folder")).toBe("other");
    expect(stateOf(view, "model")).toBe("current");
  });

  test("a first reply in this visit marks the reply step done", () => {
    const view = setupView(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [servedModel] }),
        fleet: answered({ instances: [ready] }),
        replied: true,
      }),
    );
    expect(stateOf(view, "reply")).toBe("done");
    expect(stateOf(view, "connect")).toBe("current");
  });

  test("a failed meta read fails the page, and a pending read gives nothing", () => {
    expect(setupView(firstRun({ meta: { data: undefined, failed: true } })).kind).toBe("failed");
    expect(setupView(firstRun({ models: notRead })).kind).toBe("loading");
    expect(setupView(firstRun({ fleet: notRead })).kind).toBe("loading");
  });

  test("a failed read that is offered fails its own step, and the step stays current", () => {
    const view = steps(
      setupView(
        firstRun({
          engines: answered({ engines: [working] }),
          folders: answered({ dir: "/models/main", extra_dirs: [] }),
          models: { data: undefined, failed: true, error: new Error("x") },
        }),
      ),
    );
    expect(view.steps.find((step) => step.id === "model")?.failure).toBeDefined();
    expect(view.current).toBe("model");
  });

  test("a read the daemon does not offer is not a failure: its step is not offered and not current", () => {
    const view = steps(setupView(firstRun({ folders: { data: undefined, failed: false, off: true } })));
    const folder = view.steps.find((step) => step.id === "folder");
    expect(folder?.offered).toBe(false);
    expect(folder?.failure).toBeUndefined();
    expect(view.current).toBe("engine");
  });

  test("a step whose daemon does not offer it is passed over for the next one", () => {
    const view = steps(
      setupView(
        firstRun({
          engines: answered({ engines: [working] }),
          folders: { data: undefined, failed: false, off: true },
          models: answered({ models: [servedModel] }),
        }),
      ),
    );
    expect(view.current).toBe("load");
  });

  test("a failed fleet read does not stop the steps before the load step", () => {
    const view = setupView(firstRun({ fleet: { data: undefined, failed: true } }));
    expect(steps(view).current).toBe("engine");
  });

  test("in demo mode the engine and model steps are done, the folder step is not offered, and the load step is current", () => {
    const view = setupView(
      firstRun({
        meta: answered({ ...fakeMeta, demo: true }),
        engines: answered({ engines: [fakeEngine] }),
        models: answered({ models: [fakeModel] }),
        folders: { data: undefined, failed: false, off: true },
      }),
    );
    expect(stateOf(view, "engine")).toBe("done");
    expect(stateOf(view, "model")).toBe("done");
    expect(steps(view).steps.find((step) => step.id === "folder")?.offered).toBe(false);
    expect(stateOf(view, "load")).toBe("current");
  });
});

describe("the free space of the models disk", () => {
  test("is the free space of the disk that holds the models folder, or null", () => {
    expect(freeBytesOf(fakeMachine)).toBe(812_000_000_000);
    expect(freeBytesOf(undefined)).toBeNull();
    expect(freeBytesOf({ ...fakeMachine, disks: [] })).toBeNull();
  });
});

/** A variant of the fake catalog with the given engine and download size, or no download. Invented values. */
function variant(id: string, engine: string, size: number | null): CatalogVariant {
  const base = fakeCatalog.families[0]?.variants[0];
  if (base === undefined) {
    throw new Error("the fake catalog has no variant");
  }
  return {
    ...base,
    id,
    engine,
    download: size === null ? null : { ...(base.download ?? { repo: "", revision: "", choice: "", provenance: base.engine_provenance, size_bytes: 0 }), size_bytes: size },
  };
}

/** A catalog with one family of the given variants. */
function catalogOf(...variants: CatalogVariant[]): Catalog {
  return { ...fakeCatalog, families: [{ ...(fakeCatalog.families[0] ?? { id: "", name: "", good_at: "", good_at_provenance: null, variants: [] }), variants }] };
}

describe("catalogPicks", () => {
  test("keeps at most three variants with a download, of a working engine or Basalt, in catalog order", () => {
    const catalog = catalogOf(
      variant("a", "basalt", 1),
      variant("b", "vllm", 2),
      variant("c", "llamacpp", 3),
      variant("d", "basalt", null),
      variant("e", "basalt", 5),
      variant("f", "llamacpp", 6),
    );
    const engines = [working, { ...fakeEngine, id: "llamacpp", state: "working" }];
    const picks = catalogPicks(catalog, engines, null);
    expect(picks.map((pick) => pick.variant.id)).toEqual(["a", "c", "e"]);
  });

  test("leaves out an engine that does not work and is not Basalt", () => {
    const catalog = catalogOf(variant("a", "vllm", 2));
    expect(catalogPicks(catalog, [working], null)).toEqual([]);
  });

  test("marks a variant larger than the free space, and the next one becomes primary", () => {
    const catalog = catalogOf(variant("big", "basalt", 900), variant("small", "basalt", 100));
    const picks = catalogPicks(catalog, [working], 500);
    expect(picks.map((pick) => pick.fits)).toEqual([false, true]);
    const view = pickView(picks);
    expect(view.primary?.variant.id).toBe("small");
    expect(view.others.map((pick) => pick.variant.id)).toEqual(["big"]);
  });

  test("with no variant with a download gives the Discover fallback", () => {
    const picks = catalogPicks(catalogOf(variant("none", "basalt", null)), [working], 500);
    expect(picks).toEqual([]);
    expect(pickView(picks).primary).toBeNull();
  });

  test("with no catalog gives no pick", () => {
    expect(catalogPicks(undefined, [working], null)).toEqual([]);
  });
});
