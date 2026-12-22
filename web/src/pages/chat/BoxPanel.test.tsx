import { fireEvent, render, screen } from "@testing-library/react";
import { createRef, type RefObject } from "react";
import { describe, expect, test, vi } from "vitest";

import { BoxPanel } from "./BoxPanel";

// A button that opens the panel, and a button outside both.
function Harness({
  onClose,
  role = "dialog",
  parentKey = vi.fn(),
}: {
  readonly onClose: (returnFocus: boolean) => void;
  readonly role?: "dialog" | "menu";
  readonly parentKey?: () => void;
}) {
  const trigger: RefObject<HTMLButtonElement | null> = createRef<HTMLButtonElement>();
  return (
    <div onKeyDown={parentKey}>
      <button ref={trigger} type="button">
        Open
      </button>
      <button type="button">Outside</button>
      <BoxPanel id="panel" label="Panel" role={role} side="end" trigger={trigger} onClose={onClose}>
        <button type="button">Inside</button>
      </BoxPanel>
    </div>
  );
}

describe("BoxPanel", () => {
  test("Escape closes and asks for the focus back, and the key does not reach a handler of the parent", () => {
    const onClose = vi.fn();
    const parentKey = vi.fn();
    render(<Harness onClose={onClose} parentKey={parentKey} />);

    fireEvent.keyDown(screen.getByRole("button", { name: "Inside" }), { key: "Escape" });

    expect(onClose).toHaveBeenCalledWith(true);
    expect(parentKey).not.toHaveBeenCalled();
  });

  test("a press outside closes without the focus; a press on the button or in the panel does not close", () => {
    const onClose = vi.fn();
    render(<Harness onClose={onClose} />);

    fireEvent.pointerDown(screen.getByRole("button", { name: "Open" }));
    fireEvent.pointerDown(screen.getByRole("dialog", { name: "Panel" }));
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.pointerDown(screen.getByRole("button", { name: "Outside" }));
    expect(onClose).toHaveBeenCalledWith(false);
  });

  test("focus that leaves the panel closes it; focus that goes to its button does not", () => {
    const onClose = vi.fn();
    render(<Harness onClose={onClose} />);
    const panel = screen.getByRole("dialog", { name: "Panel" });

    fireEvent.focusOut(panel, { relatedTarget: screen.getByRole("button", { name: "Open" }) });
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.focusOut(panel, { relatedTarget: screen.getByRole("button", { name: "Outside" }) });
    expect(onClose).toHaveBeenCalledWith(false);
  });

  test("the focused row is brought into view once the panel has its height", () => {
    // jsdom has no scrollIntoView. The test gives one, and takes it away again.
    const scroll = vi.fn();
    const original = HTMLElement.prototype.scrollIntoView;
    HTMLElement.prototype.scrollIntoView = scroll;
    try {
      render(
        <BoxPanel id="list" label="List" role="menu" side="end" trigger={createRef<HTMLButtonElement>()} onClose={vi.fn()}>
          <button type="button" role="menuitemradio" aria-checked="false">
            First
          </button>
          <button type="button" role="menuitemradio" aria-checked="true">
            Second
          </button>
        </BoxPanel>,
      );
      expect(scroll).toHaveBeenCalledWith({ block: "nearest" });
    } finally {
      HTMLElement.prototype.scrollIntoView = original;
    }
  });

  test("a dialog takes the focus itself, and a menu gives it to the checked row", () => {
    const { unmount } = render(<Harness onClose={vi.fn()} />);
    expect(screen.getByRole("dialog", { name: "Panel" })).toHaveFocus();
    unmount();

    render(
      <BoxPanel id="list" label="List" role="menu" side="start" trigger={createRef<HTMLButtonElement>()} onClose={vi.fn()}>
        <button type="button" role="menuitemradio" aria-checked="false">
          First
        </button>
        <button type="button" role="menuitemradio" aria-checked="true">
          Second
        </button>
      </BoxPanel>,
    );
    expect(screen.getByRole("menuitemradio", { name: "Second" })).toHaveFocus();
  });

  test("a menu with no row yet takes the focus itself, and keeps it when the rows come", () => {
    const { rerender } = render(
      <BoxPanel id="list" label="List" role="menu" side="start" trigger={createRef<HTMLButtonElement>()} onClose={vi.fn()}>
        <p>Reading the models.</p>
      </BoxPanel>,
    );
    expect(screen.getByRole("menu", { name: "List" })).toHaveFocus();

    rerender(
      <BoxPanel id="list" label="List" role="menu" side="start" trigger={createRef<HTMLButtonElement>()} onClose={vi.fn()}>
        <button type="button" role="menuitemradio" aria-checked="false">
          First
        </button>
      </BoxPanel>,
    );
    // The rows arrive after the focus went in: the list itself moves the focus to them (ModelPicker does it).
    expect(screen.getByRole("menu", { name: "List" })).toHaveFocus();
  });
});
