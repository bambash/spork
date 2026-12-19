import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, test, vi } from "vitest";

import { CutText } from "./CutText";
import { TOOLTIP_DELAY_MS } from "./Tooltip";

const name = "sample-chat-30b-with-a-long-name-q8";

// jsdom lays nothing out, so the test gives the two widths that the
// component compares: the width of the text, and the room it has.
function layout(text: number, room: number): void {
  vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(text);
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(room);
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("CutText", () => {
  test("shows all of its text, and gives it the id of the caller", () => {
    layout(120, 320);
    render(<CutText id="order-name" text={name} />);
    expect(screen.getByText(name)).toHaveAttribute("id", "order-name");
  });

  test("text that fits takes no focus and has no tooltip", () => {
    vi.useFakeTimers();
    layout(120, 320);
    render(<CutText text={name} />);
    const line = screen.getByText(name);
    expect(line).not.toHaveAttribute("tabindex");
    fireEvent.pointerEnter(line);
    act(() => {
      vi.advanceTimersByTime(TOOLTIP_DELAY_MS * 2);
    });
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
  });

  test("text that fits exactly is not cut", () => {
    layout(320, 320);
    render(<CutText text={name} />);
    expect(screen.getByText(name)).not.toHaveAttribute("tabindex");
  });

  test("text that is cut takes the focus, and the tooltip shows all of it", () => {
    layout(320, 120);
    render(<CutText text={name} />);
    const line = screen.getByText(name);
    expect(line).toHaveAttribute("tabindex", "0");
    act(() => line.focus());
    expect(line).toHaveFocus();
    expect(screen.getByRole("tooltip", { hidden: true })).toHaveTextContent(name);
  });

  test("text that is cut shows all of it for the pointer", () => {
    vi.useFakeTimers();
    layout(320, 120);
    render(<CutText text={name} />);
    fireEvent.pointerEnter(screen.getByText(name));
    act(() => {
      vi.advanceTimersByTime(TOOLTIP_DELAY_MS);
    });
    expect(screen.getByRole("tooltip", { hidden: true })).toHaveTextContent(name);
  });

  test("Escape hides the tooltip of a cut text", () => {
    layout(320, 120);
    render(<CutText text={name} />);
    const line = screen.getByText(name);
    act(() => line.focus());
    fireEvent.keyDown(line, { key: "Escape" });
    expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
  });

  test("the tooltip adds no second copy of the text for a screen reader", () => {
    layout(320, 120);
    render(<CutText text={name} />);
    const line = screen.getByText(name);
    act(() => line.focus());
    expect(line).not.toHaveAttribute("aria-describedby");
    expect(line).not.toHaveAttribute("title");
    expect(screen.getByRole("tooltip", { hidden: true })).toHaveAttribute("aria-hidden", "true");
  });

  test("puts the class of the caller on the box that the layout sizes", () => {
    layout(320, 120);
    render(<CutText text={name} className="title" />);
    expect(screen.getByText(name).parentElement).toHaveClass("title");
  });

  test("measures again when the text changes", () => {
    const widths = { text: 320, room: 120 };
    vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(() => widths.text);
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(() => widths.room);
    const { rerender } = render(<CutText text={name} />);
    expect(screen.getByText(name)).toHaveAttribute("tabindex", "0");

    widths.text = 90;
    rerender(<CutText text="sample-code-7b" />);
    expect(screen.getByText("sample-code-7b")).not.toHaveAttribute("tabindex");
  });

  describe("in a browser that reports the arrival of a font", () => {
    afterEach(() => {
      Reflect.deleteProperty(document, "fonts");
    });

    test("measures again when a face arrives, and stops when it leaves", () => {
      // jsdom has no font set. This one is only a place to listen.
      const fonts = new EventTarget();
      Object.defineProperty(document, "fonts", { configurable: true, value: fonts });
      const stop = vi.spyOn(fonts, "removeEventListener");
      const widths = { text: 200, room: 320 };
      vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(() => widths.text);
      vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(() => widths.room);

      const { unmount } = render(<CutText text={name} />);
      const line = screen.getByText(name);
      expect(line).not.toHaveAttribute("tabindex");

      // The face of the text arrives, and it is wider. The box keeps its size.
      widths.text = 360;
      act(() => {
        fonts.dispatchEvent(new Event("loadingdone"));
      });
      expect(line).toHaveAttribute("tabindex", "0");

      unmount();
      expect(stop).toHaveBeenCalledWith("loadingdone", expect.any(Function));
    });
  });

  describe("in a browser that reports a change of size", () => {
    // The observers that the component made, with what each one watches.
    const observers: { readonly notify: () => void; readonly watched: Element[]; stopped: boolean }[] = [];

    class FakeResizeObserver {
      readonly #entry: (typeof observers)[number];

      constructor(callback: () => void) {
        this.#entry = { notify: callback, watched: [], stopped: false };
        observers.push(this.#entry);
      }

      observe(element: Element): void {
        this.#entry.watched.push(element);
      }

      unobserve(): void {}

      disconnect(): void {
        this.#entry.stopped = true;
      }
    }

    afterEach(() => {
      observers.length = 0;
    });

    test("measures again when the room changes, and stops when it leaves", () => {
      vi.stubGlobal("ResizeObserver", FakeResizeObserver);
      const widths = { text: 200, room: 320 };
      vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(() => widths.text);
      vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(() => widths.room);

      const { unmount } = render(<CutText text={name} />);
      const line = screen.getByText(name);
      expect(line).not.toHaveAttribute("tabindex");
      expect(observers).toHaveLength(1);
      expect(observers[0]?.watched).toEqual([line]);

      // The window gets narrower: the text no longer fits.
      widths.room = 120;
      act(() => observers[0]?.notify());
      expect(line).toHaveAttribute("tabindex", "0");

      // And wider again.
      widths.room = 320;
      act(() => observers[0]?.notify());
      expect(line).not.toHaveAttribute("tabindex");

      unmount();
      expect(observers[0]?.stopped).toBe(true);
    });
  });
});
