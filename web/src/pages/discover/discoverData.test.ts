import { describe, expect, test } from "vitest";

import {
  CARD_MAX_CHARS,
  CARD_MAX_LINE_CHARS,
  CARD_MAX_PARAGRAPH_LINES,
  cardSource,
  EMPTY_SEARCH,
  formatKey,
  kindKey,
  limitCard,
  searchQuery,
  toSort,
} from "./discoverData";

describe("searchQuery", () => {
  test("trims the text and leaves out an empty text, the format any and an empty task", () => {
    expect(searchQuery({ ...EMPTY_SEARCH, text: "  heron  " })).toEqual({ q: "heron", sort: "downloads" });
    expect(searchQuery(EMPTY_SEARCH)).toEqual({ sort: "downloads" });
    expect(searchQuery({ text: "   ", format: "any", task: "", sort: "likes" })).toEqual({ sort: "likes" });
  });

  test("sends the filters that are set and always sends the sort", () => {
    expect(
      searchQuery({ text: "heron", format: "gguf", task: "text-generation", sort: "updated" }),
    ).toEqual({ q: "heron", format: "gguf", task: "text-generation", sort: "updated" });
  });
});

describe("toSort", () => {
  test("returns downloads for a value that is no order", () => {
    expect(toSort("random")).toBe("downloads");
    expect(toSort("trending")).toBe("trending");
  });
});

describe("formatKey and kindKey", () => {
  test("map every format and kind to its label", () => {
    expect(formatKey("pack")).toBe("discover.format.pack");
    expect(formatKey("gguf")).toBe("discover.format.gguf");
    expect(formatKey("safetensors")).toBe("discover.format.safetensors");
    expect(formatKey("")).toBe("discover.format.any");
    expect(kindKey("pack")).toBe("discover.kind.pack");
    expect(kindKey("gguf")).toBe("discover.kind.gguf");
    expect(kindKey("checkpoint")).toBe("discover.kind.checkpoint");
  });
});

describe("limitCard", () => {
  test("cuts a text over the limit and says so", () => {
    // Lines of 1000 characters, each under the line limit, so only the whole-text cut applies.
    const card = Array.from({ length: 120 }, () => "x".repeat(1000)).join("\n\n");
    const result = limitCard(card);
    expect(result.text).toHaveLength(CARD_MAX_CHARS);
    expect(result.shortened).toBe(true);
  });

  test("cuts a long line and says so, and keeps the next line", () => {
    const result = limitCard(`${"x".repeat(CARD_MAX_LINE_CHARS + 5)}\nshort`);
    expect(result.text.split("\n")).toEqual(["x".repeat(CARD_MAX_LINE_CHARS), "short"]);
    expect(result.shortened).toBe(true);
  });

  test("leaves a normal card unchanged", () => {
    const card = "# Title\n\nSome text.\n\n- one\n- two";
    expect(limitCard(card)).toEqual({ text: card, shortened: false });
  });

  test("splits a paragraph of 500 lines into paragraphs of at most 200 lines", () => {
    const card = Array.from({ length: 500 }, () => "line").join("\n");
    const result = limitCard(card);
    const paragraphs = result.text.split("\n\n");
    expect(paragraphs).toHaveLength(3);
    for (const paragraph of paragraphs) {
      expect(paragraph.split("\n").length).toBeLessThanOrEqual(CARD_MAX_PARAGRAPH_LINES);
    }
    expect(result.shortened).toBe(false);
  });

  test("inserts nothing inside a fenced block of 500 lines", () => {
    const card = ["```", ...Array.from({ length: 500 }, () => "code"), "```"].join("\n");
    expect(limitCard(card)).toEqual({ text: card, shortened: false });
  });
});

describe("cardSource", () => {
  test("turns an image into its alt text and a badge link into the link text", () => {
    expect(cardSource("![A heron](https://example.com/h.png)")).toBe("A heron");
    expect(cardSource("[![build](https://example.com/b.svg)](https://example.com/ci)")).toBe(
      "[build](https://example.com/ci)",
    );
  });

  test("removes HTML tags and comments outside code", () => {
    expect(cardSource('<div align="center">x</div>')).toBe("x");
    expect(cardSource("<!-- hidden -->shown")).toBe("shown");
  });

  test("cuts a comment only outside a fenced block", () => {
    expect(cardSource("```\n<!-- x\n```\nafter <!-- c --> end")).toBe("```\n<!-- x\n```\nafter  end");
  });

  test("keeps a tag inside a code span, inside a fenced block and an address in angle brackets", () => {
    expect(cardSource("use `<s>` here")).toBe("use `<s>` here");
    expect(cardSource("```\n<script>x</script>\n```")).toBe("```\n<script>x</script>\n```");
    expect(cardSource("<https://example.com>")).toBe("<https://example.com>");
  });
});
