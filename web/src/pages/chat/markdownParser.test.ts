import { describe, expect, test } from "vitest";

import {
  parseBlockLines,
  parseBlocks,
  parseInline,
  safeHref,
  splitLines,
  type Block,
  type Inline,
  type Meter,
} from "./markdownParser";
import * as reference from "./markdownParser.reference";

// The reader stops nesting quotes and lists at a depth of 16. A block in the
// top level counts as depth 1, so the deepest nesting is 16 containers.
const MAX_NESTING = 17;

// The most steps that one character of a text may cost, on any hostile input.
// The worst family measured in this file costs 51 steps per character: one line
// of "- " repeated, where each of the 16 levels of list nesting reads the line again.
const MAX_STEPS_PER_CHARACTER = 64;

// The bounds of a table in the parser. A test below holds the parser to them.
const MAX_TABLE_COLUMNS = 64;
const MAX_TABLE_CELLS = 20000;

/** Counts the pipes of a text. A header with 64 pipes or more has 65 cells or more. */
function pipesIn(text: string): number {
  return text.split("|").length - 1;
}

/** Counts the nodes of a tree: each block, each table cell, and each inline part. */
function nodesOf(blocks: readonly Block[]): number {
  let count = 0;
  const inline = (parts: readonly Inline[]): void => {
    for (const part of parts) {
      count += 1;
      if (part.kind === "strong" || part.kind === "em" || part.kind === "del" || part.kind === "link") {
        inline(part.children);
      }
    }
  };
  for (const block of blocks) {
    count += 1;
    if (block.kind === "paragraph" || block.kind === "heading") {
      inline(parseInline(block.text));
    } else if (block.kind === "quote") {
      count += nodesOf(block.children);
    } else if (block.kind === "list") {
      for (const item of block.items) {
        count += nodesOf(item);
      }
    } else if (block.kind === "table") {
      count += block.head.length + block.rows.reduce((sum, row) => sum + row.length, 0);
    }
  }
  return count;
}

/** A header of the given number of columns, a delimiter row for it, and rows of one short cell. */
function wideTable(columns: number, rows: number): string {
  const header = Array.from({ length: columns }, () => "a").join("|");
  const delimiter = Array.from({ length: columns }, () => "-").join("|");
  return `${header}\n${delimiter}\n${"x|\n".repeat(rows)}`;
}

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

/** Returns the addresses of every link in the parts, at any depth. */
function hrefsOf(parts: readonly Inline[]): string[] {
  const hrefs: string[] = [];
  for (const part of parts) {
    if (part.kind === "link") {
      hrefs.push(part.href, ...hrefsOf(part.children));
    } else if (part.kind === "strong" || part.kind === "em" || part.kind === "del") {
      hrefs.push(...hrefsOf(part.children));
    }
  }
  return hrefs;
}

/** Reads a text the way the chat draws it: its blocks, then the inline parts of each block. */
function parseAll(text: string, meter: Meter): void {
  const walk = (blocks: readonly Block[]): void => {
    for (const block of blocks) {
      if (block.kind === "paragraph" || block.kind === "heading") {
        parseInline(block.text, 0, meter);
      } else if (block.kind === "quote") {
        walk(block.children);
      } else if (block.kind === "list") {
        for (const item of block.items) {
          walk(item);
        }
      } else if (block.kind === "table") {
        for (const cell of [...block.head, ...block.rows.flat()]) {
          parseInline(cell, 0, meter);
        }
      }
    }
  };
  walk(parseBlocks(text, 0, meter));
}

/** Counts the steps of a parse of the text. */
function stepsOf(text: string): number {
  const meter: Meter = { steps: 0 };
  parseAll(text, meter);
  return meter.steps;
}

/** A seeded random number generator, so that a failing case can be read again. */
function seeded(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let value = state;
    value = Math.imul(value ^ (value >>> 15), value | 1);
    value ^= value + Math.imul(value ^ (value >>> 7), value | 61);
    return ((value ^ (value >>> 14)) >>> 0) / 4294967296;
  };
}

