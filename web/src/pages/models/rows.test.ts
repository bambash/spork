import { describe, expect, it } from "vitest";

import { ModelKindDraft, ModelKindOther, type Instance, type InstanceState, type Model } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { fakeDownload, fakeInstance } from "../../test/fakeDaemon";
import type { LoadInput } from "../serve/swap";
import { formatAmount } from "../../ui/format";
import { activeDownloads, orderRows, rowFacts, rowStateOf, stateText, withoutDownloading, type RowState } from "./rows";

const t: Translate = (key, vars) => translate(key, false, vars);

/** A model with invented values. */
function model(overrides: Partial<Model>): Model {
  return {
    id: "gguf-tern-9b-0a1b2c3d", name: "Tern 9B", engine: "llamacpp", format: "gguf",
    size_bytes: 1_048_576, context_length: 4096, vision: false, demo: false,
    path: "/models/main/tern-9b.gguf", ...overrides,
  };
}

const tern = model({});
const plover = model({ id: "basalt-plover-3b-1a2b3c4d", name: "Plover 3B", engine: "basalt", format: "basalt_pack" });

/** An instance of the model with the given state and replies. Invented values. */
function instance(model: Model, state: InstanceState, inFlight = 0, overrides: Partial<Instance> = {}): Instance {
  return fakeInstance({ id: `i-${model.id}`, model: model.id, model_name: model.name, state, in_flight: inFlight, ...overrides });
}

/** A load of the model that replaces the given ready model. */
function pendingFor(target: Model, replaced: Instance | null): LoadInput {
  return {
    model: target.id,
    name: target.name,
    replaces: replaced === null ? null : { id: replaced.id, name: replaced.model_name },
    replacePinned: false,
  };
}

/** A queued load of the model that replaces the given instance, with the state of its unload. */
function queuedFor(target: Model, replaced: Instance, unload: "not_started" | "started"): Instance {
  return instance(target, "queued", 0, {
    replaces: { instance: replaced.id, model: replaced.model, model_name: replaced.model_name, unload },
  });
}

describe("stateText", () => {
  const base: RowState = { kind: "onDisk", action: "none", instance: null, replies: 0, replaces: null, locked: false, busy: false };

  it("names the wait by the count of replies, and the model that waits for them", () => {
    expect(stateText(t, { ...base, kind: "waiting", replies: 1, replaces: "Tern 9B" })).toBe(
      t("models.state.waiting.one", { model: "Tern 9B" }),
    );
    expect(stateText(t, { ...base, kind: "waiting", replies: 3, replaces: "Tern 9B" })).toBe(
      t("models.state.waiting.other", { count: formatAmount(3), model: "Tern 9B" }),
    );
  });

  it("names each other kind of the row", () => {
    expect(stateText(t, { ...base, kind: "unloadingFirst", replaces: "Tern 9B" })).toBe(
      t("models.state.unloadingFirst", { model: "Tern 9B" }),
    );
    expect(stateText(t, { ...base, kind: "starting" })).toBe(t("instance.state.starting"));
    expect(stateText(t, { ...base, kind: "loaded" })).toBe(t("models.state.loaded"));
    expect(stateText(t, { ...base, kind: "notConfirmed" })).toBe(t("models.state.notConfirmed"));
    expect(stateText(t, { ...base, kind: "failed" })).toBe(t("instance.state.failed"));
    expect(stateText(t, { ...base, kind: "onDisk" })).toBe(t("models.state.onDisk"));
  });

  it("names the state of the instance during a load, and nothing without an instance", () => {
    const loading = fakeInstance({ state: "loading" });
    expect(stateText(t, { ...base, kind: "progress", instance: loading })).toBe(t("instance.state.loading"));
    expect(stateText(t, { ...base, kind: "progress", instance: null })).toBe("");
  });
});

