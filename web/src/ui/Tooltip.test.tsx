import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { Dialog } from "./Dialog";
import { TOOLTIP_DELAY_MS, Tooltip } from "./Tooltip";

interface SampleProps {
  readonly role?: "description" | "label";
  readonly disabled?: boolean;
}

function Sample({ role, disabled = false }: SampleProps) {
  return (
    <Tooltip text="Copies the command line" disabled={disabled} {...(role ? { role } : {})}>
      <button type="button">Copy</button>
    </Tooltip>
  );
}

describe("Tooltip", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  test("is not shown at rest", () => {
    render(<Sample />);
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
  });

  test("shows at once when the control takes the focus, and hides on blur", () => {
    render(<Sample />);
    const button = screen.getByRole("button", { name: "Copy" });
    fireEvent.focus(button);
    expect(screen.getByRole("tooltip", { hidden: true })).toHaveTextContent(
      "Copies the command line",
    );
    fireEvent.blur(button);
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
  });

  test("shows for the pointer after a short delay", () => {
    render(<Sample />);
    const button = screen.getByRole("button", { name: "Copy" });
    fireEvent.pointerEnter(button);
    act(() => {
      vi.advanceTimersByTime(TOOLTIP_DELAY_MS - 1);
    });
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.getByRole("tooltip", { hidden: true })).toBeInTheDocument();
  });

  test("does not show when the pointer leaves before the delay ends", () => {
    render(<Sample />);
    const button = screen.getByRole("button", { name: "Copy" });
    fireEvent.pointerEnter(button);
    fireEvent.pointerLeave(button);
    act(() => {
      vi.advanceTimersByTime(TOOLTIP_DELAY_MS * 2);
    });
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
  });

  test("hides on Escape", () => {
    render(<Sample />);
    const button = screen.getByRole("button", { name: "Copy" });
    fireEvent.focus(button);
    fireEvent.keyDown(button, { key: "Escape" });
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
  });

  test("hides on Escape when the pointer shows it and the focus is elsewhere", () => {
    render(
      <>
        <Sample />
        <input aria-label="Alias" />
      </>,
    );
    const field = screen.getByRole("textbox", { name: "Alias" });
    field.focus();
    fireEvent.pointerEnter(screen.getByRole("button", { name: "Copy" }));
    act(() => {
      vi.advanceTimersByTime(TOOLTIP_DELAY_MS);
    });
    expect(screen.getByRole("tooltip", { hidden: true })).toBeInTheDocument();

    fireEvent.keyDown(field, { key: "Escape" });
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
  });

  test("keeps the Escape that hides it from everything else, and only that one", () => {
    const onKeyDown = vi.fn();
    render(
      <div onKeyDown={onKeyDown}>
        <Sample />
      </div>,
    );
    const button = screen.getByRole("button", { name: "Copy" });
    fireEvent.focus(button);

    // fireEvent returns false when a handler prevented the default action.
    expect(fireEvent.keyDown(button, { key: "Escape" })).toBe(false);
    expect(onKeyDown).not.toHaveBeenCalled();

    // The tooltip is hidden now, so the next Escape belongs to the page.
    expect(fireEvent.keyDown(button, { key: "Escape" })).toBe(true);
    expect(onKeyDown).toHaveBeenCalledTimes(1);
  });

  test("leaves every other key alone while it shows", () => {
    const onKeyDown = vi.fn();
    render(
      <div onKeyDown={onKeyDown}>
        <Sample />
      </div>,
    );
    const button = screen.getByRole("button", { name: "Copy" });
    fireEvent.focus(button);
    expect(fireEvent.keyDown(button, { key: "Enter" })).toBe(true);
    expect(onKeyDown).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("tooltip", { hidden: true })).toBeInTheDocument();
  });

  test("stays while the pointer moves from the control onto the text", () => {
    render(<Sample />);
    const button = screen.getByRole("button", { name: "Copy" });
    fireEvent.pointerEnter(button);
    act(() => {
      vi.advanceTimersByTime(TOOLTIP_DELAY_MS);
    });
    const bubble = screen.getByRole("tooltip", { hidden: true });

    fireEvent.pointerOut(button, { relatedTarget: bubble });
    fireEvent.pointerOver(bubble, { relatedTarget: button });
    expect(screen.getByRole("tooltip", { hidden: true })).toBeInTheDocument();

    fireEvent.pointerOut(bubble, { relatedTarget: document.body });
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
  });

  test("hides when the pointer leaves the control for the page", () => {
    render(<Sample />);
    const button = screen.getByRole("button", { name: "Copy" });
    fireEvent.pointerEnter(button);
    act(() => {
      vi.advanceTimersByTime(TOOLTIP_DELAY_MS);
    });
    fireEvent.pointerOut(button, { relatedTarget: document.body });
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
  });

  test("puts its text at the end of the page", () => {
    render(<Sample />);
    fireEvent.focus(screen.getByRole("button", { name: "Copy" }));
    expect(screen.getByRole("tooltip", { hidden: true }).parentElement).toBe(document.body);
  });

  test("stays with the control when the page scrolls", () => {
    render(<Sample />);
    fireEvent.focus(screen.getByRole("button", { name: "Copy" }));
    fireEvent.scroll(window);
    expect(screen.getByRole("tooltip", { hidden: true })).toBeInTheDocument();
  });

  test("keeps the bubble left of the scroll bar", () => {
    // The window is 1280 px wide with a 15 px scroll bar: the page has 1265 px.
    const innerWidth = window.innerWidth;
    window.innerWidth = 1280;
    Object.defineProperty(document.documentElement, "clientWidth", { configurable: true, value: 1265 });
    const rect = (left: number, width: number, height: number): DOMRect =>
      ({ left, top: 100, width, height, right: left + width, bottom: 100 + height, x: left, y: 100, toJSON: () => ({}) }) as DOMRect;
    const measure = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      return this.getAttribute("role") === "tooltip" ? rect(0, 200, 40) : rect(1230, 32, 32);
    });
    try {
      render(<Sample />);
      fireEvent.focus(screen.getByRole("button", { name: "Copy" }));
      // The bubble ends 8 px before the edge of the page without the scroll bar: 1265 - 200 - 8.
      expect(screen.getByRole("tooltip", { hidden: true }).style.left).toBe("1057px");
    } finally {
      measure.mockRestore();
      delete (document.documentElement as { clientWidth?: number }).clientWidth;
      window.innerWidth = innerWidth;
    }
  });

  test("describes the control for a screen reader, shown or not", () => {
    render(<Sample />);
    expect(screen.getByRole("button", { name: "Copy" })).toHaveAccessibleDescription(
      "Copies the command line",
    );
  });

  test("adds no description when its text is already the name of the control", () => {
    render(<Sample role="label" />);
    expect(screen.getByRole("button", { name: "Copy" })).not.toHaveAttribute("aria-describedby");
  });

  test("puts the class of the caller on the box around the control", () => {
    render(
      <Tooltip text="Copies the command line" className="narrow">
        <button type="button">Copy</button>
      </Tooltip>,
    );
    expect(screen.getByRole("button", { name: "Copy" }).parentElement).toHaveClass("narrow");
  });

  describe("turned off", () => {
    test("shows nothing for the focus or the pointer, and describes nothing", () => {
      render(<Sample disabled />);
      const button = screen.getByRole("button", { name: "Copy" });
      expect(button).not.toHaveAttribute("aria-describedby");
      fireEvent.focus(button);
      expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
      fireEvent.blur(button);
      fireEvent.pointerEnter(button);
      act(() => {
        vi.advanceTimersByTime(TOOLTIP_DELAY_MS * 2);
      });
      expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
    });

    test("leaves Escape to the page", () => {
      const onKeyDown = vi.fn();
      render(
        <div onKeyDown={onKeyDown}>
          <Sample disabled />
        </div>,
      );
      const button = screen.getByRole("button", { name: "Copy" });
      fireEvent.focus(button);
      expect(fireEvent.keyDown(button, { key: "Escape" })).toBe(true);
      expect(onKeyDown).toHaveBeenCalledTimes(1);
    });

    test("goes away when it is turned off while it shows, and keeps the control", () => {
      const { rerender } = render(<Sample />);
      const button = screen.getByRole("button", { name: "Copy" });
      fireEvent.focus(button);
      expect(screen.getByRole("tooltip", { hidden: true })).toBeInTheDocument();
      rerender(<Sample disabled />);
      expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
      // The control is the same element, so it keeps the focus and its state.
      expect(screen.getByRole("button", { name: "Copy" })).toBe(button);
    });

    test("shows at once when it is turned on under the focus", () => {
      const { rerender } = render(<Sample disabled />);
      fireEvent.focus(screen.getByRole("button", { name: "Copy" }));
      expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
      rerender(<Sample />);
      expect(screen.getByRole("tooltip", { hidden: true })).toBeInTheDocument();
    });

    test("does not show after the pointer has left, when it is turned on later", () => {
      const { rerender } = render(<Sample disabled />);
      const button = screen.getByRole("button", { name: "Copy" });
      fireEvent.pointerEnter(button);
      act(() => {
        vi.advanceTimersByTime(TOOLTIP_DELAY_MS);
      });
      fireEvent.pointerOut(button, { relatedTarget: document.body });
      rerender(<Sample />);
      expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
    });
  });
});

