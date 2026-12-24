import { describe, expect, it } from "vitest";

import {
  InstanceFailed,
  InstanceLoading,
  InstanceQueued,
  InstanceReady,
  InstanceStarting,
  InstanceStopped,
  InstanceStopping,
  ReplaceUnloadDone,
  ReplaceUnloadNotStarted,
  ReplaceUnloadStarted,
  type Instance,
  type InstanceReplaces,
  type InstanceState,
} from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { fakeInstance } from "../../test/fakeDaemon";
import { cancelNoteOf, replacedBy, replacedNoteOf, startBody, type LoadInput } from "./swap";

const t: Translate = (key, vars) => translate(key, false, vars);

/** An instance with invented values. */
function instance(id: string, model: string, state: InstanceState, modelName = "Prev 3B"): Instance {
  return fakeInstance({ id, model, model_name: modelName, state });
}

/** A load with the given replacement. Invented values. */
function load(overrides: Partial<LoadInput> = {}): LoadInput {
  return { model: "next-9b", name: "Next 9B", replaces: null, replacePinned: false, ...overrides };
}

/** The replaced model of a queued load, with the state of its unload. */
function replaces(unload: string): InstanceReplaces {
  return { instance: "i-old", model: "prev-3b", model_name: "Prev 3B", unload };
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

describe("replacedNoteOf: the note follows the instance list", () => {
  it("says the old model is still loaded only while it is ready in the list", () => {
    expect(replacedNoteOf(t, replaces(ReplaceUnloadNotStarted), [instance("i-old", "prev-3b", InstanceReady)])).toBe(
      "Prev 3B is still loaded.",
    );
  });

  it("says nothing when a person unloaded the old model during the wait", () => {
    expect(replacedNoteOf(t, replaces(ReplaceUnloadNotStarted), [instance("i-old", "prev-3b", InstanceStopped)])).toBeNull();
    expect(replacedNoteOf(t, replaces(ReplaceUnloadNotStarted), [])).toBeNull();
  });

  it("says that the unload began, and nothing more, while the old model stops", () => {
    expect(replacedNoteOf(t, replaces(ReplaceUnloadStarted), [instance("i-old", "prev-3b", InstanceStopping)])).toBe(
      "Spork began to unload Prev 3B.",
    );
  });

  it("says nothing about a started unload once the old model has ended, and never says it was unloaded", () => {
    expect(replacedNoteOf(t, replaces(ReplaceUnloadStarted), [instance("i-old", "prev-3b", InstanceStopped)])).toBeNull();
  });

  it("says no model is loaded only after a done unload, while no instance is active", () => {
    expect(replacedNoteOf(t, replaces(ReplaceUnloadDone), [instance("i-old", "prev-3b", InstanceStopped)])).toBe(
      "Prev 3B was unloaded for this load, so no model is loaded.",
    );
  });

  it("says nothing about no model once another model is loaded again", () => {
    expect(
      replacedNoteOf(t, replaces(ReplaceUnloadDone), [
        instance("i-old", "prev-3b", InstanceStopped),
        instance("i-again", "prev-3b", InstanceReady),
      ]),
    ).toBeNull();
  });
});

describe("cancelNoteOf: the note of a cancel", () => {
  /** The answer of a cancel of the load of Next 9B. */
  function answerOf(state: InstanceState, extra: Partial<Instance> = {}): Instance {
    return { ...instance("i-new", "next-9b", state, "Next 9B"), ...extra };
  }

  it("says that the model is loaded when the answer is ready and the list is ready", () => {
    expect(cancelNoteOf(t, answerOf(InstanceReady), [instance("i-new", "next-9b", InstanceReady, "Next 9B")])).toBe(
      "Next 9B is loaded. The load was not canceled.",
    );
  });

  it("says that the model is loading and names Unload when the answer is loading and the list is loading", () => {
    expect(cancelNoteOf(t, answerOf(InstanceLoading), [instance("i-new", "next-9b", InstanceLoading, "Next 9B")])).toBe(
      "Next 9B is loading. The load was not canceled. To stop it, select Unload.",
    );
  });

  it("says that the model is loading when the list says starting", () => {
    expect(cancelNoteOf(t, answerOf(InstanceLoading), [instance("i-new", "next-9b", InstanceStarting, "Next 9B")])).toBe(
      "Next 9B is loading. The load was not canceled. To stop it, select Unload.",
    );
  });

  it("says that the model is loaded when the answer is loading and the list is ready", () => {
    expect(cancelNoteOf(t, answerOf(InstanceLoading), [instance("i-new", "next-9b", InstanceReady, "Next 9B")])).toBe(
      "Next 9B is loaded. The load was not canceled.",
    );
  });

  it("says nothing when the list no longer shows a ready or loading model", () => {
    for (const listed of [InstanceQueued, InstanceStopping, InstanceStopped]) {
      expect(cancelNoteOf(t, answerOf(InstanceReady), [instance("i-new", "next-9b", listed, "Next 9B")])).toBeNull();
    }
    expect(cancelNoteOf(t, answerOf(InstanceReady), [])).toBeNull();
  });

  it("says the old model is still loaded when a cancel that stopping answers leaves it ready", () => {
    expect(
      cancelNoteOf(t, answerOf(InstanceStopping, { replaces: replaces(ReplaceUnloadNotStarted) }), [
        instance("i-old", "prev-3b", InstanceReady),
      ]),
    ).toBe("Prev 3B is still loaded.");
  });

  it("reads the note of a failed or stopped answer from the replaced model", () => {
    expect(
      cancelNoteOf(t, answerOf(InstanceFailed, { replaces: replaces(ReplaceUnloadNotStarted) }), [
        instance("i-old", "prev-3b", InstanceReady),
      ]),
    ).toBe("Prev 3B is still loaded.");
    expect(
      cancelNoteOf(t, answerOf(InstanceStopped, { replaces: replaces(ReplaceUnloadDone) }), [
        instance("i-old", "prev-3b", InstanceStopped),
      ]),
    ).toBe("Prev 3B was unloaded for this load, so no model is loaded.");
    expect(cancelNoteOf(t, answerOf(InstanceStopped), [])).toBeNull();
  });

  it("says that the load was not canceled when the answer is queued and the unload has started or is done", () => {
    for (const unload of [ReplaceUnloadStarted, ReplaceUnloadDone]) {
      expect(cancelNoteOf(t, answerOf(InstanceQueued, { replaces: replaces(unload) }), [instance("i-new", "next-9b", InstanceQueued, "Next 9B")])).toBe(
        "Spork unloads Prev 3B, then loads Next 9B. The load was not canceled.",
      );
    }
  });

  it("says that the model is loading when the answer is queued past its unload and the list is loading", () => {
    expect(
      cancelNoteOf(t, answerOf(InstanceQueued, { replaces: replaces(ReplaceUnloadStarted) }), [
        instance("i-new", "next-9b", InstanceLoading, "Next 9B"),
      ]),
    ).toBe("Next 9B is loading. The load was not canceled. To stop it, select Unload.");
  });

  it("says that the model is loaded when the answer is queued past its unload and the list is ready", () => {
    expect(
      cancelNoteOf(t, answerOf(InstanceQueued, { replaces: replaces(ReplaceUnloadStarted) }), [
        instance("i-new", "next-9b", InstanceReady, "Next 9B"),
      ]),
    ).toBe("Next 9B is loaded. The load was not canceled.");
  });

  it("says nothing for a queued answer past its unload when the list no longer shows the load queued", () => {
    for (const listed of [InstanceFailed, InstanceStopped]) {
      expect(
        cancelNoteOf(t, answerOf(InstanceQueued, { replaces: replaces(ReplaceUnloadStarted) }), [
          instance("i-new", "next-9b", listed, "Next 9B"),
        ]),
      ).toBeNull();
    }
    expect(cancelNoteOf(t, answerOf(InstanceQueued, { replaces: replaces(ReplaceUnloadDone) }), [])).toBeNull();
  });

  it("reads the replacement from the list before the answer", () => {
    const listed = { ...instance("i-new", "next-9b", InstanceStopped, "Next 9B"), replaces: replaces(ReplaceUnloadDone) };
    expect(
      cancelNoteOf(t, answerOf(InstanceStopping, { replaces: replaces(ReplaceUnloadNotStarted) }), [
        listed,
        instance("i-old", "prev-3b", InstanceStopped),
      ]),
    ).toBe("Prev 3B was unloaded for this load, so no model is loaded.");
  });
});

describe("a load with a recipe", () => {
  it("names the recipe and sends no options", () => {
    expect(startBody(load({ recipe: "long", options: { context_length: 4096 } }))).toEqual({
      model: "next-9b",
      recipe: "long",
    });
  });

  it("replaces the ready instance of the same model, which a load of the same model without a recipe keeps", () => {
    expect(replacedBy([instance("a", "same", "ready")], "same", true)).toEqual({ id: "a", name: "Prev 3B" });
    expect(replacedBy([instance("a", "same", "ready")], "same")).toBeNull();
  });
});
