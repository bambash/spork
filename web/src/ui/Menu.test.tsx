import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import { Menu, type MenuItem } from "./Menu";

function choices(onSelect: () => void = vi.fn()): MenuItem[] {
  return [
    { id: "a", label: "Alpha", onSelect },
    { id: "b", label: "Beta", onSelect: vi.fn() },
    { id: "c", label: "Gamma", onSelect: vi.fn() },
  ];
}

// A box from top to bottom, 30 px wide from the left edge.
function rectOf(top: number, bottom: number): DOMRect {
  return {
    top,
    bottom,
    left: 0,
    right: 30,
    width: 30,
    height: bottom - top,
    x: 0,
    y: top,
    toJSON: () => ({}),
  } as DOMRect;
}

describe("Menu", () => {
  test("opens by its button, and the arrows, Home and End move the focus", async () => {
    const user = userEvent.setup();
    render(<Menu label="Actions for Soup" items={choices()} />);
    const button = screen.getByRole("button", { name: "Actions for Soup" });
    expect(button).toHaveAttribute("aria-expanded", "false");

    await user.click(button);
    expect(screen.getByRole("menu", { name: "Actions for Soup" })).toBeInTheDocument();
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("menuitem", { name: "Alpha" })).toHaveFocus();

    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "Beta" })).toHaveFocus();
    await user.keyboard("{End}");
    expect(screen.getByRole("menuitem", { name: "Gamma" })).toHaveFocus();
    await user.keyboard("{Home}");
    expect(screen.getByRole("menuitem", { name: "Alpha" })).toHaveFocus();
  });

  test("the arrows loop at both ends", async () => {
    const user = userEvent.setup();
    render(<Menu label="Actions" items={choices()} />);
    await user.click(screen.getByRole("button", { name: "Actions" }));

    await user.keyboard("{ArrowUp}");
    expect(screen.getByRole("menuitem", { name: "Gamma" })).toHaveFocus();
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitem", { name: "Alpha" })).toHaveFocus();
  });

  test("Escape closes the list, gives the focus to the button, and does not reach a dialog around it", async () => {
    const user = userEvent.setup();
    const outer = vi.fn();
    render(
      <dialog open aria-label="Drawer" onKeyDown={outer}>
        <Menu label="Actions" items={choices()} />
      </dialog>,
    );
    const button = screen.getByRole("button", { name: "Actions" });
    await user.click(button);
    await user.keyboard("{Escape}");

    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(button).toHaveFocus();
    expect(screen.getByRole("dialog", { name: "Drawer" })).toBeInTheDocument();
    expect(outer).not.toHaveBeenCalled();
  });

  test("a choice closes the list, gives the focus to the button, and runs once", async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(<Menu label="Actions" items={choices(onSelect)} />);
    const button = screen.getByRole("button", { name: "Actions" });
    await user.click(button);

    await user.click(screen.getByRole("menuitem", { name: "Alpha" }));

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(button).toHaveFocus();
  });

  test("a press outside closes the list", async () => {
    const user = userEvent.setup();
    render(
      <>
        <p>Elsewhere</p>
        <Menu label="Actions" items={choices()} />
      </>,
    );
    await user.click(screen.getByRole("button", { name: "Actions" }));
    expect(screen.getByRole("menu")).toBeInTheDocument();

    await user.click(screen.getByText("Elsewhere"));

    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  test("a scroll that keeps the button in the window keeps the list open", async () => {
    const user = userEvent.setup();
    render(<Menu label="Actions" items={choices()} />);
    await user.click(screen.getByRole("button", { name: "Actions" }));

    act(() => window.dispatchEvent(new Event("scroll")));

    expect(screen.getByRole("menu", { name: "Actions" })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Alpha" })).toHaveFocus();
  });

  test("a scroll that takes the button out of the window closes the list", async () => {
    const user = userEvent.setup();
    render(<Menu label="Actions" items={choices()} />);
    const button = screen.getByRole("button", { name: "Actions" });
    await user.click(button);
    vi.spyOn(button, "getBoundingClientRect").mockReturnValue({
      top: -60,
      bottom: -30,
      left: 0,
      right: 30,
      width: 30,
      height: 30,
      x: 0,
      y: -60,
      toJSON: () => ({}),
    });

    act(() => window.dispatchEvent(new Event("scroll")));

    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  test.each<[string, boolean]>([
    ["a plain page", false],
    ["a dialog", true],
  ])("a scroll that takes the button out of its scrolling box closes the list, on %s", async (_name, inDialog) => {
    const user = userEvent.setup();
    const menu = <Menu label="Actions" items={choices()} />;
    render(
      inDialog ? (
        <dialog open aria-label="Drawer">
          <div data-testid="box" style={{ overflowY: "auto" }}>
            {menu}
          </div>
        </dialog>
      ) : (
        <div data-testid="box" style={{ overflowY: "auto" }}>
          {menu}
        </div>
      ),
    );
    const box = screen.getByTestId("box");
    const button = screen.getByRole("button", { name: "Actions" });
    vi.spyOn(box, "getBoundingClientRect").mockReturnValue(rectOf(100, 300));
    await user.click(button);
    vi.spyOn(button, "getBoundingClientRect").mockReturnValue(rectOf(40, 70));

    fireEvent.scroll(box);

    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  test("a scroll that leaves a part of the button in its scrolling box keeps the list open", async () => {
    const user = userEvent.setup();
    render(
      <div data-testid="box" style={{ overflowY: "auto" }}>
        <Menu label="Actions" items={choices()} />
      </div>,
    );
    const box = screen.getByTestId("box");
    const button = screen.getByRole("button", { name: "Actions" });
    vi.spyOn(box, "getBoundingClientRect").mockReturnValue(rectOf(100, 300));
    await user.click(button);
    vi.spyOn(button, "getBoundingClientRect").mockReturnValue(rectOf(80, 110));

    fireEvent.scroll(box);

    expect(screen.getByRole("menu", { name: "Actions" })).toBeInTheDocument();
  });

  test("Tab closes the list and moves the focus on from the button", async () => {
    const user = userEvent.setup();
    render(
      <>
        <Menu label="Actions" items={choices()} />
        <button type="button">After</button>
      </>,
    );
    await user.click(screen.getByRole("button", { name: "Actions" }));
    await user.keyboard("{Tab}");

    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
  });
});
