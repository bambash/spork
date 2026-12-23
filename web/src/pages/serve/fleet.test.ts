import { describe, expect, test } from "vitest";

import { ApiError, NoAnswerError } from "../../api/errors";
import { ModelKindDraft, ModelKindModel, ModelKindOther } from "../../api/types.gen";
import { fakeInstance, fakeModel } from "../../test/fakeDaemon";
import {
  canLoad,
  canUnload,
  currentInstance,
  formatClockTime,
  idleChoices,
  isActive,
  isDraft,
  isNotAvailable,
  isOther,
  isPinned,
  lastAutoUnload,
  lastComeback,
  leftRunning,
  loadingInstance,
  readyInstance,
  unconfirmedOf,
  withoutDrafts,
  withPin,
} from "./fleet";

describe("isActive", () => {
  test.each([
    ["queued", true],
    ["starting", true],
    ["loading", true],
    ["ready", true],
    ["stopping", true],
    ["stopped", false],
    ["failed", false],
    ["unknown", false],
  ])("reads the state %s", (state, active) => {
    expect(isActive(fakeInstance({ state }))).toBe(active);
  });
});

describe("currentInstance", () => {
  test("is null for an empty fleet", () => {
    expect(currentInstance([])).toBeNull();
  });

  test("is null for a newest instance that stopped cleanly", () => {
    expect(currentInstance([fakeInstance({ state: "stopped" })])).toBeNull();
  });

  test("is the newest instance that stopped with a stop that failed", () => {
    const stuck = fakeInstance({
      state: "stopped",
      failure: { class: "unknown", code: "stop_failed", message: "The engine may still run.", log_tail: [], advice: null },
      stop_unconfirmed: { retrying: false, message: "The engine may still run." },
    });
    expect(currentInstance([stuck])).toBe(stuck);
  });

  test("is the newest instance when it failed", () => {
    const failed = fakeInstance({ state: "failed" });
    expect(currentInstance([failed, fakeInstance({ id: "i-old", state: "stopped" })])).toBe(failed);
  });

  test("is the newest instance when it is ready", () => {
    const ready = fakeInstance({ state: "ready" });
    expect(currentInstance([ready])).toBe(ready);
  });
});

describe("readyInstance and loadingInstance", () => {
  const instances = [
    fakeInstance({ id: "i-a", state: "stopped" }),
    fakeInstance({ id: "i-b", state: "loading" }),
    fakeInstance({ id: "i-c", state: "ready" }),
    fakeInstance({ id: "i-d", state: "starting" }),
  ];

  test("readyInstance picks the ready one", () => {
    expect(readyInstance(instances)?.id).toBe("i-c");
    expect(readyInstance([fakeInstance({ state: "loading" })])).toBeNull();
  });

  test("loadingInstance picks the first instance that is loading or starting", () => {
    expect(loadingInstance(instances)?.id).toBe("i-b");
    expect(loadingInstance([fakeInstance({ state: "queued" })])?.state).toBe("queued");
    expect(loadingInstance([fakeInstance({ state: "ready" })])).toBeNull();
  });
});

describe("canUnload", () => {
  test.each([
    ["queued", null, true],
    ["starting", null, true],
    ["loading", null, true],
    ["ready", null, true],
    ["stopping", null, true],
    ["stopped", null, false],
    ["stopped", "stop_failed", false],
    ["stopped", "daemon_restarted", false],
    ["stopped", "left_running", false],
    ["failed", null, false],
  ])("for the state %s with failure %s", (state, code, expected) => {
    const failure = code === null ? null : { class: "unknown", code, message: "", log_tail: [], advice: null };
    expect(canUnload(fakeInstance({ state, failure }))).toBe(expected);
  });

  test.each([
    ["stopped", null],
    ["failed", null],
    ["failed", "load_failed"],
  ])("is true for the state %s with failure %s when the stop is not confirmed", (state, code) => {
    const failure = code === null ? null : { class: "unknown", code, message: "", log_tail: [], advice: null };
    const stuck = fakeInstance({ state, failure, stop_unconfirmed: { retrying: false, message: "The engine did not stop." } });
    expect(canUnload(stuck)).toBe(true);
  });
});

describe("unconfirmedOf", () => {
  test("is null when no instance has an unconfirmed stop", () => {
    expect(unconfirmedOf([fakeInstance({ state: "failed" }), fakeInstance({ id: "i-old", state: "stopped" })])).toBeNull();
  });

  test("finds the stuck instance when it is not the newest", () => {
    const stuck = fakeInstance({ id: "i-stuck", state: "stopped", stop_unconfirmed: { retrying: false, message: "m" } });
    const newer = fakeInstance({ id: "i-new", state: "failed" });
    expect(unconfirmedOf([newer, stuck])).toBe(stuck);
  });
});

describe("leftRunning", () => {
  const left = (id: string) =>
    fakeInstance({
      id,
      state: "stopped",
      failure: { class: "unknown", code: "left_running", message: "", log_tail: [], advice: null },
    });

  test("is empty for an empty fleet", () => {
    expect(leftRunning([])).toEqual([]);
  });

  test("finds a left process behind a ready instance", () => {
    const one = left("i-left0001");
    expect(leftRunning([fakeInstance({ id: "i-ready", state: "ready" }), one])).toEqual([one]);
  });

  test("finds every left process", () => {
    const one = left("i-left0001");
    const two = left("i-left0002");
    expect(leftRunning([one, two])).toEqual([one, two]);
  });

  test("ignores an instance that ended while the daemon was away", () => {
    const ended = fakeInstance({
      state: "stopped",
      failure: { class: "unknown", code: "ended_while_away", message: "", log_tail: [], advice: null },
    });
    expect(leftRunning([ended])).toEqual([]);
  });
});

