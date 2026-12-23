import { describe, expect, test } from "vitest";

import { fakeInstance } from "../../test/fakeDaemon";
import { translate, type Translate } from "../../strings";
import { shownInstance, sinceLoadText } from "./loadedModel";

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
