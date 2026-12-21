import { describe, expect, test } from "vitest";

// Every style sheet of the workbench, as text. The gallery is a reference of
// the components and its grids are written for a wide page, so it is left out.
const sheets = import.meta.glob<string>("../**/*.css", {
  query: "?raw",
  import: "default",
  eager: true,
});

// The grid of the engine cards keeps its fixed minimum until the engine cards
// change. Remove this entry in that change.
const FIXED_GRID_ALLOWED = new Set(["../pages/engines/Engines.module.css"]);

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
    const violations: string[] = [];
    for (const [path, css] of checked) {
      // A declaration only: a media query such as (min-width: 56.25rem) is not one.
      for (const match of css.matchAll(/(?:^|[\s;{])min-width:\s*(\d*\.?\d+)rem/gm)) {
        if (Number(match[1]) > 20) {
          violations.push(`${path}: ${match[0]}`);
        }
      }
    }
    expect(violations).toEqual([]);
  });

  test("Button wraps, Segmented and Table hold their container rules", () => {
    // Button: a label wraps, balanced, and the button stays in its container.
    const button = sheet("Button.module.css");
    expect(button).toMatch(/white-space:\s*normal;/);
    expect(button).toMatch(/text-wrap:\s*balance;/);
    expect(button).toMatch(/max-width:\s*100%;/);
    expect(button).not.toMatch(/nowrap/);
    // Segmented: an inline-size container that stacks its options under 24rem.
    const segmented = sheet("Segmented.module.css");
    expect(segmented).toMatch(/container:\s*segmented\s*\/\s*inline-size;/);
    expect(segmented).toMatch(/@container segmented \(max-width:\s*24rem\)/);
    // Table: an inline-size container that stacks its rows under 36rem.
    const table = sheet("Table.module.css");
    expect(table).toMatch(/container:\s*stacked-table\s*\/\s*inline-size;/);
    expect(table).toMatch(/@container stacked-table \(max-width:\s*36rem\)/);
  });
});
