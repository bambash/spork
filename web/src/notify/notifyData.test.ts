import { describe, expect, test } from "vitest";

import { translate, type StringVars, type Translate } from "../strings";
import { fakeNotification } from "../test/fakeDaemon";
import { formatDate } from "../ui/format";
import { asChange, ageText } from "./notifyData";

const t: Translate = (key, vars?: StringVars) => translate(key, false, vars);

describe("asChange", () => {
  test("reads a raised change with its entry", () => {
    const entry = fakeNotification();
    expect(asChange({ change: "raised", id: "n-1a2b3c4d", entry })).toEqual({
      change: "raised",
      id: "n-1a2b3c4d",
      entry,
    });
  });

  test("drops an entry of another form", () => {
    expect(asChange({ change: "raised", id: "n-1", entry: { id: 1 } })?.entry).toBeNull();
    const badParams = { ...fakeNotification(), params: { a: 1 } };
    expect(asChange({ change: "raised", id: "n-1", entry: badParams })?.entry).toBeNull();
  });

  test("refuses data of another form", () => {
    expect(asChange(null)).toBeNull();
    expect(asChange("x")).toBeNull();
    expect(asChange({ change: 1, id: "n" })).toBeNull();
  });
});

describe("ageText", () => {
  const now = Date.parse("2026-01-10T12:00:00Z");

  test("says how long ago a notification came", () => {
    expect(ageText(t, new Date(now - 30_000).toISOString(), now)).toBe("Just now");
    expect(ageText(t, new Date(now - 5 * 60_000).toISOString(), now)).toBe("5\u00a0min ago");
    expect(ageText(t, new Date(now - 3 * 3_600_000).toISOString(), now)).toBe("3\u00a0h ago");
  });

  test("gives the date for an older notification", () => {
    const at = new Date(now - 2 * 24 * 3_600_000);
    expect(ageText(t, at.toISOString(), now)).toBe(formatDate(at));
  });

  test("gives nothing for a time that is not a date", () => {
    expect(ageText(t, "not a time", now)).toBe("");
  });
});
