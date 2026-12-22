import { describe, expect, it } from "vitest";

import { ReplaceUnloadDone, ReplaceUnloadNotStarted, ReplaceUnloadStarted, type Instance, type InstanceState } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { fakeInstance } from "../../test/fakeDaemon";
import { replacedBy, replacedNote, startBody, type LoadInput } from "./swap";

const t: Translate = (key, vars) => translate(key, false, vars);

/** An instance with invented values. */
function instance(id: string, model: string, state: InstanceState, modelName = "Prev"): Instance {
  return fakeInstance({ id, model, model_name: modelName, state });
}

/** A load with the given replacement. Invented values. */
function load(overrides: Partial<LoadInput> = {}): LoadInput {
  return { model: "next-9b", name: "Next 9B", replaces: null, replacePinned: false, ...overrides };
}

describe("startBody", () => {
  it("names the model alone when nothing is loaded", () => {
    expect(startBody(load())).toEqual({ model: "next-9b" });
  });

  it("sends the options of the load", () => {
    expect(startBody(load({ options: { context_length: 4096 } }))).toEqual({ model: "next-9b", options: { context_length: 4096 } });
  });

  it("names the loaded instance to replace, and sends no confirmation for a model that is not pinned", () => {
    expect(startBody(load({ replaces: { id: "i-old", name: "Prev" } }))).toEqual({ model: "next-9b", replace: "i-old" });
  });

  it("sends the confirmation only when the person confirmed the pin", () => {
    expect(startBody(load({ replaces: { id: "i-old", name: "Prev" }, replacePinned: true }))).toEqual({
      model: "next-9b",
      replace: "i-old",
      replace_pinned: true,
    });
  });
});

describe("replacedBy", () => {
  it("finds the ready instance of another model", () => {
    expect(replacedBy([instance("a", "same", "ready"), instance("b", "other", "ready", "other name")], "same")).toEqual({
      id: "b",
      name: "other name",
    });
  });

  it("finds nothing when the only ready instance is the model itself, or when no instance is ready", () => {
    expect(replacedBy([instance("a", "same", "ready")], "same")).toBeNull();
    expect(replacedBy([instance("a", "other", "loading")], "same")).toBeNull();
  });
});

describe("replacedNote", () => {
  const replaces = (unload: string) => ({ instance: "i-old", model: "prev-3b", model_name: "Prev 3B", unload }) as const;

  it("says that the model is still loaded when the load did not unload it", () => {
    expect(replacedNote(t, replaces(ReplaceUnloadNotStarted))).toBe("Prev 3B is still loaded.");
  });

  it("says that the model was unloaded, and that no model is loaded, when the unload started or ended", () => {
    const text = "Prev 3B was unloaded for this load, so no model is loaded.";
    expect(replacedNote(t, replaces(ReplaceUnloadStarted))).toBe(text);
    expect(replacedNote(t, replaces(ReplaceUnloadDone))).toBe(text);
  });
});
