import { describe, expect, test } from "vitest";

import { contrastRatio, inSrgbGamut, oklchToSrgb, relativeLuminance, srgbToHex } from "./color";
import { over, type TokenColor } from "./tokens";

function token(l: number, c: number, h: number, alpha = 1): TokenColor {
  return { l, c, h, alpha, css: "" };
}

describe("oklchToSrgb", () => {
  test.each([
    ["white", { l: 1, c: 0, h: 0 }, "#ffffff"],
    ["black", { l: 0, c: 0, h: 0 }, "#000000"],
    // The sRGB primaries, from the OKLCH values that CSS Color 4 gives for them.
    ["red", { l: 0.627955, c: 0.257683, h: 29.2339 }, "#ff0000"],
    ["green", { l: 0.86644, c: 0.294827, h: 142.4953 }, "#00ff00"],
    ["blue", { l: 0.452014, c: 0.313214, h: 264.052 }, "#0000ff"],
    ["mid grey", { l: 0.59987, c: 0, h: 0 }, "#808080"],
  ])("converts %s", (_name, color, hex) => {
    expect(srgbToHex(oklchToSrgb(color))).toBe(hex);
  });

  test("reports a colour outside sRGB", () => {
    expect(inSrgbGamut(oklchToSrgb({ l: 0.7, c: 0.3, h: 150 }))).toBe(false);
    expect(inSrgbGamut(oklchToSrgb({ l: 0.7, c: 0.05, h: 150 }))).toBe(true);
  });
});

describe("contrastRatio", () => {
  const white = { r: 1, g: 1, b: 1 };
  const black = { r: 0, g: 0, b: 0 };

  test("is 21 for black on white, in either order", () => {
    expect(contrastRatio(black, white)).toBeCloseTo(21, 5);
    expect(contrastRatio(white, black)).toBeCloseTo(21, 5);
  });

  test("is 1 for a colour on itself", () => {
    expect(contrastRatio(white, white)).toBe(1);
  });

  test("matches a known pair", () => {
    // #767676 on white is the well-known lightest grey that reaches 4.5 to 1.
    const grey = { r: 0x76 / 255, g: 0x76 / 255, b: 0x76 / 255 };
    expect(contrastRatio(grey, white)).toBeCloseTo(4.54, 2);
  });

  test("measures the luminance of the 8-bit colour", () => {
    expect(relativeLuminance({ r: 0.5, g: 0.5, b: 0.5 })).toBeCloseTo(0.2159, 4);
  });
});

describe("over", () => {
  const white = { r: 1, g: 1, b: 1 };

  test("returns the colour itself when it is opaque", () => {
    expect(srgbToHex(over(token(0, 0, 0), white))).toBe("#000000");
  });

  test("returns the background when the colour is clear", () => {
    expect(srgbToHex(over(token(0, 0, 0, 0), white))).toBe("#ffffff");
  });

  test("mixes by the alpha", () => {
    expect(srgbToHex(over(token(0, 0, 0, 0.5), white))).toBe("#808080");
  });
});
