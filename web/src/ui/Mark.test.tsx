import { render, screen } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import faviconSource from "../../public/favicon.svg?raw";
import { oklchToSrgb, srgbToHex } from "./color";
import { Mark, SMALL_MARK_MAX, Spark } from "./Mark";
import tokensCss from "./tokens.css?raw";
import { colorTokenMap, tokenValue, type ThemeName } from "./tokens";

function paths(root: ParentNode): SVGPathElement[] {
  return [...root.querySelectorAll("path")];
}

function tokenHex(name: string, theme: ThemeName): string {
  const token = colorTokenMap(tokensCss).get(name);
  if (!token) {
    throw new Error(`no token ${name}`);
  }
  return srgbToHex(oklchToSrgb(tokenValue(token, theme)));
}

describe("Mark", () => {
  test("is hidden from assistive technology unless it has a name", () => {
    const { container, rerender } = render(<Mark />);
    expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    rerender(<Mark label="Spork" />);
    expect(screen.getByRole("img", { name: "Spork" })).toBeInTheDocument();
  });

  test.each([
    [16, "small"],
    [20, "small"],
    [SMALL_MARK_MAX, "small"],
    [SMALL_MARK_MAX + 1, "large"],
    [32, "large"],
    [96, "large"],
  ])("at %s pixels it uses the %s drawing", (size, drawing) => {
    const { container } = render(<Mark size={size} />);
    const svg = container.querySelector("svg");
    expect(svg).toHaveAttribute("data-mark", drawing);
    expect(svg).toHaveAttribute("width", String(size));
    expect(svg).toHaveAttribute("viewBox", drawing === "small" ? "0 0 16 16" : "0 0 48 48");
  });

  test("uses the drawing the caller asks for", () => {
    const { container } = render(<Mark size={96} drawing="small" />);
    expect(container.querySelector("svg")).toHaveAttribute("data-mark", "small");
  });

  test("draws the spork in the text colour and the spark in copper", () => {
    const { container } = render(<Mark />);
    const [spork, spark] = paths(container);
    expect(container.querySelector("svg")).toHaveAttribute("fill", "currentColor");
    expect(spork).not.toHaveAttribute("fill");
    expect(spark).toHaveAttribute("fill", "var(--copper)");
  });

  test("works in one colour", () => {
    const { container } = render(<Mark spark="ink" />);
    expect(paths(container)[1]).toHaveAttribute("fill", "currentColor");
  });

  test("tilts the spork by 20 degrees in both drawings", () => {
    for (const size of [16, 48]) {
      const { container, unmount } = render(<Mark size={size} />);
      expect(paths(container)[0]?.getAttribute("transform")).toContain("rotate(20)");
      unmount();
    }
  });

  test("the spark alone is a decoration", () => {
    const { container } = render(<Spark />);
    expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });
});

describe("the favicon", () => {
  const favicon = new DOMParser().parseFromString(faviconSource, "image/svg+xml");

  test("is a standalone picture that loads nothing", () => {
    expect(favicon.querySelector("parsererror")).toBeNull();
    expect(favicon.documentElement.getAttribute("viewBox")).toBe("0 0 16 16");
    expect(faviconSource).not.toMatch(/https?:\/\/(?!www\.w3\.org\/2000\/svg)/);
    expect(faviconSource).not.toMatch(/<script|<image|href=/i);
  });

  test("holds the small drawing of the mark", () => {
    const { container } = render(<Mark size={16} />);
    const [spork, spark] = paths(container);
    const [iconSpork, iconSpark] = paths(favicon);
    expect(iconSpork?.getAttribute("d")).toBe(spork?.getAttribute("d"));
    expect(iconSpork?.getAttribute("transform")).toBe(spork?.getAttribute("transform"));
    expect(iconSpark?.getAttribute("d")).toBe(spark?.getAttribute("d"));
  });

  test("uses the colours of the tokens in both themes", () => {
    // The favicon cannot read the tokens, so it holds the same colours as
    // fixed values: ink and copper for a light tab bar, and for a dark one.
    const hexes = [...faviconSource.matchAll(/#[0-9a-f]{6}/gi)].map((match) => match[0].toLowerCase());
    expect(new Set(hexes)).toEqual(
      new Set([
        tokenHex("--ink", "linen"),
        tokenHex("--copper", "linen"),
        tokenHex("--ink", "cast-iron"),
        tokenHex("--copper", "cast-iron"),
      ]),
    );
    expect(faviconSource).toContain("prefers-color-scheme: dark");
  });
});
