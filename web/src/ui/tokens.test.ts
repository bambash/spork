import { describe, expect, test } from "vitest";

import { inSrgbGamut, oklchToSrgb } from "./color";
import { contrastPairs, measurePair } from "./contrast";
import tokensCss from "./tokens.css?raw";
import {
  colorTokenMap,
  parseColorTokens,
  parseCustomProperties,
  type ThemeName,
} from "./tokens";

const themes: readonly ThemeName[] = ["linen", "cast-iron"];
const tokens = colorTokenMap(tokensCss);
const properties = parseCustomProperties(tokensCss);

// Every style sheet of the workbench, as text.
const sheets = import.meta.glob<string>("../**/*.css", {
  query: "?raw",
  import: "default",
  eager: true,
});

function withoutComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, "");
}

/** Returns where the block that opens at a brace ends: the place after its closing brace. */
function endOfBlock(css: string, open: number): number {
  let depth = 1;
  let at = open + 1;
  while (at < css.length && depth > 0) {
    if (css[at] === "{") {
      depth += 1;
    } else if (css[at] === "}") {
      depth -= 1;
    }
    at += 1;
  }
  return at;
}

/**
 * Splits a style sheet at every block that an opener starts, such as
 * `@media (forced-colors: active)`. It returns the insides of those blocks,
 * and the sheet without them.
 */
function splitAt(css: string, opener: string): { inside: string; outside: string } {
  let inside = "";
  let outside = "";
  let from = 0;
  for (;;) {
    const start = css.indexOf(opener, from);
    if (start < 0) {
      return { inside, outside: outside + css.slice(from) };
    }
    const open = css.indexOf("{", start);
    const end = endOfBlock(css, open);
    outside += css.slice(from, start);
    inside += `${css.slice(open + 1, end - 1)}\n`;
    from = end;
  }
}

interface Rule {
  readonly selector: string;
  readonly body: string;
}

/** Returns the rules of a style sheet that hold declarations, wherever they stand. */
function rulesOf(css: string): Rule[] {
  return [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((match) => ({
    selector: (match[1] ?? "").trim().replace(/\s+/g, " "),
    body: match[2] ?? "",
  }));
}

interface Declaration {
  readonly property: string;
  readonly value: string;
}

/** Returns the declarations of a style sheet. A selector is never one of them. */
function declarationsOf(css: string): Declaration[] {
  return [...css.matchAll(/(?<=^|[;{}])\s*([a-z0-9-]+)\s*:\s*([^;{}]+)(?=[;}])/gi)].map((match) => ({
    property: (match[1] ?? "").toLowerCase(),
    value: (match[2] ?? "").trim(),
  }));
}

