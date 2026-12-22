import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import { fakeInstance } from "../../test/fakeDaemon";
import { ModelList, chooseTarget, modelRows } from "./ModelChoice";

const alpha = fakeInstance({ id: "i-alpha", state: "ready", served_name: "alpha", model_name: "Alpha 1B" });
const bravo = fakeInstance({ id: "i-bravo", state: "ready", served_name: "bravo", model_name: "Bravo 3B" });
const idle = fakeInstance({ id: "i-idle", state: "stopped", served_name: "idle", model_name: "Idle 7B" });

describe("modelRows", () => {
  test("modelRows holds the ready models in order and marks the target", () => {
    expect(modelRows([alpha, idle, bravo], bravo)).toEqual([
      { id: "alpha", name: "Alpha 1B", chosen: false },
      { id: "bravo", name: "Bravo 3B", chosen: true },
    ]);
  });

  test("modelRows is empty without a target", () => {
    expect(modelRows([alpha, bravo], null)).toEqual([]);
  });
});

describe("ModelList", () => {
  test("arrows, Home and End move in the list, and a choice reports the served name", async () => {
    const user = userEvent.setup();
    const onChoose = vi.fn();
    const rows = modelRows([alpha, bravo], alpha);
    render(<ModelList rows={rows} onChoose={onChoose} />);
    const first = screen.getByRole("menuitemradio", { name: "Alpha 1B" });
    const second = screen.getByRole("menuitemradio", { name: "Bravo 3B" });
    expect(first).toHaveAttribute("aria-checked", "true");
    expect(second).toHaveAttribute("aria-checked", "false");

    first.focus();
    await user.keyboard("{ArrowDown}");
    expect(second).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(first).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(second).toHaveFocus();
    await user.keyboard("{Home}");
    expect(first).toHaveFocus();
    await user.keyboard("{End}");
    expect(second).toHaveFocus();

    await user.click(second);
    expect(onChoose).toHaveBeenCalledWith("bravo");
  });
});

describe("chooseTarget", () => {
  test("the chosen model wins while it is ready", () => {
    expect(chooseTarget([alpha, bravo], "bravo", "Alpha 1B")?.served_name).toBe("bravo");
  });

  test("a chosen model that is no longer ready gives way to the model of the last reply", () => {
    expect(chooseTarget([alpha, bravo, idle], "idle", "Bravo 3B")?.served_name).toBe("bravo");
  });

  test("with no choice, the model of the last reply is used", () => {
    expect(chooseTarget([alpha, bravo], null, "Bravo 3B")?.served_name).toBe("bravo");
  });

  test("with no choice and no reply, the first ready model is used, and a model that is not ready never is", () => {
    expect(chooseTarget([idle, alpha, bravo], null, "")?.served_name).toBe("alpha");
    expect(chooseTarget([idle], "idle", "Idle 7B")).toBeNull();
  });
});