describe("isNotAvailable", () => {
  test("is true only for the 503 of a daemon without the service", () => {
    expect(isNotAvailable(new ApiError(503, "not_available", "No service.", {}))).toBe(true);
    expect(isNotAvailable(new ApiError(503, "busy", "Busy.", {}))).toBe(false);
    expect(isNotAvailable(new ApiError(500, "not_available", "No.", {}))).toBe(false);
    expect(isNotAvailable(new NoAnswerError())).toBe(false);
    expect(isNotAvailable(undefined)).toBe(false);
  });
});

describe("unload rules", () => {
  test("idleChoices offers the fixed times and the time of the policy", () => {
    expect(idleChoices(15)).toEqual([0, 5, 15, 30, 60, 120, 240]);
    expect(idleChoices(45)).toEqual([0, 5, 15, 30, 45, 60, 120, 240]);
  });

  test("withPin pins and unpins a model, and keeps the list sorted", () => {
    const policy = { idle_unload_minutes: 5, pinned: ["b-model"] };
    expect(withPin(policy, "a-model", true)).toEqual({ idle_unload_minutes: 5, pinned: ["a-model", "b-model"] });
    expect(withPin(policy, "b-model", false)).toEqual({ idle_unload_minutes: 5, pinned: [] });
    expect(withPin(policy, "b-model", true)).toEqual(policy);
    expect(isPinned(policy, "b-model")).toBe(true);
    expect(isPinned(undefined, "b-model")).toBe(false);
  });

  test("lastAutoUnload names the newest ended instance that Spork stopped by itself", () => {
    const swapped = fakeInstance({ id: "i-test0001", state: "stopped", stop_reason: "swap", stopped_at: "2026-01-01T01:00:00Z" });
    const running = fakeInstance({ id: "i-test0002", state: "ready" });
    expect(lastAutoUnload([running, swapped])).toBe(swapped);
    const byHand = fakeInstance({ id: "i-test0003", state: "stopped", stopped_at: "2026-01-01T02:00:00Z" });
    expect(lastAutoUnload([byHand, swapped])).toBeNull();
    expect(lastAutoUnload([])).toBeNull();
  });

  test("lastComeback names the model that Spork loaded again and the load that failed", () => {
    const swapped = fakeInstance({ id: "i-test0001", state: "stopped", stop_reason: "swap", stopped_at: "2026-01-01T00:59:00Z" });
    const failed = fakeInstance({
      id: "i-test0002", model: "demo-other", model_name: "Other Demo 3B", state: "failed",
      start_reason: "on_demand", stopped_at: "2026-01-01T01:00:00Z",
    });
    const back = fakeInstance({ id: "i-test0003", state: "starting", start_reason: "swap_failed", started_at: "2026-01-01T01:00:01Z" });
    expect(lastComeback([back, failed, swapped])).toEqual({ instance: back, failed });
    expect(lastComeback([back, swapped])).toEqual({ instance: back, failed: null });
    expect(lastComeback([failed, swapped])).toBeNull();
    expect(lastComeback([])).toBeNull();
  });

  test("formatClockTime gives the time of day, or null", () => {
    expect(formatClockTime("2026-01-01T01:02:00Z")).toMatch(/^\d\d:\d\d$/);
    expect(formatClockTime("nope")).toBeNull();
    expect(formatClockTime(null)).toBeNull();
  });
});

describe("isDraft", () => {
  const draft = { ...fakeModel, id: "gguf-kestrel-draft-0b5-2b3c4d5e", name: "Kestrel Draft 0.5B", kind: ModelKindDraft };

  test("only the kind draft is a draft; a missing kind is a model", () => {
    expect(isDraft(draft)).toBe(true);
    expect(isDraft({ ...fakeModel, kind: ModelKindModel })).toBe(false);
    expect(isDraft(fakeModel)).toBe(false);
  });

  test("withoutDrafts keeps the models in their order", () => {
    const other = { ...fakeModel, id: "tern-9b", name: "Tern 9B" };
    expect(withoutDrafts([draft, fakeModel, other]).map((m) => m.id)).toEqual(["demo-chat", "tern-9b"]);
  });

  test.each([
    [undefined, true, false],
    ["", true, false],
    [ModelKindModel, true, false],
    [ModelKindDraft, false, false],
    [ModelKindOther, false, true],
  ])("canLoad and isOther for the kind %j", (kind, loadable, unknown) => {
    // A model without a kind has no kind field at all, as the daemon sends it.
    const model = kind === undefined ? {} : { kind };
    expect(canLoad(model)).toBe(loadable);
    expect(isOther(model)).toBe(unknown);
  });

  test("withoutDrafts drops a draft and a file of an unknown type", () => {
    const file = { ...fakeModel, id: "gguf-tern-stats-9e8d7c6b", engine: "", kind: ModelKindOther };
    expect(withoutDrafts([file, draft, fakeModel]).map((m) => m.id)).toEqual(["demo-chat"]);
  });
});
