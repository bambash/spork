import { describe, expect, test } from "vitest";

import { parseBlocks, type Meter } from "./markdownParser";
import { ReplyReader } from "./replyReader";

// A seeded generator, so a failing case can be run again.
function generator(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// Pieces that a reply is built from. They weight toward the markers of the
// parser: fences, lists, tables, emphasis, links, a thinking block, and both
// kinds of line break. Some pieces hold a multi-unit character.
const PIECES = [
  "```",
  "~~~",
  "`",
  "``",
  "- ",
  "* ",
  "+ ",
  "1. ",
  "2) ",
  "> ",
  "# ",
  "## ",
  "---",
  "***",
  "| a | b |",
  "|---|:-:|",
  "|",
  "**",
  "*",
  "__",
  "_",
  "~~",
  '[link](https://example.com "t")',
  "[x](javascript:alert(1))",
  "<https://example.org>",
  "<think>",
  "</think>",
  "\r\n",
  "\n",
  "\n\n",
  "\r",
  "  ",
  " ",
  "\t",
  "é",
  "😀",
  "word",
  "1",
  "\\",
  "(",
  ")",
  "[",
  "]",
  "<",
  ">",
];

// Cuts a text into pieces of one to eight units. A cut may fall inside a
// surrogate pair or between "\r" and "\n", as a network read may.
function cutInto(text: string, rand: () => number): string[] {
  const pieces: string[] = [];
  let at = 0;
  while (at < text.length) {
    const size = 1 + Math.floor(rand() * 8);
    pieces.push(text.slice(at, at + size));
    at += size;
  }
  return pieces;
}

describe("ReplyReader", () => {
  test("gives the same blocks as one parse, for any split of the text", () => {
    for (let seed = 1; seed <= 3000; seed += 1) {
      const rand = generator(seed);
      let text = "";
      const count = 1 + Math.floor(rand() * 40);
      for (let k = 0; k < count; k += 1) {
        text += PIECES[Math.floor(rand() * PIECES.length)] ?? "";
      }
      const reader = new ReplyReader();
      let soFar = "";
      for (const piece of cutInto(text, rand)) {
        soFar += piece;
        expect(reader.update(soFar), `seed ${seed}, text ${JSON.stringify(soFar)}`).toEqual(parseBlocks(soFar));
      }
    }
  });

  test("keeps the object of a settled block from one update to the next", () => {
    const reader = new ReplyReader();
    const first = reader.update("# Title\n\nPara one.\n\nPara two");
    const heading = first[0];
    expect(heading).toMatchObject({ kind: "heading" });
    const second = reader.update("# Title\n\nPara one.\n\nPara two is longer.\n\nNext");
    const third = reader.update("# Title\n\nPara one.\n\nPara two is longer.\n\nNext\n\nMore");
    expect(second[0]).toBe(heading);
    expect(third[0]).toBe(heading);
    expect(second[1]).toMatchObject({ kind: "paragraph", text: "Para one." });
    expect(third[1]).toBe(second[1]);
  });

  test("starts again when the text is not an extension of the last text", () => {
    const reader = new ReplyReader();
    reader.update("a\n\nb\n\nc\n\nd");
    expect(reader.update("x\n\ny")).toEqual(parseBlocks("x\n\ny"));
    expect(reader.update("<think>\n\nq\n\nz")).toEqual(parseBlocks("<think>\n\nq\n\nz"));
  });

  test("streams a long reply in at most 4 times the steps of one parse", () => {
    const paragraphs = Array.from(
      { length: 1000 },
      (_, k) => `Paragraph ${k} has *emphasis* and a [link](https://example.com/${k}).`,
    );
    const final = paragraphs.join("\n\n");
    const once: Meter = { steps: 0 };
    parseBlocks(final, 0, once);

    const streamed: Meter = { steps: 0 };
    const reader = new ReplyReader(streamed);
    for (let end = 10; end < final.length + 10; end += 10) {
      reader.update(final.slice(0, end));
    }
    expect(reader.update(final)).toEqual(parseBlocks(final));
    expect(streamed.steps).toBeLessThanOrEqual(4 * once.steps);
  });
});
