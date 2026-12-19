// docs/brand.md records the exact values of the tokens and the font files.
// These tests keep the record true: a value that changes in the style sheets
// must change in the document too.

import type { UserConfig } from "vite";
import { describe, expect, test } from "vitest";

import brand from "../../../docs/brand.md?raw";
import makeConfig from "../../vite.config";
import { table, type Entry, type Flavoured, type StringKey } from "../strings";
import fontsCss from "./fonts.css?raw";
import { ICON_STROKE } from "./iconStroke";
import tokensCss from "./tokens.css?raw";
import { parseColorTokens, parseCustomProperties } from "./tokens";

const config = makeConfig({ command: "build", mode: "production", isSsrBuild: false, isPreview: false }) as UserConfig;

const tokens = parseColorTokens(tokensCss);
const properties = parseCustomProperties(tokensCss);

// The Latin font files of the packages. Each loads on demand as a data URL,
// and the length of its text gives the size of the file.
const fontFiles = import.meta.glob<string>(
  "../../node_modules/@fontsource-variable/*/files/*-latin-{wght,opsz}-{normal,italic}.woff2",
  { query: "?inline", import: "default" },
);

/** Returns the size of a font file of the packages, in bytes. */
async function bytesOf(file: string): Promise<number> {
  const path = Object.keys(fontFiles).find((key) => key.endsWith(`/files/${file}`));
  const url = path ? await fontFiles[path]?.() : undefined;
  const base64 = url?.slice(url.indexOf(",") + 1) ?? "";
  const padding = base64.endsWith("==") ? 2 : base64.endsWith("=") ? 1 : 0;
  return (base64.length / 4) * 3 - padding;
}

function number(text: string | undefined): number {
  return Number(text?.replaceAll(",", ""));
}

/** The cells of every table row of the document that starts with a token name. */
function rows(): Map<string, string[]> {
  const found = new Map<string, string[]>();
  for (const line of brand.split("\n")) {
    const cells = line
      .split("|")
      .slice(1, -1)
      .map((cell) => cell.trim());
    const name = /^`(--[a-z0-9-]+)`$/.exec(cells[0] ?? "")?.[1];
    // The first table of section 3.1 describes each colour in words. The
    // rows with values come after it, so the later row of a name wins.
    if (name) {
      found.set(name, cells.slice(1));
    }
  }
  return found;
}

const recorded = rows();

describe("docs/brand.md", () => {
  test("records every solid colour with the two values of the token file", () => {
    const solid = tokens.filter((token) => token.linen.alpha === 1 && token.castIron.alpha === 1);
    expect(solid.length).toBeGreaterThan(20);
    for (const token of solid) {
      const cells = recorded.get(token.name);
      expect(cells?.[0], `${token.name} in Linen`).toBe(`\`${token.linen.css}\``);
      expect(cells?.[1], `${token.name} in Cast iron`).toBe(`\`${token.castIron.css}\``);
    }
  });

  test("records every overlay with its share of ink or black", () => {
    const overlays = tokens.filter((token) => token.linen.alpha < 1 || token.castIron.alpha < 1);
    expect(overlays.map((token) => token.name)).toEqual([
      "--hover",
      "--press",
      "--scrim",
      "--shadow-color",
    ]);
    for (const token of overlays) {
      const cells = recorded.get(token.name);
      for (const [cell, color] of [
        [cells?.[0], token.linen],
        [cells?.[1], token.castIron],
      ] as const) {
        const percent = /at (\d+) %$/.exec(cell ?? "")?.[1];
        expect(Number(percent), `${token.name}: "${cell}"`).toBe(Math.round(color.alpha * 100));
        // Black has no lightness. Anything else is the ink of its theme.
        expect(cell?.startsWith("black"), `${token.name}: "${cell}"`).toBe(color.l === 0);
      }
    }
  });

  test("records the shape, layout and motion tokens with their values", () => {
    for (const name of [
      "--radius-control",
      "--radius-card",
      "--radius-round",
      "--line",
      "--line-strong",
      "--line-heavy",
      "--rail-width",
      "--pass-height",
      "--content-max",
      "--measure",
      "--duration-fast",
      "--duration",
      "--duration-slow",
      "--ease-out",
      "--ease-in-out",
    ]) {
      const cell = recorded.get(name)?.[0]?.replaceAll("`", "");
      expect(cell, name).toBe(properties.get(name));
    }
  });

  test("records the type scale", () => {
    const scale = [...properties.keys()].filter((name) => name.startsWith("--type-"));
    expect(scale.length).toBeGreaterThan(10);
    for (const name of scale) {
      const cells = recorded.get(name);
      expect(cells, name).toBeDefined();
      const value = properties.get(name) ?? "";
      // Resolve the parts of the `font` value that are tokens themselves.
      const resolved = value.replace(/var\((--[a-z0-9-]+)\)/g, (_all, part: string) => {
        return properties.get(part) ?? part;
      });
      const [, weight, size, line] =
        /^(?:italic )?(\d+) ([\d.]+rem) \/ ([\d.]+(?:rem)?) /.exec(resolved) ?? [];
      expect(cells?.[1], `${name} weight`).toBe(weight);
      expect(cells?.[2], `${name} size and line`).toBe(`${size} / ${line}`);
      expect(cells?.[0]?.includes("italic"), `${name} slant`).toBe(resolved.startsWith("italic"));
      const face = /"([^"]+)"/.exec(resolved)?.[1] ?? "";
      expect(cells?.[0]?.startsWith(face), `${name} face`).toBe(true);
    }
  });

  test("names the font files that the build ships, and no other", () => {
    const shipped = [...fontsCss.matchAll(/files\/([a-z0-9-]+\.woff2)/g)].map((match) => match[1]);
    const table = brand.slice(brand.indexOf("#### Packages"), brand.indexOf("#### Scale"));
    const named = [...table.matchAll(/`([a-z0-9-]+\.woff2)`/g)].map((match) => match[1]);
    expect(shipped).toHaveLength(4);
    expect(named.sort()).toEqual([...shipped].sort());
    for (const file of shipped) {
      const packageName = new RegExp(`(@fontsource-variable/[a-z-]+)/files/${file}`).exec(fontsCss)?.[1];
      const row = table.split("\n").find((line) => line.includes(`\`${file}\``)) ?? "";
      expect(row, file).toContain(`\`${packageName}\``);
    }
  });

  test("adds the bytes of the font files correctly", () => {
    const table = brand.slice(brand.indexOf("#### Packages"), brand.indexOf("#### Scale"));
    const bytes = [...table.matchAll(/\| ([\d,]+) \|$/gm)].map((match) => number(match[1]));
    const total = number(/add ([\d,]+) bytes/.exec(table)?.[1]);
    expect(bytes).toHaveLength(4);
    expect(bytes.reduce((sum, value) => sum + value, 0)).toBe(total);
  });

  test("gives the true size of each font file that the build ships", async () => {
    const table = brand.slice(brand.indexOf("#### Packages"), brand.indexOf("#### Scale"));
    const shipped = [...fontsCss.matchAll(/files\/([a-z0-9-]+\.woff2)/g)].map(
      (match) => match[1] ?? "",
    );
    expect(shipped).toHaveLength(4);
    for (const file of shipped) {
      const row = table.split("\n").find((line) => line.includes(`\`${file}\``)) ?? "";
      const stated = number(/\| ([\d,]+) \|$/.exec(row)?.[1]);
      expect(stated, file).toBeGreaterThan(10_000);
      expect(await bytesOf(file), file).toBe(stated);
    }
  });

  test("gives the true size of the italic file that a page may add", async () => {
    const stated = number(/Hyperlegible Next \(([\d,]+) bytes\)/.exec(brand.replace(/\s+/g, " "))?.[1]);
    expect(stated).toBeGreaterThan(10_000);
    expect(await bytesOf("atkinson-hyperlegible-next-latin-wght-italic.woff2")).toBe(stated);
  });

  test("records the stroke of the icons", () => {
    const section = brand.slice(brand.indexOf("### 3.4 Icons"), brand.indexOf("### 3.5 Motion"));
    expect(section).toContain(`\`${ICON_STROKE}\``);
  });

  test("records the smaller size of the page title", () => {
    const scale = brand.slice(brand.indexOf("#### Scale"), brand.indexOf("### 3.3"));
    expect(scale).toContain("`--text-title-narrow`");
    expect(scale).toContain(properties.get("--text-title-narrow"));
  });
});

