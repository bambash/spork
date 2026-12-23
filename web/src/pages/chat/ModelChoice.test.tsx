import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import { fakeInstance, fakeModel } from "../../test/fakeDaemon";
import { ModelList, chooseTarget, choiceName, type ModelRow } from "./ModelChoice";

const alpha = fakeInstance({ id: "i-alpha", state: "ready", model: "alpha", served_name: "alpha", model_name: "Alpha 1B" });
const bravo = fakeInstance({ id: "i-bravo", state: "ready", model: "bravo", served_name: "bravo", model_name: "Bravo 3B" });
const idle = fakeInstance({ id: "i-idle", state: "stopped", model: "idle", served_name: "idle", model_name: "Idle 7B" });
const loading = fakeInstance({ id: "i-load", state: "loading", model: "charlie", served_name: "charlie", model_name: "Charlie 2B" });

// The models of the machine. The fake model is demo-chat; the others are invented.
const modelA = { ...fakeModel, id: "alpha", name: "Alpha 1B" };
const modelB = { ...fakeModel, id: "bravo", name: "Bravo 3B" };
const modelC = { ...fakeModel, id: "charlie", name: "Charlie 2B" };
const everything = [modelA, modelB, modelC];

/** A row of the list, with the given parts. */
function row(id: string, name: string, extra: Partial<ModelRow> = {}): ModelRow {
  return { id, name, chosen: false, badge: null, facts: [], blocked: null, locked: false, load: null, ...extra };
}

describe("chooseTarget", () => {
  test("a load that runs takes the next message before the chosen model", () => {
    expect(chooseTarget([alpha, loading], { id: "alpha", load: null }, "", everything)).toEqual({ kind: "loading", instance: loading });
  });

  test("the chosen model wins while it is ready", () => {
    expect(chooseTarget([alpha, bravo], { id: "bravo", load: null }, "Alpha 1B", everything)).toEqual({ kind: "ready", instance: bravo });
  });

  test("a chosen model that was not loaded at its choice starts a load, even while another model is ready", () => {
    expect(chooseTarget([alpha], { id: "charlie", load: modelC }, "Alpha 1B", everything)).toEqual({ kind: "load", model: modelC });
  });

  test("a chosen model that is ready wins over its own pending load", () => {
    expect(chooseTarget([alpha, bravo], { id: "bravo", load: modelB }, "", everything)).toEqual({ kind: "ready", instance: bravo });
  });

  test("a chosen loaded model that is unloaded later gives way to the model of the last message, with no load", () => {
    expect(chooseTarget([alpha, bravo, idle], { id: "idle", load: null }, "Bravo 3B", everything)).toEqual({ kind: "ready", instance: bravo });
  });

  test("with no choice, the model of the last message is used", () => {
    expect(chooseTarget([alpha, bravo], null, "Bravo 3B", everything)).toEqual({ kind: "ready", instance: bravo });
  });

  test("with no choice and no message, the first ready model is used, and a model that is not ready never is", () => {
    expect(chooseTarget([idle, alpha, bravo], null, "", everything)).toEqual({ kind: "ready", instance: alpha });
  });

  test("nothing ready and nothing chosen: the model of the last message is the choice, and only a send loads it", () => {
    expect(chooseTarget([idle], null, "Bravo 3B", everything)).toEqual({ kind: "load", model: modelB });
  });

  test("nothing ready: a model with no name match is the newest one that answered before", () => {
    const answered = fakeInstance({ id: "i-old", state: "stopped", model: "charlie", model_name: "Charlie 2B", ready_at: "2026-01-01T00:00:03Z" });
    expect(chooseTarget([answered], null, "", everything)).toEqual({ kind: "load", model: modelC });
  });

  test("nothing ready: with two loadable models and no name match, no model is chosen", () => {
    expect(chooseTarget([], null, "", [modelA, modelB])).toEqual({ kind: "none" });
  });

  test("nothing ready: the only loadable model is the choice", () => {
    expect(chooseTarget([], null, "", [modelA])).toEqual({ kind: "load", model: modelA });
  });

  test("a draft model is not the only loadable model", () => {
    const draft = { ...modelB, kind: "draft" as const };
    expect(chooseTarget([], null, "", [modelA, draft])).toEqual({ kind: "load", model: modelA });
  });

  test("with the models not read, nothing is chosen while nothing is ready", () => {
    expect(chooseTarget([], null, "", undefined)).toEqual({ kind: "none" });
  });

  test("a model with a name that two models share gives no choice", () => {
    const twin = { ...modelB, name: "Alpha 1B" };
    expect(chooseTarget([], null, "Alpha 1B", [modelA, twin])).toEqual({ kind: "none" });
  });
});

