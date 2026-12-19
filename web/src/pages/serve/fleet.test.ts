import { describe, expect, test } from "vitest";

import { ApiError, NoAnswerError } from "../../api/errors";
import { fakeInstance } from "../../test/fakeDaemon";
import {
  canUnload,
  currentInstance,
  isActive,
  isNotAvailable,
  loadingInstance,
  readyInstance,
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
      failure: { class: "unknown", code: "stop_failed", message: "The engine may still run.", log_tail: [] },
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
    ["stopped", "stop_failed", true],
    ["stopped", "daemon_restarted", false],
    ["failed", null, false],
  ])("for the state %s with failure %s", (state, code, expected) => {
    const failure = code === null ? null : { class: "unknown", code, message: "", log_tail: [] };
    expect(canUnload(fakeInstance({ state, failure }))).toBe(expected);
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
