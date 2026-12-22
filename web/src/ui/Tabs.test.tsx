import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import { Tabs, nextTab, type TabItem } from "./Tabs";

const tabs: readonly TabItem[] = [
  { id: "details", label: "Details", content: <p>The details</p> },
  { id: "recipe", label: "Recipe", content: <p>The recipe</p> },
  { id: "logs", label: "Logs", content: <p>The logs</p>, disabled: true },
  { id: "bench", label: "Benchmarks", content: <p>The benchmarks</p> },
];

describe("nextTab", () => {
  test.each([
    ["ArrowRight", "details", "recipe"],
    ["ArrowRight", "recipe", "bench"],
    ["ArrowRight", "bench", "details"],
    ["ArrowLeft", "details", "bench"],
    ["ArrowLeft", "bench", "recipe"],
    ["Home", "bench", "details"],
    ["End", "details", "bench"],
  ])("%s from %s goes to %s", (key, from, to) => {
    expect(nextTab(tabs, from, key)?.id).toBe(to);
  });

  test("ignores other keys", () => {
    expect(nextTab(tabs, "details", "Enter")).toBeUndefined();
    expect(nextTab(tabs, "details", "ArrowDown")).toBeUndefined();
  });

  test("returns nothing when no tab can open", () => {
    const none = tabs.map((tab) => ({ ...tab, disabled: true }));
    expect(nextTab(none, "details", "ArrowRight")).toBeUndefined();
  });
});

describe("Tabs", () => {
  test("opens the first tab and names the set", () => {
    render(<Tabs label="Model" tabs={tabs} />);
    expect(screen.getByRole("tablist", { name: "Model" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Details" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel", { name: "Details" })).toHaveTextContent("The details");
    expect(screen.queryByText("The recipe")).not.toBeInTheDocument();
  });

  test("ties each tab to its panel", () => {
    render(<Tabs label="Model" tabs={tabs} />);
    const tab = screen.getByRole("tab", { name: "Details" });
    const panel = screen.getByRole("tabpanel", { name: "Details" });
    expect(tab).toHaveAttribute("aria-controls", panel.id);
    expect(panel).toHaveAttribute("aria-labelledby", tab.id);
  });

  test("keeps one tab in the tab order", () => {
    render(<Tabs label="Model" tabs={tabs} />);
    const order = screen.getAllByRole("tab").map((tab) => tab.tabIndex);
    expect(order).toEqual([0, -1, -1, -1]);
  });

  test("opens a tab on a click", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Tabs label="Model" tabs={tabs} onChange={onChange} />);
    await user.click(screen.getByRole("tab", { name: "Recipe" }));
    expect(onChange).toHaveBeenCalledWith("recipe", "press");
    expect(screen.getByRole("tabpanel", { name: "Recipe" })).toHaveTextContent("The recipe");
    expect(screen.getByRole("tab", { name: "Recipe" })).toHaveAttribute("tabindex", "0");
    expect(screen.getByRole("tab", { name: "Details" })).toHaveAttribute("tabindex", "-1");
  });

  test("says whether a press or a key opened the tab", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Tabs label="Model" tabs={tabs} onChange={onChange} />);
    await user.click(screen.getByRole("tab", { name: "Recipe" }));
    expect(onChange).toHaveBeenLastCalledWith("recipe", "press");

    await user.keyboard("{ArrowRight}");
    expect(onChange).toHaveBeenLastCalledWith("bench", "key");
    await user.keyboard("{Home}");
    expect(onChange).toHaveBeenLastCalledWith("details", "key");
    await user.keyboard("{End}");
    expect(onChange).toHaveBeenLastCalledWith("bench", "key");
    await user.keyboard("{ArrowLeft}");
    expect(onChange).toHaveBeenLastCalledWith("recipe", "key");
  });

  test("moves with the arrow keys, skips a disabled tab and wraps", async () => {
    const user = userEvent.setup();
    render(<Tabs label="Model" tabs={tabs} />);
    await user.click(screen.getByRole("tab", { name: "Details" }));

    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "Recipe" })).toHaveFocus();
    expect(screen.getByRole("tab", { name: "Recipe" })).toHaveAttribute("aria-selected", "true");

    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "Benchmarks" })).toHaveFocus();

    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "Details" })).toHaveFocus();

    await user.keyboard("{ArrowLeft}");
    expect(screen.getByRole("tab", { name: "Benchmarks" })).toHaveFocus();
    expect(screen.getByRole("tabpanel", { name: "Benchmarks" })).toHaveTextContent(
      "The benchmarks",
    );
  });

  test("moves to the ends with Home and End", async () => {
    const user = userEvent.setup();
    render(<Tabs label="Model" tabs={tabs} defaultValue="recipe" />);
    await user.click(screen.getByRole("tab", { name: "Recipe" }));
    await user.keyboard("{End}");
    expect(screen.getByRole("tab", { name: "Benchmarks" })).toHaveFocus();
    await user.keyboard("{Home}");
    expect(screen.getByRole("tab", { name: "Details" })).toHaveFocus();
  });

  test("does not open a disabled tab", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Tabs label="Model" tabs={tabs} onChange={onChange} />);
    await user.click(screen.getByRole("tab", { name: "Logs" }));
    expect(onChange).not.toHaveBeenCalled();
    expect(screen.getByRole("tab", { name: "Details" })).toHaveAttribute("aria-selected", "true");
  });

  test("shows the tab the caller names", () => {
    const { rerender } = render(<Tabs label="Model" tabs={tabs} value="recipe" />);
    expect(screen.getByRole("tab", { name: "Recipe" })).toHaveAttribute("aria-selected", "true");
    rerender(<Tabs label="Model" tabs={tabs} value="bench" />);
    expect(screen.getByRole("tabpanel", { name: "Benchmarks" })).toBeInTheDocument();
  });

  test("falls back to the first tab that can open", () => {
    render(<Tabs label="Model" tabs={tabs} value="logs" />);
    expect(screen.getByRole("tab", { name: "Details" })).toHaveAttribute("aria-selected", "true");
  });
});

describe("a tab that a tap opens", () => {
  test("keeps the focus on the pressed tab when the browser does not focus a click", () => {
    const onChange = vi.fn();
    render(<Tabs label="Model" tabs={tabs} onChange={onChange} />);
    // fireEvent.click sends the click without the focus, as WebKit does for a button.
    fireEvent.click(screen.getByRole("tab", { name: "Recipe" }));
    expect(onChange).toHaveBeenCalledWith("recipe", "press");
    expect(screen.getByRole("tab", { name: "Recipe" })).toHaveFocus();
  });
});
