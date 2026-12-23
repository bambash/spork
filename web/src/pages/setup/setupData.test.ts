import { describe, expect, test } from "vitest";

import type {
  Catalog,
  CatalogFamily,
  CatalogKnownFailure,
  CatalogMeasurement,
  CatalogVariant,
  Engine,
  FitListEntry,
  FitReason,
  Integration,
  Instance,
  MachineMemoryKind,
  MachineProfile,
  Model,
} from "../../api/types.gen";
import {
  CatalogFailureLongPrompt,
  FitLabelTight,
  FitLabelWillNotFit,
  FitReasonWeightsExceedMemory,
  MachineMemoryDiscrete,
  MachineMemoryUnified,
  ModelKindDraft,
} from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { fakeCatalog, fakeEngine, fakeIntegration, fakeInstance, fakeMachine, fakeMeta, fakeModel } from "../../test/fakeDaemon";
import {
  catalogPicks,
  dedicatedGpuBytesOf,
  freeBytesOf,
  largerThanGpu,
  loadOrder,
  keepOrder,
  markOf,
  measuredSpeed,
  orderPicks,
  pickView,
  setupView,
  soldGpuText,
  type CatalogPick,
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

  const draftModel: Model = { ...servedModel, id: "kestrel-draft", name: "Kestrel Draft 0.5B", kind: ModelKindDraft };

  test("a draft model does not make the model step done", () => {
    const view = setupView(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [draftModel] }),
      }),
    );
    expect(stateOf(view, "model")).toBe("current");
    expect(steps(view).facts.served).toEqual([]);
  });

  test("the load step never offers a draft model, also when the draft is listed first", () => {
    const view = setupView(
      firstRun({
        engines: answered({ engines: [working] }),
        folders: answered({ dir: "/models/main", extra_dirs: [] }),
        models: answered({ models: [draftModel, servedModel] }),
      }),
    );
    expect(steps(view).facts.served.map((model) => model.id)).toEqual(["heron"]);
    expect(loadOrder(steps(view).facts.served, [])[0]?.id).toBe("heron");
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

/** A family of the fake catalog with the given variants. Invented values. */
function familyOf(id: string, ...variants: CatalogVariant[]): CatalogFamily {
  const base = fakeCatalog.families[0];
  if (base === undefined) {
    throw new Error("the fake catalog has no family");
  }
  return { ...base, id, name: id, variants };
}

describe("catalogPicks", () => {
  const llamacpp: Engine = { ...fakeEngine, id: "llamacpp", state: "working" };

  test("keeps one pick for each family, at most four, in catalog order", () => {
    const catalog: Catalog = {
      ...fakeCatalog,
      families: [
        familyOf("f1", variant("a", "basalt", 1), variant("a2", "basalt", 2)),
        familyOf("f2", variant("b", "basalt", 3)),
        familyOf("f3", variant("c", "llamacpp", 4)),
        familyOf("f4", variant("d", "basalt", 5)),
        familyOf("f5", variant("e", "basalt", 6)),
      ],
    };
    const picks = catalogPicks(catalog, [working, llamacpp], null);
    expect(picks.map((pick) => pick.variant.id)).toEqual(["a", "b", "c", "d"]);
    expect(picks.map((pick) => pick.family.id)).toEqual(["f1", "f2", "f3", "f4"]);
  });

  test("takes the first variant of a family that has a source and a working engine", () => {
    const catalog: Catalog = {
      ...fakeCatalog,
      families: [familyOf("f1", variant("no-source", "basalt", null), variant("vllm", "vllm", 2), variant("pick", "basalt", 3))],
    };
    expect(catalogPicks(catalog, [working], null).map((pick) => pick.variant.id)).toEqual(["pick"]);
  });

  test("a family with no source gives no pick", () => {
    const catalog: Catalog = {
      ...fakeCatalog,
      families: [familyOf("none", variant("a", "basalt", null)), familyOf("off", variant("b", "vllm", 2)), familyOf("on", variant("c", "basalt", 3))],
    };
    expect(catalogPicks(catalog, [working], null).map((pick) => pick.family.id)).toEqual(["on"]);
  });

  test("marks a pick larger than the free space, and the first pick that fits becomes primary", () => {
    const catalog: Catalog = {
      ...fakeCatalog,
      families: [familyOf("big", variant("big", "basalt", 900)), familyOf("small", variant("small", "basalt", 100)), familyOf("mid", variant("mid", "basalt", 200)), familyOf("last", variant("last", "basalt", 300))],
    };
    const picks = catalogPicks(catalog, [working], 500);
    expect(picks.map((pick) => pick.fits)).toEqual([false, true, true, true]);
    const view = pickView(picks);
    expect(view.primary?.variant.id).toBe("small");
    expect(view.others.map((pick) => pick.variant.id)).toEqual(["big", "mid", "last"]);
  });

  test("gives the primary pick and three others when four families offer a download", () => {
    const catalog: Catalog = {
      ...fakeCatalog,
      families: [familyOf("a", variant("a", "basalt", 1)), familyOf("b", variant("b", "basalt", 2)), familyOf("c", variant("c", "basalt", 3)), familyOf("d", variant("d", "basalt", 4))],
    };
    const view = pickView(catalogPicks(catalog, [working], null));
    expect(view.primary?.variant.id).toBe("a");
    expect(view.others.map((pick) => pick.variant.id)).toEqual(["b", "c", "d"]);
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

describe("pickView with fit labels", () => {
  const picksOf = (...sizes: [string, number][]) =>
    catalogPicks(
      { ...fakeCatalog, families: sizes.map(([id, size]) => familyOf(id, variant(id, "basalt", size))) },
      [working],
      500,
    );
  const labelsOf = (entries: Record<string, string>) => new Map(Object.entries(entries));

  test("a pick that will not fit loses its place to the next one", () => {
    const view = pickView(picksOf(["a", 100], ["b", 200]), labelsOf({ a: "will_not_fit", b: "fits" }));
    expect(view.primary?.variant.id).toBe("b");
    expect(view.others.map((pick) => pick.variant.id)).toEqual(["a"]);
  });

  test("a tight pick keeps its place", () => {
    const view = pickView(picksOf(["a", 100], ["b", 200]), labelsOf({ a: "tight", b: "fits" }));
    expect(view.primary?.variant.id).toBe("a");
  });

  test("a pick with no label keeps its place", () => {
    const view = pickView(picksOf(["a", 100], ["b", 200]), labelsOf({ b: "will_not_fit" }));
    expect(view.primary?.variant.id).toBe("a");
  });

  test("when every pick will not fit, the first pick with disk room is primary", () => {
    const view = pickView(picksOf(["a", 100], ["b", 200]), labelsOf({ a: "will_not_fit", b: "will_not_fit" }));
    expect(view.primary?.variant.id).toBe("a");
    expect(view.others.map((pick) => pick.variant.id)).toEqual(["b"]);
  });

  test("a pick with no disk room is never primary", () => {
    const view = pickView(picksOf(["a", 900], ["b", 100]), labelsOf({ b: "will_not_fit" }));
    expect(view.primary?.variant.id).toBe("b");
  });

  test("a started first pick keeps its place, even when it will not fit", () => {
    const view = pickView(picksOf(["a", 100], ["b", 200]), labelsOf({ a: "will_not_fit", b: "fits" }), new Set(["a"]));
    expect(view.primary?.variant.id).toBe("a");
  });

  test("a started second pick takes the first place before any label arrives", () => {
    const view = pickView(picksOf(["a", 100], ["b", 200]), new Map(), new Set(["b"]));
    expect(view.primary?.variant.id).toBe("b");
    expect(view.others.map((pick) => pick.variant.id)).toEqual(["a"]);
  });

  test("a held pick keeps the first place when the labels change", () => {
    const view = pickView(picksOf(["a", 100], ["b", 200]), labelsOf({ a: "fits", b: "fits" }), new Set(), "b");
    expect(view.primary?.variant.id).toBe("b");
  });

  test("a held pick with no disk room gives its place up", () => {
    const view = pickView(picksOf(["a", 100], ["b", 900]), new Map(), new Set(), "b");
    expect(view.primary?.variant.id).toBe("a");
  });
});

/** A machine whose GPU has memory of its own, with the given memory. Invented values. */
function discreteMachine(memoryBytes: number): MachineProfile {
  return {
    ...fakeMachine,
    memory_kind: MachineMemoryDiscrete,
    gpu: { index: 0, name: "Example GPU", driver_version: "600.01", memory_share_bytes: memoryBytes },
  };
}

/** The catalog pick of one download size, with the free space of the disk not known. Invented values. */
function pickOf(size: number): CatalogPick {
  const pick = catalogPicks({ ...fakeCatalog, families: [familyOf("a", variant("a", "basalt", size))] }, [working], null)[0];
  if (pick === undefined) {
    throw new Error("the catalog gives no pick");
  }
  return pick;
}

/** 16 GB of GPU memory, as the profile reports it: 16,303 MiB. */
const GPU_16GB = 17_094_934_528;

describe("dedicatedGpuBytesOf", () => {
  test("gives the memory of a GPU with memory of its own", () => {
    expect(dedicatedGpuBytesOf(discreteMachine(GPU_16GB))).toBe(GPU_16GB);
  });

  test("gives null for shared memory, unknown memory, a missing GPU, no machine and 0 bytes", () => {
    expect(dedicatedGpuBytesOf({ ...discreteMachine(GPU_16GB), memory_kind: "unified" })).toBeNull();
    expect(dedicatedGpuBytesOf({ ...discreteMachine(GPU_16GB), memory_kind: "unknown" })).toBeNull();
    expect(dedicatedGpuBytesOf({ ...fakeMachine, memory_kind: MachineMemoryDiscrete })).toBeNull();
    expect(dedicatedGpuBytesOf(undefined)).toBeNull();
    expect(dedicatedGpuBytesOf(discreteMachine(0))).toBeNull();
  });
});

/** A measurement with one conversation speed on a machine of the given kind of memory. Invented values. */
function measurementOn(device: string, kind: MachineMemoryKind, tokens: number): CatalogMeasurement {
  return {
    device,
    engine: "basalt",
    engine_version: "0.10.0",
    memory_kind: kind,
    provenance: { field_note: "", source: "Test bench notes" },
    speeds: [{ workload: "conversation", tokens_per_second: tokens, tokens_per_second_high: 0 }],
  };
}

describe("measuredSpeed", () => {
  const shared = measurementOn("Shared box", MachineMemoryUnified, 124);
  const discrete = measurementOn("Discrete box", MachineMemoryDiscrete, 239);
  const both: CatalogVariant = { ...variant("both", "basalt", 1), measurements: [shared, discrete] };

  test("gives the first measurement on shared memory, as before", () => {
    expect(measuredSpeed(both, MachineMemoryUnified)?.device).toBe("Shared box");
    expect(measuredSpeed(both)?.device).toBe("Shared box");
    expect(measuredSpeed(both, "unknown")?.device).toBe("Shared box");
  });

  test("gives the first measurement of the kind of the machine", () => {
    const measured = measuredSpeed(both, MachineMemoryDiscrete);
    expect(measured?.device).toBe("Discrete box");
    expect(measured?.speed.tokens_per_second).toBe(239);
  });

  test("gives a measurement of another kind when the machine has none of its own kind", () => {
    const onlyShared: CatalogVariant = { ...variant("shared", "basalt", 1), measurements: [shared] };
    expect(measuredSpeed(onlyShared, MachineMemoryDiscrete)?.device).toBe("Shared box");
  });

  test("gives the measurement of the kind first, even when another kind comes before it", () => {
    const reversed: CatalogVariant = { ...variant("reversed", "basalt", 1), measurements: [discrete, shared] };
    expect(measuredSpeed(reversed, MachineMemoryUnified)?.device).toBe("Shared box");
  });

  test("gives null when the variant has no conversation speed", () => {
    expect(measuredSpeed({ ...variant("none", "basalt", 1), measurements: [] })).toBeNull();
  });
});

describe("largerThanGpu", () => {
  test("is true only when the download is larger than the GPU memory", () => {
    const thirtyTwoGb = 34_359_738_368;
    expect(largerThanGpu(pickOf(thirtyTwoGb), GPU_16GB)).toBe(true);
    expect(largerThanGpu(pickOf(GPU_16GB), GPU_16GB)).toBe(false);
    expect(largerThanGpu(pickOf(GPU_16GB - 1), GPU_16GB)).toBe(false);
  });

  test("is false when the GPU memory is not known", () => {
    expect(largerThanGpu(pickOf(34_359_738_368), null)).toBe(false);
  });
});

describe("soldGpuText", () => {
  const literal: Translate = (key, vars) => translate(key, true, vars);

  test.each<[number, string]>([
    [8_188, "8 GB"],
    [12_282, "12 GB"],
    [16_303, "16 GB"],
    [24_564, "24 GB"],
    [32_607, "32 GB"],
  ])("a card that reports %i MiB reads %s, as it is sold", (mib, text) => {
    expect(soldGpuText(literal, mib * 2 ** 20)?.replace(/\u00a0/g, " ")).toBe(text);
  });

  test("a memory under 1 GB keeps its plain size", () => {
    expect(soldGpuText(literal, 512 * 2 ** 20)?.replace(/\u00a0/g, " ")).toBe("512 MB");
  });
});

/** A pick of a variant, in a family of its own. Invented values. */
function markPick(item: CatalogVariant): CatalogPick {
  if (item.download === null) {
    throw new Error("the variant has no download");
  }
  return { family: familyOf(item.id, item), variant: item, download: item.download, fits: true };
}

/** A variant with one known failure of the long prompt, on the given kind of memory. Invented values. */
function withFailure(item: CatalogVariant, kind: MachineMemoryKind): CatalogVariant {
  const known: CatalogKnownFailure = {
    code: CatalogFailureLongPrompt,
    engine_version: "0.10.0",
    memory_kind: kind,
    provenance: { field_note: "", source: "Test bench notes" },
  };
  return { ...item, known_failures: [known] };
}

/** A fit entry of a model, with the reason when one is given. */
function entryOf(model: string, label: string | null, reason?: FitReason): FitListEntry {
  return reason === undefined ? { model, label, unavailable: null } : { model, label, unavailable: null, reason };
}

/** The fit entries of picks, by the ID of the variant. */
function entriesFor(...entries: FitListEntry[]): (pick: CatalogPick) => FitListEntry | undefined {
  const byId = new Map(entries.map((entry) => [entry.model, entry] as const));
  return (pick) => byId.get(pick.variant.id);
}

describe("markOf", () => {
  const plain = markPick(variant("plain", "basalt", 100));
  const failing = markPick(withFailure(variant("failing", "basalt", 100), MachineMemoryDiscrete));
  const unified = markPick(withFailure(variant("unified", "basalt", 100), MachineMemoryUnified));
  const reading = entryOf("plain", FitLabelTight, FitReasonWeightsExceedMemory);

  test.each<[string, CatalogPick, FitListEntry | undefined, string | null]>([
    ["the reason gives the disk mark", plain, reading, "readsDisk"],
    ["a known failure gives the failure mark", failing, entryOf("failing", FitLabelTight), "longPrompt"],
    ["the failure wins over the disk", failing, entryOf("failing", FitLabelTight, FitReasonWeightsExceedMemory), "longPrompt"],
    ["a failure with no label gives the failure mark", failing, undefined, "longPrompt"],
    ["will not fit gets no mark, also with both facts", failing, entryOf("failing", FitLabelWillNotFit, FitReasonWeightsExceedMemory), null],
    ["a failure on unified memory gives no mark", unified, entryOf("unified", FitLabelTight), null],
    [
      "an unknown code gives no mark",
      markPick({
        ...variant("odd", "basalt", 100),
        known_failures: [{ code: "sings_badly", engine_version: "0.10.0", memory_kind: MachineMemoryDiscrete, provenance: { field_note: "", source: "Test bench notes" } }],
      }),
      entryOf("odd", FitLabelTight),
      null,
    ],
    ["no reason gives no mark", plain, entryOf("plain", FitLabelTight), null],
  ])("%s", (_name, pick, entry, mark) => {
    expect(markOf(pick, entry, true)).toBe(mark);
  });

  test("on shared or unknown memory no pick has a mark", () => {
    expect(markOf(failing, entryOf("failing", FitLabelTight, FitReasonWeightsExceedMemory), false)).toBeNull();
    expect(markOf(plain, reading, false)).toBeNull();
  });
});

describe("orderPicks", () => {
  const good = markPick(variant("good", "basalt", 100));
  const refused = markPick(variant("refused", "basalt", 200));
  const disk = markPick(variant("disk", "basalt", 300));
  const failure = markPick(withFailure(variant("failure", "basalt", 400), MachineMemoryDiscrete));
  const good2 = markPick(variant("good2", "basalt", 500));
  const catalogOrder = [good, refused, disk, failure, good2];
  const ids = (picks: readonly CatalogPick[]) => picks.map((pick) => pick.variant.id);

  test("on a GPU with memory of its own: the picks with no mark, then the marks, then will not fit", () => {
    const lookup = entriesFor(
      entryOf("good", FitLabelTight),
      entryOf("refused", FitLabelWillNotFit),
      entryOf("disk", FitLabelTight, FitReasonWeightsExceedMemory),
      entryOf("failure", FitLabelTight, FitReasonWeightsExceedMemory),
      entryOf("good2", FitLabelTight),
    );
    expect(ids(orderPicks(catalogOrder, lookup, true))).toEqual(["good", "good2", "disk", "failure", "refused"]);
  });

  test("the picks of every case are kept, and none is lost", () => {
    const lookup = entriesFor(entryOf("refused", FitLabelWillNotFit), entryOf("disk", FitLabelTight, FitReasonWeightsExceedMemory));
    expect(ids(orderPicks(catalogOrder, lookup, true)).sort()).toEqual(ids(catalogOrder).sort());
  });

  test("with no entries, the picks with no mark come first, and a known failure is behind them", () => {
    expect(ids(orderPicks([good, failure, refused], () => undefined, true))).toEqual(["good", "refused", "failure"]);
  });

  test("on shared or unknown memory the picks come back as they are", () => {
    const lookup = entriesFor(entryOf("refused", FitLabelWillNotFit), entryOf("disk", FitLabelTight, FitReasonWeightsExceedMemory));
    expect(orderPicks(catalogOrder, lookup, false)).toBe(catalogOrder);
  });
});

describe("pickView after orderPicks", () => {
  const good = markPick(variant("good", "basalt", 100));
  const disk = markPick(variant("disk", "basalt", 300));
  const refused = markPick(variant("refused", "basalt", 200));
  const lookup = entriesFor(
    entryOf("good", FitLabelTight),
    entryOf("refused", FitLabelWillNotFit),
    entryOf("disk", FitLabelTight, FitReasonWeightsExceedMemory),
  );
  const ordered = orderPicks([refused, disk, good], lookup, true);

  test("the first pick is the one with no mark, and a will not fit pick is not primary", () => {
    expect(pickView(ordered).primary?.variant.id).toBe("good");
  });

  test("a held marked pick stays primary when the order changes", () => {
    expect(pickView(ordered, new Map(), new Set(), "disk").primary?.variant.id).toBe("disk");
  });

  test("a started marked pick stays primary", () => {
    expect(pickView(ordered, new Map(), new Set(["disk"])).primary?.variant.id).toBe("disk");
  });
});

describe("keepOrder", () => {
  const a = markPick(variant("a", "basalt", 1));
  const b = markPick(variant("b", "basalt", 2));
  const c = markPick(variant("c", "basalt", 3));
  const ids = (picks: readonly CatalogPick[]) => picks.map((pick) => pick.variant.id);

  test("gives the picks in the order of the kept IDs", () => {
    expect(ids(keepOrder([a, b, c], ["c", "a", "b"]))).toEqual(["c", "a", "b"]);
  });

  test("a pick that is not kept goes last, in the order it came", () => {
    expect(ids(keepOrder([a, b, c], ["b"]))).toEqual(["b", "a", "c"]);
    expect(ids(keepOrder([a, b, c], []))).toEqual(["a", "b", "c"]);
  });
});
