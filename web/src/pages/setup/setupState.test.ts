import { describe, expect, test } from "vitest";

import type { SetupState } from "../../api/types.gen";
import type { FirstStep, FirstStepsView } from "../home/firstStepsData";
import { inviteShows, markDismissed, markFinished, markReplied, skippedOf, withSkipped } from "./setupState";

const empty: SetupState = { dismissed: false, finished: false, replied: false, skipped: [], updated_at: null };

/** A view of the first steps with the engine and the model done or not. */
function stepsView(engineDone: boolean, modelDone: boolean): FirstStepsView {
  const step = (id: "engine" | "model", done: boolean): FirstStep => ({
    id, state: done ? "done" : "next", title: "home.start.title", detail: { key: "home.start.title" },
  });
  return { kind: "steps", steps: [step("engine", engineDone), step("model", modelDone)] };
}

describe("inviteShows", () => {
  test("shows on a first run that is not dismissed", () => {
    expect(inviteShows(stepsView(false, false), empty)).toBe(true);
    expect(inviteShows(stepsView(true, false), empty)).toBe(true);
  });

  test("never shows with an engine and a model", () => {
    expect(inviteShows(stepsView(true, true), empty)).toBe(false);
  });

  test("does not show when dismissed, or when finished", () => {
    expect(inviteShows(stepsView(false, false), { ...empty, dismissed: true })).toBe(false);
    expect(inviteShows(stepsView(false, false), { ...empty, finished: true })).toBe(false);
  });

  test("in demo mode shows until dismissed or finished", () => {
    expect(inviteShows({ kind: "hidden" }, empty)).toBe(true);
    expect(inviteShows({ kind: "hidden" }, { ...empty, dismissed: true })).toBe(false);
    expect(inviteShows({ kind: "hidden" }, { ...empty, finished: true })).toBe(false);
  });

  test("a pending or failed read shows no invite", () => {
    expect(inviteShows(stepsView(false, false), undefined)).toBe(false);
    expect(inviteShows({ kind: "loading" }, empty)).toBe(false);
    expect(inviteShows({ kind: "failed" }, empty)).toBe(false);
  });
});

describe("the changes", () => {
  test("withSkipped adds a step in step order and keeps the rest", () => {
    expect(withSkipped("engine", true)({ ...empty, replied: true, skipped: ["load"] })).toEqual({
      dismissed: false,
      finished: false,
      replied: true,
      skipped: ["engine", "load"],
    });
  });

  test("withSkipped false takes the step out", () => {
    expect(withSkipped("load", false)({ ...empty, skipped: ["engine", "load"] }).skipped).toEqual(["engine"]);
  });

  test("skippedOf leaves out a name it does not know", () => {
    expect(skippedOf({ ...empty, skipped: ["model", "later"] })).toEqual(["model"]);
    expect(skippedOf(undefined)).toEqual([]);
  });

  test("markDismissed, markFinished and markReplied keep the other choices", () => {
    expect(markDismissed({ ...empty, skipped: ["engine"] })).toEqual({
      dismissed: true,
      finished: false,
      replied: false,
      skipped: ["engine"],
    });
    expect(markFinished(empty).finished).toBe(true);
    expect(markReplied(empty).replied).toBe(true);
  });
});
