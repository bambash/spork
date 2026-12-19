// Reads the colour tokens out of tokens.css, so the contrast test and the
// gallery work from the values that ship, not from a second copy.

import { oklchToSrgb, type Srgb } from "./color";

/** One value of a colour token: OKLCH with an alpha from 0 to 1. */
export interface TokenColor {
  readonly l: number;
  readonly c: number;
  readonly h: number;
  readonly alpha: number;
  /** The value as it is written in the style sheet. */
  readonly css: string;
}

/** A colour token with its value in each theme. */
export interface ColorToken {
  /** The custom property name, with the two dashes. */
  readonly name: string;
  readonly linen: TokenColor;
  readonly castIron: TokenColor;
}

/** The two themes. The names match the `data-theme` attribute. */
export type ThemeName = "linen" | "cast-iron";

const NUMBER = String.raw`(\d*\.?\d+)`;
const OKLCH = String.raw`oklch\(\s*${NUMBER}\s+${NUMBER}\s+${NUMBER}(?:\s*/\s*${NUMBER})?\s*\)`;
const DECLARATION = new RegExp(
  String.raw`(--[a-z0-9-]+)\s*:\s*light-dark\(\s*(${OKLCH})\s*,\s*(${OKLCH})\s*\)\s*;`,
  "g",
);

function toColor(css: string, parts: readonly (string | undefined)[]): TokenColor {
  const [l, c, h, alpha] = parts;
  return {
    l: Number(l),
    c: Number(c),
    h: Number(h),
    alpha: alpha === undefined ? 1 : Number(alpha),
    css,
  };
}

/**
 * Returns every colour token of a style sheet: each declaration of the form
 * `--name: light-dark(oklch(L C H), oklch(L C H));`, with an optional alpha.
 */
export function parseColorTokens(css: string): ColorToken[] {
  const tokens: ColorToken[] = [];
  for (const match of css.matchAll(DECLARATION)) {
    const [, name, linen, l1, c1, h1, a1, castIron, l2, c2, h2, a2] = match;
    if (!name || !linen || !castIron) {
      continue;
    }
    tokens.push({
      name,
      linen: toColor(linen, [l1, c1, h1, a1]),
      castIron: toColor(castIron, [l2, c2, h2, a2]),
    });
  }
  return tokens;
}

/** Returns the colour tokens of a style sheet by name. */
export function colorTokenMap(css: string): Map<string, ColorToken> {
  return new Map(parseColorTokens(css).map((token) => [token.name, token]));
}

/**
 * Returns every custom property of a style sheet with its value as written.
 * The first declaration of a name wins, so an override in a media query does
 * not replace the value.
 */
export function parseCustomProperties(css: string): Map<string, string> {
  const properties = new Map<string, string>();
  const withoutComments = css.replace(/\/\*[\s\S]*?\*\//g, "");
  for (const match of withoutComments.matchAll(/(--[a-z0-9-]+)\s*:\s*([^;{}]+);/g)) {
    const [, name, value] = match;
    if (name && value && !properties.has(name)) {
      properties.set(name, value.replace(/\s+/g, " ").trim());
    }
  }
  return properties;
}

/** Returns the value of a token in one theme. */
export function tokenValue(token: ColorToken, theme: ThemeName): TokenColor {
  return theme === "linen" ? token.linen : token.castIron;
}

/**
 * Lays a colour over a background and returns the colour that shows. The mix
 * runs on gamma-encoded sRGB, as a browser does it.
 */
export function over(color: TokenColor, background: Srgb): Srgb {
  const top = oklchToSrgb(color);
  const a = color.alpha;
  return {
    r: top.r * a + background.r * (1 - a),
    g: top.g * a + background.g * (1 - a),
    b: top.b * a + background.b * (1 - a),
  };
}
