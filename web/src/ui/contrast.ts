// The colour pairs that the design system uses together, with the contrast
// each pair must reach. A test measures every pair in both themes, and the
// gallery shows the result.
//
// When a component puts one token on another, the pair belongs in this list.
// Text needs 4.5 to 1 (WCAG 1.4.3). The edge of a control, an icon that
// carries meaning, and the focus ring need 3 to 1 (WCAG 1.4.11).

import { contrastRatio, oklchToSrgb, type Srgb } from "./color";
import { over, tokenValue, type ColorToken, type ThemeName } from "./tokens";

/** One foreground on one background. */
export interface ContrastPair {
  /** The token in front. */
  readonly fg: string;
  /**
   * The tokens behind it, from the top down. The last one is opaque; the ones
   * above it are overlays such as `--hover`.
   */
  readonly bg: readonly string[];
  /** The contrast the pair must reach. */
  readonly min: 4.5 | 3;
  /** Where the pair is used. */
  readonly use: string;
}

const TEXT = 4.5;
const GRAPHIC = 3;

// The three backgrounds a page is built from.
const grounds = ["--paper", "--surface", "--pass"] as const;

// The backgrounds that hold rows: a row under the pointer gets `--hover`, a
// chosen row gets `--press`, and both can hold anything a cell can hold.
const rowGrounds = ["--paper", "--surface"] as const;

// The colours of the icons that carry a state: the four statuses and copper,
// which marks live work.
const stateIcons = ["--basil", "--saffron", "--beet", "--slate", "--copper"] as const;

// The colours that carry a status, with the wash each one sits on.
const statuses = [
  ["--basil", "--basil-wash", "good"],
  ["--saffron", "--saffron-wash", "caution"],
  ["--beet", "--beet-wash", "failure"],
  ["--slate", "--slate-wash", "information"],
] as const;