describe("choiceName", () => {
  test("names the model of each choice, or none", () => {
    expect(choiceName({ kind: "ready", instance: bravo })).toBe("Bravo 3B");
    expect(choiceName({ kind: "loading", instance: loading })).toBe("Charlie 2B");
    expect(choiceName({ kind: "load", model: modelA })).toBe("Alpha 1B");
    expect(choiceName({ kind: "none" })).toBeNull();
  });
});

describe("ModelList", () => {
  test("arrows, Home and End move between the rows and the link, and a choice gives the row", async () => {
    const user = userEvent.setup();
    const onChoose = vi.fn();
    const rows = [row("alpha", "Alpha 1B", { chosen: true }), row("bravo", "Bravo 3B")];
    render(
      <ModelList rows={rows} line={null} onChoose={onChoose}>
        <a role="menuitem" tabIndex={-1} href="/models">
          Open Models
        </a>
      </ModelList>,
    );
    const first = screen.getByRole("menuitemradio", { name: "Alpha 1B" });
    const second = screen.getByRole("menuitemradio", { name: "Bravo 3B" });
    const link = screen.getByRole("menuitem", { name: "Open Models" });
    expect(first).toHaveAttribute("aria-checked", "true");
    expect(second).toHaveAttribute("aria-checked", "false");

    first.focus();
    await user.keyboard("{ArrowDown}");
    expect(second).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(link).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(first).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(link).toHaveFocus();
    await user.keyboard("{Home}");
    expect(first).toHaveFocus();
    await user.keyboard("{End}");
    expect(link).toHaveFocus();

    await user.click(second);
    expect(onChoose).toHaveBeenCalledWith(rows[1]);
  });

  test("a row that cannot be chosen is off, names its reason, takes the focus, and does nothing when pressed", async () => {
    const user = userEvent.setup();
    const onChoose = vi.fn();
    const rows = [row("alpha", "Alpha 1B", { chosen: true }), row("big", "Big 40B", { blocked: "It does not fit in the free memory or disk space of this machine with its settings." })];
    render(<ModelList rows={rows} line="The other models load when you send. Alpha 1B is unloaded first." onChoose={onChoose} />);
    const big = screen.getByRole("menuitemradio", { name: "Big 40B" });

    expect(big).toHaveAttribute("aria-disabled", "true");
    expect(big).toHaveAccessibleDescription(/It does not fit in the free memory or disk space/);
    expect(big).toHaveAccessibleDescription(/Alpha 1B is unloaded first\./);

    screen.getByRole("menuitemradio", { name: "Alpha 1B" }).focus();
    await user.keyboard("{ArrowDown}");
    expect(big).toHaveFocus();
    await user.click(big);
    expect(onChoose).not.toHaveBeenCalled();
  });

  test("a row names its facts through its description", () => {
    render(<ModelList rows={[row("alpha", "Alpha 1B", { facts: ["6.1 GB", "Fits"] })]} line={null} onChoose={vi.fn()} />);
    expect(screen.getByRole("menuitemradio", { name: "Alpha 1B" })).toHaveAccessibleDescription("6.1 GB · Fits");
  });
});
