import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, test, vi } from "vitest";

import { useHashFocus } from "./hashFocus";

/** A section with the ID of the anchor and a heading, as the Models page renders it. */
function Anchored() {
  useHashFocus("folders");
  return (
    <section id="folders">
      <h2>Model folders</h2>
    </section>
  );
}

afterEach(() => {
  window.location.hash = "";
  Reflect.deleteProperty(window, "matchMedia");
  Reflect.deleteProperty(HTMLElement.prototype, "scrollIntoView");
});

describe("useHashFocus", () => {
  test("moves the focus to the heading of the section that the hash names", () => {
    window.location.hash = "#folders";
    render(<Anchored />);
    expect(screen.getByRole("heading", { name: "Model folders" })).toHaveFocus();
    expect(screen.getByRole("heading", { name: "Model folders" })).toHaveAttribute("tabindex", "-1");
  });

  test("does not move the focus without the hash", () => {
    render(<Anchored />);
    expect(screen.getByRole("heading", { name: "Model folders" })).not.toHaveFocus();
    expect(screen.getByRole("heading", { name: "Model folders" })).not.toHaveAttribute("tabindex");
  });

  test("scrolls the section into view, without animation when the person asks for less motion", () => {
    const scroll = vi.fn();
    Object.defineProperty(HTMLElement.prototype, "scrollIntoView", { configurable: true, value: scroll });
    Object.defineProperty(window, "matchMedia", {
      configurable: true,
      value: vi.fn().mockReturnValue({ matches: true }),
    });
    window.location.hash = "#folders";
    render(<Anchored />);
    expect(scroll).toHaveBeenCalledWith({ block: "start", behavior: "auto" });
  });

  test("scrolls smoothly when the person does not ask for less motion", () => {
    const scroll = vi.fn();
    Object.defineProperty(HTMLElement.prototype, "scrollIntoView", { configurable: true, value: scroll });
    Object.defineProperty(window, "matchMedia", {
      configurable: true,
      value: vi.fn().mockReturnValue({ matches: false }),
    });
    window.location.hash = "#folders";
    render(<Anchored />);
    expect(scroll).toHaveBeenCalledWith({ block: "start", behavior: "smooth" });
  });
});