function pairs(): ContrastPair[] {
  const list: ContrastPair[] = [];

  for (const ground of grounds) {
    list.push(
      { fg: "--ink", bg: [ground], min: TEXT, use: "text" },
      { fg: "--ink-2", bg: [ground], min: TEXT, use: "secondary text" },
      { fg: "--ink", bg: ["--hover", ground], min: TEXT, use: "text under the pointer" },
      { fg: "--ink", bg: ["--press", ground], min: TEXT, use: "text while pressed, or chosen" },
      { fg: "--ink-2", bg: ["--hover", ground], min: TEXT, use: "secondary text under the pointer" },
      { fg: "--slate", bg: [ground], min: TEXT, use: "link" },
      { fg: "--rule-strong", bg: [ground], min: GRAPHIC, use: "edge of a control" },
      { fg: "--rule-heavy", bg: [ground], min: GRAPHIC, use: "heavy rule, chosen tab" },
      { fg: "--focus", bg: [ground], min: GRAPHIC, use: "focus ring" },
      { fg: "--copper", bg: [ground], min: GRAPHIC, use: "the spark, the pilot light" },
    );
    for (const [status, , name] of statuses) {
      list.push({ fg: status, bg: [ground], min: GRAPHIC, use: `status icon: ${name}` });
    }
  }

  for (const ground of rowGrounds) {
    for (const [tint, state] of [
      ["--hover", "under the pointer"],
      ["--press", "that is chosen"],
    ] as const) {
      const bg = [tint, ground];
      for (const icon of stateIcons) {
        list.push({ fg: icon, bg, min: GRAPHIC, use: `status icon in a row ${state}` });
      }
      list.push({ fg: "--slate", bg, min: TEXT, use: `link in a row ${state}` });
    }
    list.push(
      { fg: "--ink-2", bg: ["--press", ground], min: TEXT, use: "secondary text in a chosen row" },
      { fg: "--rule-heavy", bg: ["--press", ground], min: GRAPHIC, use: "underline of a chosen segment" },
      { fg: "--rule-strong", bg: ["--hover", ground], min: GRAPHIC, use: "edge of a control in a row under the pointer" },
      { fg: "--rule-strong", bg: ["--press", ground], min: GRAPHIC, use: "edge of a control in a chosen row" },
    );
  }

  for (const [status, wash, name] of statuses) {
    list.push(
      { fg: "--ink", bg: [wash], min: TEXT, use: `text of a notice or a badge: ${name}` },
      { fg: "--ink-2", bg: [wash], min: TEXT, use: `secondary text in a notice: ${name}` },
      { fg: "--slate", bg: [wash], min: TEXT, use: `link in a notice: ${name}` },
      { fg: status, bg: [wash], min: GRAPHIC, use: `icon and edge of a notice: ${name}` },
      { fg: "--focus", bg: [wash], min: GRAPHIC, use: `focus ring in a notice: ${name}` },
      { fg: "--rule-strong", bg: [wash], min: GRAPHIC, use: `edge of a button in a notice: ${name}` },
      { fg: "--primary", bg: [wash], min: GRAPHIC, use: `primary button in a notice: ${name}` },
      { fg: "--ink", bg: ["--hover", wash], min: TEXT, use: `quiet button in a notice, under the pointer: ${name}` },
      { fg: "--ink", bg: ["--press", wash], min: TEXT, use: `quiet button in a notice, pressed: ${name}` },
    );
  }

  list.push(
    { fg: "--on-primary", bg: ["--primary"], min: TEXT, use: "primary button" },
    { fg: "--on-primary", bg: ["--primary-hover"], min: TEXT, use: "primary button under the pointer" },
    { fg: "--primary", bg: ["--paper"], min: GRAPHIC, use: "primary button, switch that is on" },
    { fg: "--primary", bg: ["--surface"], min: GRAPHIC, use: "ticked checkbox" },
    { fg: "--primary", bg: ["--pass"], min: GRAPHIC, use: "primary button on the pass" },
    { fg: "--copper", bg: ["--paper"], min: TEXT, use: "the one emphasis of a view, as text" },
    { fg: "--copper", bg: ["--surface"], min: TEXT, use: "the one emphasis of a view, as text" },
    { fg: "--beet", bg: ["--paper"], min: TEXT, use: "error text" },
    { fg: "--beet", bg: ["--surface"], min: TEXT, use: "destructive button, error text" },
    { fg: "--surface", bg: ["--beet"], min: TEXT, use: "destructive button under the pointer" },
    { fg: "--paper", bg: ["--ink"], min: TEXT, use: "tooltip" },
    { fg: "--paper", bg: ["--slate"], min: TEXT, use: "selected text" },
    { fg: "--ink-2", bg: ["--surface"], min: GRAPHIC, use: "thumb of a switch, second ink of the plate" },
    { fg: "--hatch", bg: ["--surface"], min: GRAPHIC, use: "hatching of the plate" },
    { fg: "--ink", bg: ["--surface"], min: GRAPHIC, use: "segment of the plate, fill of a meter or of the progress of a ticket" },
    { fg: "--ink", bg: ["--rule-strong"], min: GRAPHIC, use: "fill of the progress line of a ticket on the pass, on its line" },
    { fg: "--ink-3", bg: ["--surface"], min: GRAPHIC, use: "dash of a grade card without a grade" },
  );

  return list;
}

/** Every pair the design system uses. */
export const contrastPairs: readonly ContrastPair[] = pairs();

/** Returns the colour that shows for a stack of tokens, from the top down. */
function flatten(
  tokens: ReadonlyMap<string, ColorToken>,
  stack: readonly string[],
  theme: ThemeName,
): Srgb {
  let shown: Srgb | undefined;
  for (const name of [...stack].reverse()) {
    const token = tokens.get(name);
    if (!token) {
      throw new Error(`unknown colour token ${name}`);
    }
    const value = tokenValue(token, theme);
    if (shown === undefined) {
      if (value.alpha !== 1) {
        throw new Error(`the bottom colour ${name} must be opaque`);
      }
      shown = oklchToSrgb(value);
    } else {
      shown = over(value, shown);
    }
  }
  if (shown === undefined) {
    throw new Error("a contrast pair needs a background");
  }
  return shown;
}

/** Returns the contrast ratio of a pair in one theme. */
export function measurePair(
  tokens: ReadonlyMap<string, ColorToken>,
  pair: ContrastPair,
  theme: ThemeName,
): number {
  const background = flatten(tokens, pair.bg, theme);
  const foreground = flatten(tokens, [pair.fg, ...pair.bg], theme);
  return contrastRatio(foreground, background);
}