const CHARACTERS = [
  "*", "_", "~", "`", "[", "]", "(", ")", "<", ">", "|", "#", "-", ":", "\n", "\r", " ", "\t", "\\", '"',
  "a", "b", "1", ".", "+", "h", "t", "p", "/", "\u2028", "!", "\u00a0", "x",
];

const PIECES = [
  "- ", "1. ", "2) ", "> ", "# ", "## ", "```", "~~~", "|", "|---|", "---", "***", "* ", "  ", "    ", "\n",
  "\n\n", "a", "*b*", "[l](http://x.y)", "`c`", "<http://a.b>", " ", ":", "\r\n", "\u2028", '"t"', "|:-:|",
  "![i](https://img.example/x.png)", "[a](javascript:x)", "<a:b>", "**", "__",
];

/** Makes a random text of up to 2,000 characters, from characters or from Markdown pieces. */
function randomText(random: () => number, fromPieces: boolean): string {
  const length = Math.floor(random() * 2001);
  const pool = fromPieces ? PIECES : CHARACTERS;
  let text = "";
  while (text.length < length) {
    text += pool[Math.floor(random() * pool.length)] ?? "";
  }
  return text.slice(0, length);
}

/**
 * Makes a text of the hostile family that is at least the length. It uses the
 * fewest repeats that reach the length, so the family keeps its end.
 */
function sized(make: (n: number) => string, length: number): string {
  let high = 1;
  while (make(high).length < length) {
    high *= 2;
  }
  let low = high / 2;
  while (high - low > 1) {
    const middle = Math.floor((low + high) / 2);
    if (make(middle).length < length) {
      low = middle;
    } else {
      high = middle;
    }
  }
  return make(high);
}

// Families of hostile text. Each one takes n repeats.
const HOSTILE: Readonly<Record<string, (n: number) => string>> = {
  "*a": (n) => "*a ".repeat(n),
  "_a": (n) => "_a ".repeat(n),
  "~~a": (n) => "~~a ".repeat(n),
  "**a ... a**": (n) => "**a ".repeat(n) + "b" + " a**".repeat(n),
  "markers in turn": (n) => "*_~".repeat(n),
  "nested links and emphasis": (n) => "*_~[x](".repeat(n) + "y" + ")".repeat(n),
  "*": (n) => "*".repeat(n),
  "**": (n) => "**".repeat(n),
  "__": (n) => "__".repeat(n),
  "[": (n) => "[".repeat(n),
  "[...](xxx": (n) => "[a ".repeat(n) + "](xxx",
  "[...](x": (n) => "[".repeat(n) + "](" + "x".repeat(n),
  "backtick runs": (n) => {
    let text = "";
    for (let run = 1; text.length < 2 * n; run += 1) {
      text += "`".repeat(run) + " a ";
    }
    return text;
  },
  "table delimiter": (n) => "a|b\n|-" + " ".repeat(n) + "x",
  "heading spaces": (n) => "#" + " ".repeat(n) + "x",
  "quote markers": (n) => ">".repeat(n),
  "quote and text": (n) => "> ".repeat(n) + "x",
  "nested list": (n) =>
    Array.from({ length: n }, (_, level) => " ".repeat(Math.min(2 * level, 60)) + "- item").join("\n"),
  "list items on a line": (n) => "- ".repeat(n) + "x",
  "fence that never closes": (n) => "```\n" + "a\n".repeat(n),
  "very long line": (n) => "a ".repeat(n),
  "autolink openers": (n) => "<a:".repeat(n),
  "backslashes": (n) => "\\".repeat(n),
  "table rows": (n) => "| a | b | c |\n|---|---|---|\n" + "| x | y | z |\n".repeat(n),
  "wide header, short rows": (n) => wideTable(MAX_TABLE_COLUMNS, n),
  "prose with markup": (n) => "word *em* and `code` [link](https://example.com) ".repeat(n),
};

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

  test("keeps an escaped marker and raw HTML as text", () => {
    const source = "\\*not em\\* <b>tag</b> <script>x</script>";
    expect(parseInline(source)).toEqual([{ kind: "text", text: "*not em* <b>tag</b> <script>x</script>" }]);
  });

  test("keeps an image as text and a link", () => {
    expect(parseInline("![alt](https://example.com/a.png)")).toEqual([
      { kind: "text", text: "!" },
      { kind: "link", href: "https://example.com/a.png", children: [{ kind: "text", text: "alt" }] },
    ]);
  });

  test.each([
    "[x](javascript:alert(1))",
    "[x](JavaScript:alert(1))",
    "[x](data:text/html,<b>x</b>)",
    "[x](vbscript:msgbox)",
    "<javascript:alert(1)>",
    "<data:text/html,x>",
    "[x](/relative)",
    "[x](ftp://example.com/a)",
    "[x](//example.com)",
    "[x](file:///etc/passwd)",
  ])("never makes a link from %s", (source) => {
    expect(hrefsOf(parseInline(source))).toEqual([]);
  });

  test("never makes a link with a scheme outside http, https and mailto", () => {
    const random = seeded(4242);
    for (let k = 0; k < 500; k++) {
      for (const href of hrefsOf(parseInline(randomText(random, k % 2 === 0)))) {
        expect(/^(https?:|mailto:)/.test(href)).toBe(true);
      }
    }
  });
});

