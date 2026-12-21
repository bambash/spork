import { describe, expect, test } from "vitest";

// Every style sheet of the workbench, as text. The gallery is a reference of
// the components and its grids are written for a wide page, so it is left out.
const sheets = import.meta.glob<string>("../**/*.css", {
  query: "?raw",
  import: "default",
  eager: true,
});

// A fixed grid minimum that is allowed for now, by file, with the pattern it
// holds. The entry lapses with its pattern: the test below fails once the file
// no longer holds it, so the entry is removed with the change that removes the
// pattern.
const FIXED_GRID_ALLOWED: ReadonlyMap<string, RegExp> = new Map([
  ["../pages/engines/Engines.module.css", /minmax\(\s*20rem\s*,/],
]);

// Longest plain length that a declaration may hold: the width of the narrowest
// content box the workbench shows, 360 CSS pixels less the gutters.
const WIDTH_LIMIT_REM = 20;

function withoutComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, "");
}

// The sheets the narrow guard checks, comments removed.
const checked = Object.entries(sheets)
  .filter(([path]) => !path.startsWith("../pages/gallery/"))
  .map(([path, css]) => [path, withoutComments(css)] as const);

function sheet(name: string): string {
  const found = sheets[`./${name}`];
  if (found === undefined) {
    throw new Error(`no style sheet named ${name}`);
  }
  return withoutComments(found);
}

/** The headers of the blocks that enclose an index, outermost first. */
function enclosing(css: string, index: number): string[] {
  const stack: string[] = [];
  let start = 0;
  for (let i = 0; i < index; i++) {
    const char = css[i];
    if (char === "{") {
      stack.push(css.slice(start, i).trim());
      start = i + 1;
    } else if (char === "}") {
      stack.pop();
      start = i + 1;
    } else if (char === ";") {
      start = i + 1;
    }
  }
  return stack;
}

/**
 * The width that a media or container query of a block requires, when the
 * query is a plain min-width. A negated query, such as `not all and`, does not
 * count: it applies below that width.
 */
function requiredWidth(header: string): number | undefined {
  if (!/^@(?:media|container)\b/.test(header) || /\bnot\b/.test(header)) {
    return undefined;
  }
  const match = /\(\s*min-width:\s*(\d*\.?\d+)rem\s*\)/.exec(header);
  return match === null ? undefined : Number(match[1]);
}

/**
 * The min-width declarations that are wider than the limit and that apply at
 * every width. A declaration inside a query that requires at least as much
 * width as it declares cannot overflow, so it is not a violation.
 */
function narrowViolations(css: string): string[] {
  const violations: string[] = [];
  for (const match of css.matchAll(/(?:^|[\s;{])min-width:\s*(\d*\.?\d+)rem/gm)) {
    const declared = Number(match[1]);
    if (declared <= WIDTH_LIMIT_REM || match.index === undefined) {
      continue;
    }
    const gated = enclosing(css, match.index).some((header) => {
      const required = requiredWidth(header);
      return required !== undefined && required >= declared;
    });
    if (!gated) {
      violations.push(match[0].trim());
    }
  }
  return violations;
}

describe("narrow layout guard", () => {
  test("reads the style sheets outside the gallery", () => {
    expect(checked.length).toBeGreaterThan(20);
    expect(checked.map(([path]) => path)).toContain("./Button.module.css");
  });

  test("no CSS module has a fixed rem minimum in a grid track", () => {
    // A minimum written as a plain length cannot shrink below a narrow page.
    // The form min(<length>, 100%) is allowed.
    const fixed = /minmax\(\s*\d*\.?\d+rem\s*,/;
    const violations = checked
      .filter(([path]) => !FIXED_GRID_ALLOWED.has(path))
      .filter(([, css]) => fixed.test(css))
      .map(([path]) => path);
    expect(violations).toEqual([]);
  });

  test("no CSS module has a fixed min-width above 20rem", () => {
    const violations = checked.flatMap(([path, css]) =>
      narrowViolations(css).map((declaration) => `${path}: ${declaration}`),
    );
    expect(violations).toEqual([]);
  });

  test("the min-width check reads declarations, not media queries", () => {
    // A plain declaration is a violation.
    expect(narrowViolations(".a { min-width: 25rem; }")).toHaveLength(1);
    // A query that requires the width does not overflow, so it passes.
    expect(narrowViolations("@media (min-width: 40rem) { .a { min-width: 25rem; } }")).toEqual([]);
    // A negated query applies below its width, so it does not gate.
    expect(narrowViolations("@media not all and (min-width: 40rem) { .a { min-width: 25rem; } }")).toHaveLength(1);
    // A query that requires less than the declaration does not gate it.
    expect(narrowViolations("@container x (min-width: 22rem) { .a { min-width: 25rem; } }")).toHaveLength(1);
    // A media query on its own is not a declaration.
    expect(narrowViolations("@media (min-width: 56.25rem) { .a { color: red; } }")).toEqual([]);
  });

  test("the exemption holds only while its file has the pattern it exempts", () => {
    for (const [path, pattern] of FIXED_GRID_ALLOWED) {
      expect(sheets[path], `${path} is read`).toBeDefined();
      expect(withoutComments(sheets[path] ?? ""), `${path} still has the fixed grid`).toMatch(pattern);
    }
  });

  test("Button wraps, Segmented and Table hold their container rules", () => {
    // Button: a label wraps, balanced, with block padding, and stays in its container.
    const button = sheet("Button.module.css");
    expect(button).toMatch(/white-space:\s*normal;/);
    expect(button).toMatch(/text-wrap:\s*balance;/);
    expect(button).toMatch(/max-width:\s*100%;/);
    expect(button).toMatch(/padding-block:\s*var\(--space-1\);/);
    expect(button).not.toMatch(/nowrap/);
    // Segmented: no container of its own, so it has a width from its parent.
    // It stacks only through data-stacked, which the measure sets.
    const segmented = sheet("Segmented.module.css");
    expect(segmented).not.toMatch(/container/);
    expect(segmented).toMatch(/\.root\[data-stacked\] \.track/);
    // Table: an inline-size container that stacks its rows under 36rem.
    const table = sheet("Table.module.css");
    expect(table).toMatch(/container:\s*stacked-table\s*\/\s*inline-size;/);
    expect(table).toMatch(/@container stacked-table \(max-width:\s*36rem\)/);
  });
});
