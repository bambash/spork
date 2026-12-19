import { render, screen } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { ICON_GRID, ICON_STROKE, iconStroke } from "./iconStroke";
import * as icons from "./icons";

const all = Object.entries(icons) as [string, icons.Icon][];

describe("the icon set", () => {
  test("exports icons and nothing else, so a list of its exports is a list of icons", () => {
    expect(all.length).toBeGreaterThan(20);
    for (const [name, Icon] of all) {
      expect(name).toMatch(/^Icon[A-Z]/);
      expect(typeof Icon, name).toBe("function");
    }
  });

  test("has the control icons and the four brand icons", () => {
    const names = all.map(([name]) => name);
    for (const name of [
      "IconLoad",
      "IconUnload",
      "IconStop",
      "IconCopy",
      "IconDownload",
      "IconUndo",
      "IconClose",
      "IconNavigation",
      "IconSpork",
      "IconPlate",
      "IconTicket",
      "IconFlame",
    ]) {
      expect(names).toContain(name);
    }
  });

  test.each(all)("%s is drawn on the 20-pixel grid with one stroke and round caps", (_name, Icon) => {
    const { container } = render(<Icon />);
    const svg = container.querySelector("svg");
    expect(svg).toHaveAttribute("viewBox", "0 0 20 20");
    expect(svg).toHaveAttribute("width", "20");
    expect(svg).toHaveAttribute("fill", "none");
    expect(svg).toHaveAttribute("stroke", "currentColor");
    expect(svg).toHaveAttribute("stroke-width", "1.5");
    expect(svg).toHaveAttribute("stroke-linecap", "round");
    expect(svg).toHaveAttribute("stroke-linejoin", "round");
    // An icon takes its colour from the text around it.
    expect(container.innerHTML).not.toMatch(/#[0-9a-f]{3,8}\b|rgb\(|oklch\(/i);
    // No part of an icon has a stroke, a fill or caps of its own.
    for (const part of container.querySelectorAll("svg *")) {
      for (const own of ["stroke", "stroke-width", "stroke-linecap", "fill", "style"]) {
        expect(part.hasAttribute(own), `${part.tagName} ${own}`).toBe(false);
      }
    }
  });

  test.each([14, 16, 18])("keeps the stroke of a %d-pixel icon at 1.5 pixels on screen", (size) => {
    const { container } = render(<icons.IconCheck size={size} />);
    const stroke = Number(container.querySelector("svg")?.getAttribute("stroke-width"));
    expect(stroke).toBeGreaterThan(ICON_STROKE);
    expect((stroke * size) / ICON_GRID).toBeCloseTo(ICON_STROKE, 2);
  });

  test.each([20, 24, 40])("scales the stroke of a %d-pixel icon with the drawing", (size) => {
    const { container } = render(<icons.IconCheck size={size} />);
    expect(container.querySelector("svg")).toHaveAttribute("stroke-width", "1.5");
  });

  test("gives the stroke of the grid for a size that is no size", () => {
    for (const size of [0, -4, Number.NaN]) {
      expect(iconStroke(size), String(size)).toBe(ICON_STROKE);
    }
    expect(iconStroke(16)).toBe(1.875);
  });

  test("lets a caller set a stroke", () => {
    const { container } = render(<icons.IconCheck size={16} strokeWidth={3} />);
    expect(container.querySelector("svg")).toHaveAttribute("stroke-width", "3");
  });

  test.each(all)("%s is a decoration unless it has a name", (_name, Icon) => {
    const { container, rerender } = render(<Icon />);
    expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(container.querySelector("svg")).toHaveAttribute("focusable", "false");
    rerender(<Icon label="A name" />);
    expect(screen.getByRole("img", { name: "A name" })).not.toHaveAttribute("aria-hidden");
  });

  test("takes a size", () => {
    const { container } = render(<icons.IconCheck size={14} />);
    expect(container.querySelector("svg")).toHaveAttribute("width", "14");
    expect(container.querySelector("svg")).toHaveAttribute("height", "14");
  });

  test("gives each status its own outline, so it reads without colour", () => {
    const outlines = [
      icons.IconSuccess,
      icons.IconCaution,
      icons.IconFailure,
      icons.IconInfo,
      icons.IconNeutral,
      icons.IconWaiting,
      icons.IconFlame,
    ].map((Icon) => {
      const { container, unmount } = render(<Icon />);
      const first = container.querySelector("svg > *");
      const outline = `${first?.tagName} ${first?.getAttribute("d") ?? first?.getAttribute("r")}`;
      unmount();
      return outline;
    });
    // Success, information and waiting share the circle; the mark inside tells
    // them apart. Caution is a triangle, failure an octagon, neutral a dot.
    expect(new Set(outlines).size).toBeGreaterThanOrEqual(5);
  });
});
