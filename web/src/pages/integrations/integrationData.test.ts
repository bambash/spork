import { describe, expect, test } from "vitest";

import { canPreview, canUndo, diffLines, hasChange, stateView } from "./integrationData";

describe("stateView", () => {
  test.each([
    ["ready", "info", "integrations.state.ready"],
    ["applied", "good", "integrations.state.applied"],
    ["changed", "caution", "integrations.state.changed"],
    ["not_found", "neutral", "integrations.state.notFound"],
    ["manual", "neutral", "integrations.state.manual"],
    ["something_new", "neutral", "integrations.state.unknown"],
  ])("state %s has tone %s and the text %s", (state, tone, text) => {
    expect(stateView(state)).toEqual({ tone, text });
  });
});

describe("diffLines", () => {
  test("gives each line its kind and keeps its sign", () => {
    const diff = "--- a\n+++ a\n@@ -1,2 +1,2 @@\n keep\n-old\n+new\n";
    expect(diffLines(diff)).toEqual([
      { kind: "header", text: "--- a" },
      { kind: "header", text: "+++ a" },
      { kind: "hunk", text: "@@ -1,2 +1,2 @@" },
      { kind: "context", text: " keep" },
      { kind: "remove", text: "-old" },
      { kind: "add", text: "+new" },
    ]);
  });

  test("an empty diff has no lines", () => {
    expect(diffLines("")).toEqual([]);
  });

  test("hasChange is true only with an added or removed line", () => {
    expect(hasChange(diffLines("--- a\n+++ a\n"))).toBe(false);
    expect(hasChange(diffLines("--- a\n+++ a\n+x\n"))).toBe(true);
    expect(hasChange(diffLines("--- a\n+++ a\n-x\n"))).toBe(true);
  });
});

describe("canPreview and canUndo", () => {
  test.each([
    ["ready", true, false],
    ["applied", false, true],
    ["changed", true, true],
    ["not_found", false, false],
    ["manual", false, false],
  ])("state %s: preview %s, undo %s", (state, preview, undo) => {
    expect(canPreview(state)).toBe(preview);
    expect(canUndo(state)).toBe(undo);
  });
});