describe("the parser against the reference", () => {
  const WELL_FORMED = [
    "# Title\n\nA paragraph with *em*, **strong**, ~~gone~~ and `code`.",
    "- one\n- two\n  - nested\n- three",
    "1. first\n2. second",
    "> quoted\n> more\n>\n> > deeper",
    "| a | b |\n|:---|---:|\n| 1 | 2 |\n| 3 |",
    "```ts\nconst x = 1;\n```\n\n~~~\nplain\n~~~",
    '[site](https://example.com "title") and <https://example.org/x> and [m](mailto:a@example.com)',
    "---\n\n***\n\n___",
    "Line one\nline two\n\n## Heading ##",
    "snake_case_name and 2*3*4",
    "A [link](https://a.example/(x)) with parens",
    "A `` code with ` backtick `` span",
    "> - list in quote\n>   continued",
    "1) paren style\n2) second",
    "Text with \\| pipe and \\* star",
    "- [ ] task\n- [x] done",
    "\\`not code\\` and ``` inline ```",
    "Hard\r\nbreak\rhere",
  ];

  test.each(WELL_FORMED)("gives the reference tree for %j", (text) => {
    expect(parseBlocks(text)).toEqual(reference.parseBlocks(text));
    expect(parseInline(text)).toEqual(reference.parseInline(text));
  });

  // The generator keeps each text under 64 pipes. A header with more cells is
  // the planned difference below, so the comparison covers the texts inside
  // the bounds only.
  test("matches the reference parser on random text", () => {
    const random = seeded(20260101);
    for (let k = 0; k < 2000; k++) {
      const text = randomText(random, k % 2 === 0);
      if (pipesIn(text) >= MAX_TABLE_COLUMNS) {
        continue;
      }
      expect(parseBlocks(text)).toEqual(reference.parseBlocks(text));
      expect(parseInline(text)).toEqual(reference.parseInline(text));
    }
  });
});

describe("the cost of a parse", () => {
  test("parses a line of 20,000 unclosed markers in linear steps", () => {
    const lines = [
      "*a ".repeat(20000),
      "_a ".repeat(20000),
      "~~a ".repeat(20000),
      "**a ".repeat(10000) + "b" + " a**".repeat(10000),
      "[".repeat(20000),
      "[a ".repeat(10000) + "](xxx",
      "a|b\n|-" + " ".repeat(20000) + "x",
      "#" + " ".repeat(20000) + "x",
    ];
    for (const line of lines) {
      expect(stepsOf(line)).toBeLessThanOrEqual(MAX_STEPS_PER_CHARACTER * line.length);
    }
  });

  test("grows linearly on each hostile input", () => {
    for (const [name, make] of Object.entries(HOSTILE)) {
      const small = stepsOf(make(20000));
      const large = stepsOf(make(40000));
      expect(small, name).toBeGreaterThan(0);
      expect(large / small, name).toBeLessThanOrEqual(2.1);
    }
  }, 120000);

  test("parses 1 MiB of hostile text in at most 64 steps per character", () => {
    const length = 1 << 20;
    for (const [name, make] of Object.entries(HOSTILE)) {
      const text = sized(make, length);
      expect(text.length, name).toBeGreaterThanOrEqual(length);
      expect(stepsOf(text) / text.length, name).toBeLessThanOrEqual(MAX_STEPS_PER_CHARACTER);
    }
  }, 300000);

  test("holds the tree of a wide header to a node per character at most", () => {
    for (const rows of [20000, 40000]) {
      const text = wideTable(MAX_TABLE_COLUMNS, rows);
      expect(nodesOf(parseBlocks(text)), `rows ${rows}`).toBeLessThanOrEqual(text.length);
    }
  }, 120000);
});

