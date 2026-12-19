import { describe, expect, test } from "vitest";

import { parseBlocks, parseInline, safeHref, type Block } from "./markdownParser";

// The reader stops nesting quotes and lists at a depth of 16. A block in the
// top level counts as depth 1, so the deepest nesting is 16 containers.
const MAX_NESTING = 17;

/** Counts how many quote and list blocks nest inside each other. */
function nestingOf(blocks: readonly Block[]): number {
  let deepest = 0;
  for (const block of blocks) {
    if (block.kind === "quote") {
      deepest = Math.max(deepest, 1 + nestingOf(block.children));
    } else if (block.kind === "list") {
      for (const item of block.items) {
        deepest = Math.max(deepest, 1 + nestingOf(item));
      }
    }
  }
  return deepest;
}

describe("safeHref", () => {
  test.each([
    ["https://example.com/a", "https://example.com/a"],
    ["http://example.com/", "http://example.com/"],
    ["mailto:team@example.com", "mailto:team@example.com"],
    ["javascript:alert(1)", null],
    ["JavaScript:alert(1)", null],
    ["data:text/html,x", null],
    ["/relative/path", null],
    ["", null],
  ])("%s gives %s", (raw, want) => {
    expect(safeHref(raw)).toBe(want);
  });
});

describe("parseBlocks", () => {
  test("reads a fence without its end as code up to the end of the text", () => {
    expect(parseBlocks("Intro\n\n```js\nlet a = 1;\nlet b")).toEqual([
      { kind: "paragraph", text: "Intro" },
      { kind: "code", lang: "js", text: "let a = 1;\nlet b" },
    ]);
  });

  test("ends a fence only with the same marker, at least as long", () => {
    expect(parseBlocks("````\n```\ninside\n````\nafter")).toEqual([
      { kind: "code", lang: "", text: "```\ninside" },
      { kind: "paragraph", text: "after" },
    ]);
  });

  test("keeps text with a pipe but no delimiter row as a paragraph", () => {
    expect(parseBlocks("a | b\nc | d")).toEqual([{ kind: "paragraph", text: "a | b\nc | d" }]);
  });

  test("reads an escaped pipe in a table cell as text", () => {
    expect(parseBlocks("| a | b |\n|---|---|\n| x \\| y | z |")).toEqual([
      { kind: "table", align: [null, null], head: ["a", "b"], rows: [["x | y", "z"]] },
    ]);
  });

  test("does not take a word after a hash as a heading", () => {
    expect(parseBlocks("#hashtag")).toEqual([{ kind: "paragraph", text: "#hashtag" }]);
  });

  test("returns without a throw for quote markers repeated on one line, and stops nesting", () => {
    let blocks: Block[] = [];
    expect(() => {
      blocks = parseBlocks(">".repeat(10000));
    }).not.toThrow();
    expect(nestingOf(blocks)).toBeGreaterThan(1);
    expect(nestingOf(blocks)).toBeLessThanOrEqual(MAX_NESTING);
  });

  test("reads a list nested 2000 levels deep without a throw, and stops nesting", () => {
    const source = Array.from({ length: 2000 }, (_, level) => `${" ".repeat(2 * level)}- item ${level}`).join("\n");
    let blocks: Block[] = [];
    expect(() => {
      blocks = parseBlocks(source);
    }).not.toThrow();
    expect(nestingOf(blocks)).toBeGreaterThan(1);
    expect(nestingOf(blocks)).toBeLessThanOrEqual(MAX_NESTING);
  });
});

describe("parseInline", () => {
  test("returns without a throw for 5000 nested emphasis openers", () => {
    const source = "**a ".repeat(5000) + "b" + " a**".repeat(5000);
    expect(() => parseInline(source)).not.toThrow();
  });
});