describe("a tooltip inside a dialog", () => {
  function InDialog({ onClose }: { readonly onClose: () => void }) {
    return (
      <Dialog open onClose={onClose} title="Rename the model">
        <Sample />
      </Dialog>
    );
  }

  test("puts its text into the dialog, which the browser draws above the page", () => {
    render(<InDialog onClose={() => {}} />);
    fireEvent.focus(screen.getByRole("button", { name: "Copy" }));
    const bubble = screen.getByRole("tooltip", { hidden: true });
    expect(bubble.parentElement).toBe(screen.getByRole("dialog"));
  });

  test("shows for the close button of the dialog, inside the dialog", () => {
    render(<InDialog onClose={() => {}} />);
    fireEvent.focus(screen.getByRole("button", { name: "Close" }));
    const bubble = screen.getByRole("tooltip", { hidden: true });
    expect(bubble).toHaveTextContent("Close");
    expect(screen.getByRole("dialog")).toContainElement(bubble);
  });

  test("takes the first Escape for itself and leaves the second to the dialog", () => {
    const onClose = vi.fn();
    render(<InDialog onClose={onClose} />);
    const button = screen.getByRole("button", { name: "Copy" });
    fireEvent.focus(button);

    fireEvent.keyDown(button, { key: "Escape" });
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.keyDown(button, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  test("does not close the dialog when the user clicks its text", () => {
    const onClose = vi.fn();
    render(<InDialog onClose={onClose} />);
    fireEvent.focus(screen.getByRole("button", { name: "Copy" }));
    const bubble = screen.getByRole("tooltip", { hidden: true });
    fireEvent.pointerDown(bubble);
    fireEvent.click(bubble);
    expect(onClose).not.toHaveBeenCalled();
  });
});