describe("the bounds of a table", () => {
  // Planned differences from the reference parser: the reference reads these
  // headers and tables without a bound.

  test("reads a header of 64 columns as a table", () => {
    const blocks = parseBlocks(wideTable(64, 2));
    expect(blocks[0]?.kind).toBe("table");
    expect(reference.parseBlocks(wideTable(64, 2))[0]?.kind).toBe("table");
  });

  test("reads a header of 65 columns as paragraph text, where the reference reads a table", () => {
    const text = wideTable(65, 2);
    expect(parseBlocks(text)).toEqual([{ kind: "paragraph", text: text.trimEnd() }]);
    expect(reference.parseBlocks(text)[0]?.kind).toBe("table");
  });

  test("ends a table at the cell budget and reads the next lines as blocks, with no line lost", () => {
    const rows = 400;
    const tableRows = Math.floor(MAX_TABLE_CELLS / MAX_TABLE_COLUMNS) - 1;
    const text = `${wideTable(MAX_TABLE_COLUMNS, rows)}# after\n`;
    const blocks = parseBlocks(text);
    const table = blocks[0];
    expect(table?.kind).toBe("table");
    if (table?.kind !== "table") {
      return;
    }
    expect(table.rows).toHaveLength(tableRows);
    expect(table.head).toHaveLength(MAX_TABLE_COLUMNS);
    expect((1 + table.rows.length) * table.head.length).toBeLessThanOrEqual(MAX_TABLE_CELLS);
    // The rows left over are paragraph text, and the heading follows them.
    const rest = blocks.slice(1);
    expect(rest).toEqual([
      { kind: "paragraph", text: Array.from({ length: rows - tableRows }, () => "x|").join("\n") },
      { kind: "heading", level: 1, text: "after" },
    ]);
  });

  test("reads a link with 200,000 children without a throw", () => {
    // Each repeat is one code span and one space of text: 200,000 parts in all.
    // The target is unsafe, so the children replace the link.
    let parts: Inline[] = [];
    expect(() => {
      parts = parseInline(`[${"`a` ".repeat(100000)}](javascript:x)`);
    }).not.toThrow();
    expect(parts).toHaveLength(200000);
    expect(parts[0]).toEqual({ kind: "code", text: "a" });
    expect(parts[1]).toEqual({ kind: "text", text: " " });
  });
});

describe("safeHref before the URL parser", () => {
  // Each target is compared with the reference parser's answer, which reads
  // a link for a target only when the URL parser accepts it.
  test.each(["", "example.com", "relative/path", "/relative", "a", "#fragment", "?query"])(
    "gives the reference answer for the target %j",
    (target) => {
      const source = `[x](${target})`;
      expect(parseInline(source)).toEqual(reference.parseInline(source));
    },
  );

  test("gives no link for a target with no colon", () => {
    expect(safeHref("example.com")).toBeNull();
    expect(safeHref("")).toBeNull();
  });

  test("resumes a parse at the end of a block, and gives the blocks that one parse gives", () => {
    const text = "# Head\n\n- a\n- b\n\n| x | y |\n|---|---|\n| 1 | 2 |\n\nLast para\r\nwith a break";
    const lines = splitLines(text);
    const whole = parseBlockLines(lines, 0);
    expect(whole.blocks).toEqual(parseBlocks(text));
    expect(whole.ends).toHaveLength(whole.blocks.length);
    for (let k = 0; k < whole.blocks.length; k += 1) {
      const resumed = parseBlockLines(lines, whole.ends[k] ?? lines.length);
      expect(resumed.blocks).toEqual(whole.blocks.slice(k + 1));
    }
  });
});