// Every way to write a colour in place: a hex value or a colour function.
// `light-dark()` and `color-mix()` make a colour too, and the contrast test
// would not know it.
const colorInPlace =
  /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|color-mix|light-dark|device-cmyk)\(/i;

// The named colours of CSS.
const namedColors = new Set(
  (
    "aliceblue antiquewhite aqua aquamarine azure beige bisque black blanchedalmond blue " +
    "blueviolet brown burlywood cadetblue chartreuse chocolate coral cornflowerblue cornsilk " +
    "crimson cyan darkblue darkcyan darkgoldenrod darkgray darkgreen darkgrey darkkhaki " +
    "darkmagenta darkolivegreen darkorange darkorchid darkred darksalmon darkseagreen " +
    "darkslateblue darkslategray darkslategrey darkturquoise darkviolet deeppink deepskyblue " +
    "dimgray dimgrey dodgerblue firebrick floralwhite forestgreen fuchsia gainsboro ghostwhite " +
    "gold goldenrod gray green greenyellow grey honeydew hotpink indianred indigo ivory khaki " +
    "lavender lavenderblush lawngreen lemonchiffon lightblue lightcoral lightcyan " +
    "lightgoldenrodyellow lightgray lightgreen lightgrey lightpink lightsalmon lightseagreen " +
    "lightskyblue lightslategray lightslategrey lightsteelblue lightyellow lime limegreen linen " +
    "magenta maroon mediumaquamarine mediumblue mediumorchid mediumpurple mediumseagreen " +
    "mediumslateblue mediumspringgreen mediumturquoise mediumvioletred midnightblue mintcream " +
    "mistyrose moccasin navajowhite navy oldlace olive olivedrab orange orangered orchid " +
    "palegoldenrod palegreen paleturquoise palevioletred papayawhip peachpuff peru pink plum " +
    "powderblue purple rebeccapurple red rosybrown royalblue saddlebrown salmon sandybrown " +
    "seagreen seashell sienna silver skyblue slateblue slategray slategrey snow springgreen " +
    "steelblue tan teal thistle tomato turquoise violet wheat white whitesmoke yellow yellowgreen"
  ).split(" "),
);

// The colours that a contrast theme of the system gives.
const systemColors = new Set(
  (
    "accentcolor accentcolortext activetext buttonborder buttonface buttontext canvas canvastext " +
    "field fieldtext graytext highlight highlighttext linktext mark marktext selecteditem " +
    "selecteditemtext visitedtext"
  ).split(" "),
);

/** Returns the words of a value, without the names of the custom properties it reads. */
function wordsOf(value: string): string[] {
  const plain = value.replace(/var\(\s*--[a-z0-9-]+/gi, "var(");
  return (plain.match(/[a-z][a-z0-9-]*/gi) ?? []).map((word) => word.toLowerCase());
}

const FORCED_COLORS = "@media (forced-colors: active)";
const REDUCED_MOTION = "@media (prefers-reduced-motion: reduce)";

// The colour tokens that have the same value in both themes on purpose. The
// contrast test cannot read such a token, so each name here is a colour that
// nothing measures. Keep the list short, and say why for each name.
const sameInBothThemes: ReadonlySet<string> = new Set<string>([]);

/** True when a value writes a colour itself: in place, by name, or as a colour of the system. */
function writesAColor(value: string): boolean {
  return (
    colorInPlace.test(value) ||
    wordsOf(value).some((word) => namedColors.has(word) || systemColors.has(word))
  );
}

/** Returns the declarations of custom properties in a piece of a style sheet. */
function customProperties(css: string): Declaration[] {
  return declarationsOf(css).filter(({ property }) => property.startsWith("--"));
}

/**
 * Returns the colour tokens of a token sheet that the contrast test cannot
 * read: a custom property that writes a colour in any form but
 * `light-dark(oklch(…), oklch(…))`. A browser would show such a colour, and
 * no test would measure it. Rules for a contrast theme are left out: there
 * the system gives the colours.
 */
function unreadColors(css: string, allowed: ReadonlySet<string>): string[] {
  const { outside } = splitAt(withoutComments(css), FORCED_COLORS);
  const read = new Set(parseColorTokens(outside).map((token) => token.name));
  return customProperties(outside)
    .filter(({ property, value }) => writesAColor(value) && !read.has(property) && !allowed.has(property))
    .map(({ property, value }) => `${property}: ${value}`);
}

/**
 * Returns the custom properties that a token sheet declares more than once
 * in the same place: outside every media query, or inside one of them. The
 * last declaration wins in a browser, and a test may read the first.
 */
function declaredTwice(css: string): string[] {
  const plain = withoutComments(css);
  const places = new Map<string, string>();
  let rest = plain;
  for (const match of plain.matchAll(/@media[^{]*/g)) {
    const opener = match[0].trim();
    if (!places.has(opener)) {
      const { inside, outside } = splitAt(rest, opener);
      places.set(opener, inside);
      rest = outside;
    }
  }
  places.set("", rest);

  const twice: string[] = [];
  for (const [place, block] of places) {
    const seen = new Set<string>();
    for (const { property } of customProperties(block)) {
      if (seen.has(property)) {
        twice.push(place === "" ? property : `${property} in ${place}`);
      }
      seen.add(property);
    }
  }
  return twice;
}

describe("colour tokens", () => {
  test("hold the names of the brand brief", () => {
    for (const name of [
      "--paper",
      "--surface",
      "--ink",
      "--ink-2",
      "--rule",
      "--copper",
      "--basil",
      "--saffron",
      "--beet",
      "--slate",
    ]) {
      expect(tokens.has(name), name).toBe(true);
    }
  });

  test("are all written in the form the parser reads", () => {
    // A colour that the parser misses would escape the contrast test.
    const written = [...tokensCss.matchAll(/^\s*(--[a-z0-9-]+)\s*:\s*light-dark\(/gm)].map(
      (match) => match[1],
    );
    expect(written.length).toBeGreaterThan(20);
    expect(parseColorTokens(tokensCss).map((token) => token.name)).toEqual(written);
  });

  test("are written in OKLCH only", () => {
    expect(tokensCss).not.toMatch(/#[0-9a-f]{3,8}\b|rgba?\(|hsla?\(/i);
  });

  test("each have a value for both themes, so the contrast test reads every colour", () => {
    expect(unreadColors(tokensCss, sameInBothThemes)).toEqual([]);
  });

  test("the list of colours that are the same in both themes names only tokens that exist", () => {
    // A name that no token has would let a new token of that name in unseen.
    const declared = new Set(customProperties(withoutComments(tokensCss)).map(({ property }) => property));
    for (const name of sameInBothThemes) {
      expect(declared.has(name), name).toBe(true);
      expect(tokens.has(name), `${name} has a value for each theme`).toBe(false);
    }
  });

  test.each([
    ["one colour for both themes", "--ink: oklch(0.235 0.012 60);", "--ink: oklch(0.235 0.012 60)"],
    ["a hex colour", "--ink: #2b2622;", "--ink: #2b2622"],
    ["a named colour", "--ink: black;", "--ink: black"],
    ["a colour of the system", "--ink: CanvasText;", "--ink: CanvasText"],
    ["a mix", "--ink: color-mix(in oklch, var(--paper) 50%, var(--rule));", "--ink: color-mix(in oklch, var(--paper) 50%, var(--rule))"],
    [
      "two values that are not both OKLCH",
      "--ink: light-dark(oklch(0.235 0.012 60), #eee8dc);",
      "--ink: light-dark(oklch(0.235 0.012 60), #eee8dc)",
    ],
    [
      "a lightness in percent, which the parser does not read",
      "--ink: light-dark(oklch(23.5% 0.012 60), oklch(92.5% 0.012 85));",
      "--ink: light-dark(oklch(23.5% 0.012 60), oklch(92.5% 0.012 85))",
    ],
  ])("the scan finds a token that is written as %s", (_case, declaration, found) => {
    const sample = `
      :root {
        --paper: light-dark(oklch(0.963 0.008 88), oklch(0.155 0.006 70));
        /* --old: #123456; */
        ${declaration}
        --rule: light-dark(oklch(0.865 0.01 80), oklch(0.3 0.008 70));
        --focus-ring: 2px solid var(--rule);
        --fill-hatch: repeating-linear-gradient(135deg, var(--rule) 0 1px, transparent 1px 5px);
        --font-text: "Sample Sans", system-ui, sans-serif;
        --space-1: 0.25rem;
      }
      @media (forced-colors: active) {
        :root {
          --rule: CanvasText;
        }
      }`;
    expect(unreadColors(sample, new Set())).toEqual([found]);
    expect(unreadColors(sample, new Set(["--ink"]))).toEqual([]);
  });

  test("the scan lets a sheet pass whose colours all have two values", () => {
    const sample = `
      :root {
        --paper: light-dark(oklch(0.963 0.008 88), oklch(0.155 0.006 70));
        --hover: light-dark(oklch(0.235 0.012 60 / 0.06), oklch(0.925 0.012 85 / 0.08));
        --focus-ring: 2px solid var(--paper);
      }
      @media (forced-colors: active) {
        :root {
          --paper: Canvas;
        }
      }`;
    expect(unreadColors(sample, new Set())).toEqual([]);
  });

  test("are each declared once", () => {
    expect(declaredTwice(tokensCss)).toEqual([]);
  });

  test("the scan finds a token that is declared twice", () => {
    const sample = `
      :root {
        --ink: light-dark(oklch(0.235 0.012 60), oklch(0.925 0.012 85));
        --duration: 160ms;
        --space-1: 0.25rem;
      }
      [data-theme="cast-iron"] {
        --ink: light-dark(oklch(0.5 0.012 60), oklch(0.5 0.012 85));
      }
      @media (prefers-reduced-motion: reduce) {
        :root {
          --duration: 0ms;
        }
      }
      @media (forced-colors: active) {
        :root {
          --ink: CanvasText;
        }
        .sample {
          --ink: GrayText;
        }
      }
      :root {
        --space-1: 4px;
      }`;
    expect(declaredTwice(sample)).toEqual([
      "--ink in @media (forced-colors: active)",
      "--ink",
      "--space-1",
    ]);
  });

  test("get a second value only for a contrast theme, where the system gives the colours", () => {
    const plain = withoutComments(tokensCss);
    const forced = splitAt(plain, FORCED_COLORS);
    const reduced = splitAt(forced.outside, REDUCED_MOTION);
    // These two are the only media queries of the sheet.
    expect(reduced.outside).not.toContain("@media");

    for (const { property } of customProperties(reduced.inside)) {
      expect(tokens.has(property), `${property} for reduced motion`).toBe(false);
    }
    const inContrast = customProperties(forced.inside);
    expect(inContrast.length).toBeGreaterThan(0);
    for (const { property, value } of inContrast) {
      expect(colorInPlace.test(value), `${property}: ${value}`).toBe(false);
      expect(
        wordsOf(value).every((word) => systemColors.has(word)),
        `${property}: ${value}`,
      ).toBe(true);
    }
  });

  test.each(themes)("are inside sRGB in %s", (theme) => {
    for (const token of tokens.values()) {
      const value = theme === "linen" ? token.linen : token.castIron;
      expect(inSrgbGamut(oklchToSrgb(value)), `${token.name} in ${theme}`).toBe(true);
    }
  });

  test("parse an alpha", () => {
    expect(tokens.get("--hover")?.linen.alpha).toBeGreaterThan(0);
    expect(tokens.get("--hover")?.linen.alpha).toBeLessThan(1);
    expect(tokens.get("--ink")?.linen.alpha).toBe(1);
  });
});

describe("contrast", () => {
  test("covers text, controls and the focus ring on every ground", () => {
    for (const ground of ["--paper", "--surface", "--pass"]) {
      for (const fg of ["--ink", "--ink-2", "--rule-strong", "--focus"]) {
        expect(
          contrastPairs.some((pair) => pair.fg === fg && pair.bg.length === 1 && pair.bg[0] === ground),
          `${fg} on ${ground}`,
        ).toBe(true);
      }
    }
  });

  describe.each(themes)("in %s", (theme) => {
    test.each(contrastPairs.map((pair) => [pair.fg, pair.bg.join(" over "), pair] as const))(
      "%s on %s",
      (_fg, _bg, pair) => {
        const ratio = measurePair(tokens, pair, theme);
        expect(
          ratio,
          `${pair.fg} on ${pair.bg.join(" over ")} (${pair.use}) is ${ratio.toFixed(2)} to 1`,
        ).toBeGreaterThanOrEqual(pair.min);
      },
    );
  });
});

describe("motion tokens", () => {
  test("keep a change of state between 120 and 200 ms", () => {
    for (const name of ["--duration-fast", "--duration", "--duration-slow"]) {
      const ms = Number.parseInt(properties.get(name) ?? "", 10);
      expect(ms, name).toBeGreaterThanOrEqual(120);
      expect(ms, name).toBeLessThanOrEqual(200);
    }
  });

  test("stop for reduced motion", () => {
    const reduced = /@media \(prefers-reduced-motion: reduce\)\s*\{([\s\S]*?)\n\}/.exec(tokensCss);
    expect(reduced?.[1]).toMatch(/--duration-fast:\s*0ms/);
    expect(reduced?.[1]).toMatch(/--duration:\s*0ms/);
    expect(reduced?.[1]).toMatch(/--duration-slow:\s*0ms/);
  });
});

describe("style sheets", () => {
  const components = Object.entries(sheets).filter(([path]) => !path.endsWith("/tokens.css"));

  test("are found", () => {
    expect(components.length).toBeGreaterThan(20);
  });

  test("the scan reads declarations, blocks and words as it should", () => {
    const sample = withoutComments(`
      a:hover, .row:has(> :disabled) { color: var(--ink); border: 1px solid Red }
      /* color: blue; */
      @media (forced-colors: active) {
        .row { color: CanvasText; }
      }
      .mask { mask-image: linear-gradient(black, transparent) }
    `);
    const { inside, outside } = splitAt(sample, FORCED_COLORS);
    expect(declarationsOf(inside)).toEqual([{ property: "color", value: "CanvasText" }]);
    expect(declarationsOf(outside)).toEqual([
      { property: "color", value: "var(--ink)" },
      { property: "border", value: "1px solid Red" },
      { property: "mask-image", value: "linear-gradient(black, transparent)" },
    ]);
    expect(wordsOf("1px solid Red")).toEqual(["px", "solid", "red"]);
    expect(wordsOf("var(--linen-wash, tan)")).toEqual(["var", "tan"]);
    expect(rulesOf(outside).map((rule) => rule.selector)).toEqual([
      "a:hover, .row:has(> :disabled)",
      ".mask",
    ]);
  });

  test("use tokens, never a colour written in place", () => {
    for (const [path, css] of components) {
      expect(withoutComments(css), path).not.toMatch(colorInPlace);
    }
  });

  test.each(["#1a2b3c", "rgb(0 0 0)", "hsl(20 50% 50%)", "oklch(0.5 0.1 40)", "lab(50 20 20)", "lch(50 20 20)", "hwb(20 10% 10%)", "color(display-p3 1 0 0)", "color-mix(in oklch, var(--ink) 50%, var(--paper))", "light-dark(var(--ink), var(--paper))"])(
    "the scan knows %s as a colour written in place",
    (value) => {
      expect(`a { color: ${value}; }`).toMatch(colorInPlace);
    },
  );

  test("use no named colour", () => {
    const found: string[] = [];
    for (const [path, css] of components) {
      for (const { property, value } of declarationsOf(withoutComments(css))) {
        // `black` in a mask is a shape, not a colour on screen.
        const allowed = property.includes("mask") ? ["black"] : [];
        for (const word of wordsOf(value)) {
          if (namedColors.has(word) && !allowed.includes(word)) {
            found.push(`${path}: ${property}: ${value}`);
          }
        }
      }
    }
    expect(found).toEqual([]);
  });

  test("use a colour of the system only for a contrast theme", () => {
    const found: string[] = [];
    let used = 0;
    for (const [path, css] of components) {
      const { inside, outside } = splitAt(withoutComments(css), FORCED_COLORS);
      used += declarationsOf(inside).filter(({ value }) =>
        wordsOf(value).some((word) => systemColors.has(word)),
      ).length;
      for (const { property, value } of declarationsOf(outside)) {
        if (wordsOf(value).some((word) => systemColors.has(word))) {
          found.push(`${path}: ${property}: ${value}`);
        }
      }
    }
    expect(found).toEqual([]);
    // The scan must see the colours that the contrast-theme rules do use.
    expect(used).toBeGreaterThan(5);
  });

  test("test a state of the control itself, never of anything inside it", () => {
    // A select holds options, and an option can be disabled or chosen too.
    // `:has(:disabled)` would paint a whole select for one such option.
    for (const [path, css] of components) {
      expect(withoutComments(css), path).not.toMatch(
        /:has\(\s*:(?:disabled|enabled|checked|invalid|required|read-only)\b/,
      );
    }
  });

  test("use only custom properties that exist", () => {
    for (const [path, css] of components) {
      const code = css.replace(/\/\*[\s\S]*?\*\//g, "");
      const local = new Set([...code.matchAll(/(--[a-z0-9-]+)\s*:/gi)].map((match) => match[1]));
      for (const match of code.matchAll(/var\(\s*(--[a-z0-9-]+)/gi)) {
        const name = match[1] ?? "";
        expect(properties.has(name) || local.has(name), `${name} in ${path}`).toBe(true);
      }
    }
  });

  test("load nothing from the network", () => {
    for (const [path, css] of Object.entries(sheets)) {
      expect(css, path).not.toMatch(/https?:\/\/|@import/);
    }
  });

  test("take the time of every change of state from a duration token", () => {
    let checked = 0;
    for (const [path, css] of components) {
      for (const { property, value } of declarationsOf(withoutComments(css))) {
        if (!/^(?:transition|animation)(?:-duration)?$/.test(property)) {
          continue;
        }
        if (value === "none" || /\binfinite\b/.test(value)) {
          continue;
        }
        checked += 1;
        for (const part of value.split(",")) {
          expect(part, `${path}: ${property}: ${value}`).toMatch(/var\(--duration(?:-fast|-slow)?\)/);
          // A time written in place would not stop for reduced motion.
          expect(part, `${path}: ${property}: ${value}`).not.toMatch(/\d(?:ms|s)\b/);
        }
      }
    }
    expect(checked).toBeGreaterThan(8);
  });

  test("let two things loop, and give each a still form for reduced motion", () => {
    const looping: string[] = [];
    for (const [path, css] of components) {
      const { inside, outside } = splitAt(withoutComments(css), REDUCED_MOTION);
      const steps = new Map(
        [...outside.matchAll(/@keyframes\s+([a-z-]+)\s*\{/gi)].map((match) => [
          match[1] ?? "",
          outside.slice(match.index, endOfBlock(outside, match.index + match[0].length - 1)),
        ]),
      );
      for (const rule of rulesOf(outside)) {
        if (!/animation:[^;]*\binfinite\b/.test(rule.body)) {
          continue;
        }
        const file = path.slice(path.lastIndexOf("/") + 1);
        looping.push(`${file} ${rule.selector}`);

        // The rule for reduced motion names the same element and sets its
        // animation again.
        const still = rulesOf(inside).find((reduced) => reduced.selector === rule.selector);
        const animation = /animation:\s*([^;]+);/.exec(still?.body ?? "")?.[1] ?? "";
        expect(animation, `${file} ${rule.selector}`).not.toBe("");

        // What is left must not move: no animation, or one that only fades.
        if (animation !== "none") {
          const name = animation.split(/\s+/)[0] ?? "";
          const frames = steps.get(name) ?? "";
          expect(frames, `${file} @keyframes ${name}`).toMatch(/opacity/);
          expect(frames, `${file} @keyframes ${name}`).not.toMatch(
            /transform|translate|rotate|scale|offset|top|left|right|bottom|width|height|margin|inset/,
          );
        }
      }
    }
    // docs/brand.md 3.5: the spinner of a busy control and the lit pilot light.
    expect(looping.sort()).toEqual(["PilotLight.module.css .lit", "Spinner.module.css .spinner"]);
  });
});