describe("rowStateOf", () => {
  it("a closed model on the disk offers Load", () => {
    expect(rowStateOf(tern, [], null)).toMatchObject({ kind: "onDisk", action: "load", locked: false, busy: false });
  });

  it("a model whose process Spork left running is on the disk, so it offers Load", () => {
    const left = fakeInstance({
      model: tern.id,
      state: "stopped",
      failure: { class: "unknown", code: "left_running", message: "", log_tail: [], advice: null },
    });
    expect(rowStateOf(tern, [left], null)).toMatchObject({ kind: "onDisk", action: "load", locked: false });
  });

  it("a draft or an unknown file has no button", () => {
    const draft = model({ kind: ModelKindDraft });
    expect(rowStateOf(draft, [], null)).toMatchObject({ kind: "onDisk", action: "none" });
  });

  it("a loaded model shows Loaded and Unload", () => {
    const loaded = instance(tern, "ready");
    expect(rowStateOf(tern, [loaded], null)).toMatchObject({ kind: "loaded", action: "unload", instance: loaded });
  });

  it("a model that loads shows its state and Unload", () => {
    const loading = instance(tern, "loading");
    expect(rowStateOf(tern, [loading], null)).toMatchObject({ kind: "progress", action: "unload" });
  });

  it("a model that is unloading shows Unload busy", () => {
    const stopping = instance(tern, "stopping");
    expect(rowStateOf(tern, [stopping], null)).toMatchObject({ kind: "progress", action: "unload", busy: true });
  });

  it("a model whose stop failed shows Unload not confirmed", () => {
    const stuck = instance(tern, "stopped", 0, {
      failure: { class: "stop", code: "stop_failed", message: "The engine did not stop.", log_tail: [], advice: null },
      stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
    });
    expect(rowStateOf(tern, [stuck], null)).toMatchObject({ kind: "notConfirmed", action: "unload" });
  });

  it("a stuck failed instance shows Unload not confirmed and Unload", () => {
    const stuck = instance(tern, "failed", 0, {
      stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
    });
    expect(rowStateOf(tern, [stuck], null)).toMatchObject({ kind: "notConfirmed", action: "unload", busy: false });
  });

  it("a stuck instance whose retry runs shows Unload busy", () => {
    const stuck = instance(tern, "stopped", 0, {
      stop_unconfirmed: { retrying: true, message: "The engine did not stop." },
    });
    expect(rowStateOf(tern, [stuck], null)).toMatchObject({ kind: "notConfirmed", action: "unload", busy: true });
  });

  it("a stuck instance keeps its row ahead of a newer failed instance of the model", () => {
    const stuck = instance(tern, "stopped", 0, {
      id: "i-stuck",
      stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
    });
    const newerFailed = instance(tern, "failed", 0, { id: "i-failed" });
    expect(rowStateOf(tern, [newerFailed, stuck], null)).toMatchObject({ kind: "notConfirmed", instance: stuck });
  });

  it("a failed newest instance shows Failed and Load", () => {
    const failed = instance(tern, "failed");
    expect(rowStateOf(tern, [failed], null)).toMatchObject({ kind: "failed", action: "load" });
  });

  it("a queued load that waits for the replies of the loaded model shows the count and Cancel", () => {
    const old = instance(plover, "ready", 2);
    const row = rowStateOf(tern, [old, queuedFor(tern, old, "not_started")], null);
    expect(row).toMatchObject({ kind: "waiting", action: "cancel", replies: 2, replaces: "Plover 3B", locked: false });
    expect(row.instance?.id).toBe(`i-${tern.id}`);
  });

  it("a queued load with no reply left unloads the model first, and Cancel still works", () => {
    const old = instance(plover, "ready", 0);
    expect(rowStateOf(tern, [old, queuedFor(tern, old, "not_started")], null)).toMatchObject({
      kind: "unloadingFirst",
      action: "cancel",
      replaces: "Plover 3B",
    });
  });

  it("a queued load whose unload started shows Unloads first, and no Cancel", () => {
    const old = instance(plover, "stopping", 0);
    expect(rowStateOf(tern, [old, queuedFor(tern, old, "started")], null)).toMatchObject({
      kind: "unloadingFirst",
      action: "wait",
      busy: true,
      replaces: "Plover 3B",
    });
  });

  it("a queued load after a reload shows the same wait: the count comes from the list, not from the page", () => {
    const old = instance(plover, "ready", 3);
    expect(rowStateOf(tern, [old, queuedFor(tern, old, "not_started")], null)).toMatchObject({ kind: "waiting", replies: 3 });
  });

  it("a load that is sent shows Starting, busy", () => {
    expect(rowStateOf(tern, [], pendingFor(tern, null))).toMatchObject({ kind: "starting", action: "load", busy: true });
  });

  it("another model that loads locks Load of this row", () => {
    const other = instance(plover, "loading");
    expect(rowStateOf(tern, [other], null)).toMatchObject({ locked: true, action: "load" });
    expect(rowStateOf(plover, [other], null)).toMatchObject({ locked: false, action: "unload" });
  });

  it("a load of another model locks Load of this row", () => {
    expect(rowStateOf(tern, [], pendingFor(plover, null))).toMatchObject({ locked: true });
  });

  it("a ready model of another model does not lock Load: the load swaps it", () => {
    expect(rowStateOf(tern, [instance(plover, "ready")], null)).toMatchObject({ locked: false, action: "load" });
  });
});

