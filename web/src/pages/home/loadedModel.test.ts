import { describe, expect, test } from "vitest";

import type { Engine, EngineInstallation, Instance } from "../../api/types.gen";
import { fakeEngine, fakeInstance } from "../../test/fakeDaemon";
import { translate, type Translate } from "../../strings";
import { engineVersionOf, shownInstance, sinceLoadText } from "./loadedModel";

/** A copy of an engine, with invented values. */
function copy(overrides: Partial<EngineInstallation>): EngineInstallation {
  return {
    id: "copy-1", folder: "/engines/sample", program: "/engines/sample/basalt", version: "0.9.0",
    adopted: false, health: "working", problems: [], default: true, ...overrides,
  };
}

/** The engine of the fake instances, with the copies given. */
function engineWith(installations: EngineInstallation[]): Engine {
  return { ...fakeEngine, installations };
}

const T0 = Date.parse("2026-01-01T00:10:00Z");

describe("shownInstance", () => {
  test("takes the ready one before a newer queued one", () => {
    const instances = [
      fakeInstance({ id: "i-new", state: "queued" }),
      fakeInstance({ id: "i-ready", state: "ready" }),
    ];
    expect(shownInstance(instances)?.id).toBe("i-ready");
  });

  test("shows a failed one", () => {
    const failed = fakeInstance({ id: "i-failed", state: "failed", failure: null });
    expect(shownInstance([failed])?.id).toBe("i-failed");
  });

  test("shows nothing after a clean stop", () => {
    expect(shownInstance([fakeInstance({ state: "stopped", failure: null })])).toBeNull();
  });

  test("shows nothing for an empty list", () => {
    expect(shownInstance([])).toBeNull();
  });
});

describe("engineVersionOf", () => {
  const instance: Instance = fakeInstance({ engine: "fake", command_line: "/engines/sample/basalt --port 41001" });

  test("matches the program at the start of the command line", () => {
    expect(engineVersionOf(instance, [engineWith([copy({})])])).toBe("0.9.0");
  });

  test("matches a quoted program with a space in its path", () => {
    const spaced = copy({ program: "/engines/sample dir/basalt", version: "1.2.0" });
    const quoted = fakeInstance({ engine: "fake", command_line: `"/engines/sample dir/basalt" --port 1` });
    expect(engineVersionOf(quoted, [engineWith([spaced])])).toBe("1.2.0");
  });

  test("gives nothing without a command line", () => {
    expect(engineVersionOf(fakeInstance({ engine: "fake", command_line: "" }), [engineWith([copy({})])])).toBe("");
  });

  test("picks the copy that the command line runs, not the default", () => {
    const other = copy({ id: "copy-2", program: "/engines/other/basalt", version: "2.0.0", default: false });
    const run = fakeInstance({ engine: "fake", command_line: "/engines/other/basalt --port 1" });
    expect(engineVersionOf(run, [engineWith([copy({}), other])])).toBe("2.0.0");
  });

  test("gives nothing for an engine that is not in the list", () => {
    expect(engineVersionOf(instance, [{ ...fakeEngine, id: "other", installations: [copy({})] }])).toBe("");
  });

  test("does not match a longer path with the same start", () => {
    const longer = fakeInstance({ engine: "fake", command_line: "/engines/sample/basalt-2 --port 1" });
    expect(engineVersionOf(longer, [engineWith([copy({})])])).toBe("");
  });
});

describe("sinceLoadText", () => {
  const t: Translate = (key, vars) => translate(key, false, vars);

  test.each([
    [20_000, "Loaded just now"],
    [5 * 60_000, "Loaded 5 min ago"],
    [(2 * 60 + 14) * 60_000, "Loaded 2 h 14 min ago"],
    [(3 * 24 + 4) * 3_600_000, "Loaded 3 d 4 h ago"],
  ])("words a span of %i milliseconds as %s", (span, words) => {
    expect(sinceLoadText(t, new Date(T0 - span).toISOString(), T0)).toBe(words);
  });

  test("counts a time after now as just now", () => {
    expect(sinceLoadText(t, new Date(T0 + 60_000).toISOString(), T0)).toBe("Loaded just now");
  });

  test("gives nothing without a time", () => {
    expect(sinceLoadText(t, null, T0)).toBeNull();
  });

  test("gives nothing for a text that is no time", () => {
    expect(sinceLoadText(t, "not a time", T0)).toBeNull();
  });
});