describe("the vocabulary of docs/brand.md", () => {
  const section = brand.slice(brand.indexOf("### Vocabulary"), brand.indexOf("## 3. Look"));
  // The rows of the table: the literal term, the flavoured term, and the place.
  const listed = section
    .split("\n")
    .map((line) =>
      line
        .split("|")
        .slice(1, -1)
        .map((cell) => cell.trim()),
    )
    .filter((cells) => cells.length === 3 && cells[0] !== "Literal" && !/^-+$/.test(cells[0] ?? ""));

  const flavoured = (Object.entries(table) as [StringKey, Entry][]).filter(
    (entry): entry is [StringKey, Flavoured] => typeof entry[1] !== "string",
  );

  test("is found", () => {
    expect(listed.length).toBeGreaterThan(20);
    expect(flavoured.length).toBeGreaterThan(20);
  });

  test.each(flavoured)("lists the flavoured string %s with its literal twin", (_key, entry) => {
    const row = listed.find(
      ([literal, flavour]) => literal === entry.literal && flavour === entry.flavoured,
    );
    expect(row, `${entry.literal} | ${entry.flavoured}`).toBeDefined();
    // The row says where the flavour may show.
    expect(row?.[2]).not.toBe("");
  });

  test("lists each pair once", () => {
    const pairs = listed.map(([literal, flavour]) => `${literal} | ${flavour}`);
    expect(pairs).toEqual([...new Set(pairs)]);
  });
});

describe("the browsers of docs/brand.md", () => {
  test("are the ones that the build is made for", () => {
    const targets = config.build?.cssTarget;
    const built = (Array.isArray(targets) ? targets : []).map((target) => {
      const [, name = "", version = ""] = /^([a-z]+)([\d.]+)$/.exec(target) ?? [];
      return `${name.slice(0, 1).toUpperCase()}${name.slice(1)} ${version}`;
    });
    expect(built).toHaveLength(4);

    const paragraph =
      brand
        .replace(/\s+/g, " ")
        .split(/(?<=\.) (?=[A-Z])/)
        .find((sentence) => sentence.includes("The workbench therefore needs")) ?? "";
    const named = [...paragraph.matchAll(/\b(Chrome|Edge|Firefox|Safari) ([\d.]+\d)/g)].map(
      (match) => `${match[1]} ${match[2]}`,
    );
    expect(named.sort()).toEqual([...built].sort());
  });
});