describe("rowFacts", () => {
  it("shows the format, the context and whether the model reads images", () => {
    expect(rowFacts(t, model({ vision: true }), null)).toEqual(["GGUF", "4,096 tokens", "Reads images"]);
  });

  it("shows the context of the instance when it runs", () => {
    expect(rowFacts(t, tern, instance(tern, "ready", 0, { context_length: 8192 }))).toEqual([
      "GGUF",
      "8,192 tokens",
    ]);
  });

  it("adds the GPU memory of a ready engine last, when it has a reading", () => {
    const held = instance(tern, "ready", 0, { context_length: 4096, gpu_memory_bytes: Math.round(55.1 * 2 ** 30) });
    // The number and its unit are joined by a no-break space (amount.unit).
    expect(rowFacts(t, tern, held)).toEqual(["GGUF", "4,096 tokens", "Holds 55.1\u00a0GB of GPU memory"]);
  });

  it("adds no GPU memory without a reading, or for an engine that is not ready", () => {
    expect(rowFacts(t, tern, instance(tern, "ready", 0, { context_length: 4096, gpu_memory_bytes: null }))).toEqual([
      "GGUF",
      "4,096 tokens",
    ]);
    const loading = instance(tern, "loading", 0, { context_length: 4096, gpu_memory_bytes: Math.round(55.1 * 2 ** 30) });
    expect(rowFacts(t, tern, loading)).toEqual(["GGUF", "4,096 tokens"]);
  });
});

describe("orderRows", () => {
  it("lists the favorites first, then the other models, then the drafts and the unknown files", () => {
    const draft = model({ id: "gguf-draft", name: "Draft", kind: ModelKindDraft });
    const unknown = model({ id: "gguf-unknown", name: "Unknown", kind: ModelKindOther });
    const rows = orderRows([draft, plover, tern, unknown], new Set([tern.id]));
    expect(rows.map((row) => row.name)).toEqual(["Tern 9B", "Plover 3B", "Draft", "Unknown"]);
  });

  it("keeps the loaded model in its place", () => {
    const rows = orderRows([tern, plover], new Set());
    expect(rows.map((row) => row.name)).toEqual(["Tern 9B", "Plover 3B"]);
    expect(rowStateOf(plover, [instance(plover, "ready")], null).kind).toBe("loaded");
  });
});

describe("the downloads in the table", () => {
  it("shows the queued, running, paused and failed downloads, and no finished or cancelled one", () => {
    const jobs = ["queued", "running", "paused", "failed", "done", "cancelled"].map((state, i) =>
      fakeDownload({ id: `d-${i}`, state }),
    );
    expect(activeDownloads(jobs).map((job) => job.state)).toEqual(["queued", "running", "paused", "failed"]);
  });

  it("leaves out a model inside the folder of a download that shows, and keeps a folder with a similar prefix", () => {
    const folder = "/models/main/mapleworks--heron-7b-gguf--Q4_K_M";
    const job = fakeDownload({ folder, state: "running" });
    const inside = model({ id: "gguf-inside", path: `${folder}/heron.gguf` });
    const similar = model({ id: "gguf-similar", path: `${folder}-2/heron.gguf` });
    const windows = model({ id: "gguf-windows", path: `${folder}\\heron.gguf` });
    expect(withoutDownloading([tern, inside, similar, windows], [job]).map((entry) => entry.id)).toEqual([
      tern.id,
      similar.id,
    ]);
  });

  it("keeps a model in the folder of a cancelled download, which stays on Discover", () => {
    const folder = "/models/main/heron";
    const job = fakeDownload({ folder, state: "cancelled" });
    const inside = model({ id: "gguf-inside", path: `${folder}/heron.gguf` });
    expect(withoutDownloading([inside], [job])).toEqual([inside]);
  });
});

describe("a loaded model whose engine failed inside a request", () => {
  const faultedWith = (phase: string | null): Instance =>
    instance(tern, "ready", 0, phase === null ? {} : { engine_fault: { phase, count: 1, last_at: "2026-01-01T12:00:00Z", message: "" } });

  it("says the engine stopped, and never Loaded while it stopped", () => {
    const state = rowStateOf(tern, [faultedWith("stopped")], null);
    expect(state.kind).toBe("loaded");
    expect(stateText(t, state)).toBe(t("models.state.engineStopped"));
    expect(stateText(t, state)).not.toBe(t("models.state.loaded"));
  });

  it("says the engine starts again while it loads", () => {
    expect(stateText(t, rowStateOf(tern, [faultedWith("starting")], null))).toBe(t("models.state.engineStarting"));
  });

  it("says Loaded when the engine serves again, and when no fault is set", () => {
    expect(stateText(t, rowStateOf(tern, [faultedWith("serving")], null))).toBe(t("models.state.loaded"));
    expect(stateText(t, rowStateOf(tern, [faultedWith(null)], null))).toBe(t("models.state.loaded"));
  });
});
