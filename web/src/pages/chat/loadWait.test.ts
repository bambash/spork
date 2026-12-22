import { describe, expect, it, vi } from "vitest";

import { InstanceQueued, ReplaceUnloadDone, ReplaceUnloadNotStarted, ReplaceUnloadStarted } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { fakeInstance } from "../../test/fakeDaemon";
import type { LoadFailure, ModelLoad } from "../serve/swap";
import { loadedNoteOf, WaitStore, waitView, type LoadWait, type Outgoing } from "./loadWait";

const t: Translate = (key, vars) => translate(key, false, vars);

const model = { id: "demo-chat-2", name: "Demo Chat 2B" };
const message: Outgoing = { text: "Hello", from: "draft" };
const nothingPending: Pick<ModelLoad, "pending" | "failed"> = { pending: null, failed: null };

const loading = fakeInstance({ id: "i-load", state: "loading", model: "demo-chat-2", model_name: "Demo Chat 2B", served_name: "demo-chat-2" });
const ready = fakeInstance({ id: "i-ready", state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" });

/** A wait that follows the loading instance, unless the test gives another. */
function waitOf(overrides: Partial<LoadWait> = {}): LoadWait {
  return { key: 1, model, message, instance: loading, started: false, seen: true, stopped: false, cancel: "none", ...overrides };
}

/** The refusal of a start of the model, as the page keeps it. */
function refusalOf(modelId: string): LoadFailure {
  return { model: modelId, error: new Error("refused"), sentOptions: false, replaced: false };
}

describe("waitView", () => {
  it("waits when the answer has not come yet, and draws no conclusion from it", () => {
    const view = waitView(waitOf({ instance: null, seen: false }), [], nothingPending);
    expect(view).toMatchObject({ kind: "waiting", state: { kind: "onDisk" } });
  });

  it("is refused when the start was refused, and stopped when the person stopped first", () => {
    const failed = { pending: null, failed: refusalOf(model.id) };
    expect(waitView(waitOf({ instance: null, seen: false }), [], failed)).toMatchObject({ kind: "refused" });
    expect(waitView(waitOf({ instance: null, seen: false, stopped: true }), [], failed)).toEqual({
      kind: "stopped",
      instance: null,
    });
  });

  it("does not take a refusal of another model for this one", () => {
    const other = { pending: null, failed: refusalOf("other-model") };
    expect(waitView(waitOf({ instance: null, seen: false }), [], other)).toMatchObject({ kind: "waiting" });
  });

  it("waits for an instance that the list has not shown yet, and ends when it is gone after it was seen", () => {
    expect(waitView(waitOf({ seen: false }), [], nothingPending)).toMatchObject({ kind: "waiting" });
    // Gone after it was seen: the list ended the load, so the wait says so.
    expect(waitView(waitOf({ seen: true }), [], nothingPending)).toEqual({ kind: "gone" });
  });

  it("waits for the replies of the loaded model, and names their count", () => {
    const old = fakeInstance({ id: "i-old", state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat", in_flight: 2 });
    const queued = fakeInstance({
      id: "i-queued",
      state: InstanceQueued,
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      served_name: "demo-chat-2",
      replaces: { instance: "i-old", model: "demo-chat", model_name: "Demo Chat 1B", unload: ReplaceUnloadNotStarted },
    });
    const view = waitView(waitOf({ instance: queued }), [old, queued], nothingPending);
    expect(view).toMatchObject({ kind: "waiting", state: { kind: "waiting", replies: 2, replaces: "Demo Chat 1B" } });
  });

  it("names the unload that runs first when the unload has started", () => {
    const old = fakeInstance({ id: "i-old", state: "stopping", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" });
    const queued = fakeInstance({
      id: "i-queued",
      state: InstanceQueued,
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      served_name: "demo-chat-2",
      replaces: { instance: "i-old", model: "demo-chat", model_name: "Demo Chat 1B", unload: ReplaceUnloadStarted },
    });
    const view = waitView(waitOf({ instance: queued }), [old, queued], nothingPending);
    expect(view).toMatchObject({ kind: "waiting", state: { kind: "unloadingFirst", replaces: "Demo Chat 1B" } });
  });

  it("shows the state of a model that loads", () => {
    expect(waitView(waitOf(), [loading], nothingPending)).toMatchObject({ kind: "waiting", state: { kind: "progress" } });
  });

  it("is ready when the instance is ready, and stopped when the person stopped first", () => {
    expect(waitView(waitOf({ instance: ready }), [ready], nothingPending)).toEqual({ kind: "ready", instance: ready });
    expect(waitView(waitOf({ instance: ready, stopped: true }), [ready], nothingPending)).toEqual({
      kind: "stopped",
      instance: ready,
    });
  });

  it("is failed when the instance failed, and stopped when it stopped", () => {
    const failed = fakeInstance({ id: "i-load", state: "failed", model: "demo-chat-2", model_name: "Demo Chat 2B" });
    expect(waitView(waitOf({ instance: failed }), [failed], nothingPending)).toEqual({ kind: "failed", instance: failed });
    const stopped = fakeInstance({ id: "i-load", state: "stopped", model: "demo-chat-2", model_name: "Demo Chat 2B" });
    expect(waitView(waitOf({ instance: stopped }), [stopped], nothingPending)).toEqual({ kind: "stopped", instance: stopped });
  });

  it("ends the wait at once when the person stopped it, while the load goes on", () => {
    expect(waitView(waitOf({ stopped: true }), [loading], nothingPending)).toEqual({ kind: "stopped", instance: loading });
  });

  it("ends the wait at once when the person stopped it before the answer, while the answer is still out", () => {
    const pending = { pending: { model: model.id, name: model.name, replaces: null, replacePinned: false }, failed: null };
    expect(waitView(waitOf({ instance: null, seen: false, stopped: true }), [], pending)).toEqual({ kind: "stopping" });
  });

  it("ends as stopped when a stopped start is refused, and never shows stopping for ever", () => {
    const refused = { pending: null, failed: refusalOf(model.id) };
    expect(waitView(waitOf({ instance: null, seen: false, stopped: true }), [], refused)).toEqual({
      kind: "stopped",
      instance: null,
    });
  });
});

describe("loadedNoteOf", () => {
  it("says that the old model is still loaded while the unload has not started", () => {
    const old = fakeInstance({ id: "i-old", state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" });
    const queued = fakeInstance({
      id: "i-queued",
      state: InstanceQueued,
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      replaces: { instance: "i-old", model: "demo-chat", model_name: "Demo Chat 1B", unload: ReplaceUnloadNotStarted },
    });
    expect(loadedNoteOf(t, queued, [old, queued])).toBe(t("models.load.stillLoaded", { model: "Demo Chat 1B" }));
  });

  it("says that the unload began while the old model stops", () => {
    const old = fakeInstance({ id: "i-old", state: "stopping", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" });
    const queued = fakeInstance({
      id: "i-queued",
      state: InstanceQueued,
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      replaces: { instance: "i-old", model: "demo-chat", model_name: "Demo Chat 1B", unload: ReplaceUnloadStarted },
    });
    expect(loadedNoteOf(t, queued, [old, queued])).toBe(t("models.load.unloadBegun", { model: "Demo Chat 1B" }));
  });

  it("says that no model is loaded when the unload is done and nothing runs", () => {
    const queued = fakeInstance({
      id: "i-queued",
      state: InstanceQueued,
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      replaces: { instance: "i-old", model: "demo-chat", model_name: "Demo Chat 1B", unload: ReplaceUnloadDone },
    });
    expect(loadedNoteOf(t, queued, [])).toBe(t("models.load.unloadedFirst", { model: "Demo Chat 1B" }));
  });

  it("says that the new model is loaded when it became ready before the stop", () => {
    expect(loadedNoteOf(t, loading, [{ ...loading, state: "ready" }])).toBe(t("models.load.done", { model: "Demo Chat 2B" }));
    expect(loadedNoteOf(t, { ...loading, state: "ready" }, [{ ...loading, state: "ready" }])).toBe(
      t("models.load.done", { model: "Demo Chat 2B" }),
    );
  });

  it("names the one model that is ready, and says that nothing is loaded when none runs", () => {
    expect(loadedNoteOf(t, loading, [ready])).toBe(t("models.load.done", { model: "Demo Chat 1B" }));
    expect(loadedNoteOf(t, null, [])).toBe(t("serve.instance.empty"));
    expect(loadedNoteOf(t, null, [loading])).toBeNull();
  });

  it("gives the reason of a failure of the load", () => {
    const failed = fakeInstance({
      id: "i-load",
      state: "failed",
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
    });
    expect(loadedNoteOf(t, failed, [failed])).toBe("Invented engine message.");
  });
});

describe("WaitStore", () => {
  it("sends the message once, and ends the wait in the same step", () => {
    const store = new WaitStore();
    store.set(waitOf());
    const send = vi.fn();
    store.sendReady(1, ready, true, send);
    store.sendReady(1, ready, true, send);
    expect(send).toHaveBeenCalledTimes(1);
    expect(send).toHaveBeenCalledWith(message, ready);
    expect(store.get()).toBeNull();
  });

  it("sends nothing after a stop, for another conversation, or while the page cannot take a message", () => {
    const send = vi.fn();
    const stopped = new WaitStore();
    stopped.set(waitOf({ stopped: true }));
    stopped.sendReady(1, ready, true, send);
    expect(stopped.get()).not.toBeNull();

    const other = new WaitStore();
    other.set(waitOf());
    other.sendReady(2, ready, true, send);

    const busy = new WaitStore();
    busy.set(waitOf());
    busy.sendReady(1, ready, false, send);
    expect(busy.get()).not.toBeNull();

    expect(send).not.toHaveBeenCalled();
  });

  it("tells the subscribers of each change", () => {
    const store = new WaitStore();
    const listener = vi.fn();
    const stop = store.subscribe(listener);
    store.set(waitOf());
    expect(listener).toHaveBeenCalledTimes(1);
    stop();
    store.set(null);
    expect(listener).toHaveBeenCalledTimes(1);
  });
});
