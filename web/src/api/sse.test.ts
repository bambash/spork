import { describe, expect, test } from "vitest";

import { LineTooLongError, MAX_LINE_BYTES, SseParser, type ServerEvent } from "./sse";

const encoder = new TextEncoder();

/** Parses the chunks and returns the events. */
function parse(...chunks: (string | Uint8Array)[]): ServerEvent[] {
  const events: ServerEvent[] = [];
  const parser = new SseParser((event) => events.push(event));
  for (const chunk of chunks) {
    parser.push(typeof chunk === "string" ? encoder.encode(chunk) : chunk);
  }
  return events;
}

describe("SseParser", () => {
  test("reads an event with a name and data", () => {
    expect(parse('event: hello\ndata: {"a":1}\n\n')).toEqual([{ type: "hello", data: '{"a":1}' }]);
  });

  test("names an event without a name 'message'", () => {
    expect(parse("data: x\n\n")).toEqual([{ type: "message", data: "x" }]);
  });

  test("joins several data lines with a line break", () => {
    expect(parse("data: one\ndata: two\ndata:three\n\n")).toEqual([{ type: "message", data: "one\ntwo\nthree" }]);
  });

  test("takes CRLF, CR and LF as line ends", () => {
    expect(parse("event: a\r\ndata: 1\r\n\r\nevent: b\rdata: 2\r\rdata: 3\n\n")).toEqual([
      { type: "a", data: "1" },
      { type: "b", data: "2" },
      { type: "message", data: "3" },
    ]);
  });

  test("takes a line cut between two chunks", () => {
    expect(parse("ev", "ent: hel", "lo\nda", "ta: x", "\n", "\n")).toEqual([{ type: "hello", data: "x" }]);
  });

  test("takes CRLF cut between two chunks as one line end", () => {
    expect(parse("data: x\r", "\ndata: y\r", "\n\r", "\n")).toEqual([{ type: "message", data: "x\ny" }]);
  });

  test("takes a character cut between two chunks", () => {
    const bytes = encoder.encode("data: crème\n\n");
    const cut = bytes.indexOf(0xc3) + 1;
    expect(parse(bytes.subarray(0, cut), bytes.subarray(cut))).toEqual([{ type: "message", data: "crème" }]);
  });

  test("skips comment lines, such as the heartbeat", () => {
    expect(parse(": heartbeat\n\n: heartbeat\ndata: x\n\n")).toEqual([{ type: "message", data: "x" }]);
  });

  test("dispatches nothing for an event without data", () => {
    expect(parse("event: hello\n\n")).toEqual([]);
  });

  test("keeps a value without the space after the colon, and a field without a colon", () => {
    expect(parse("event:a\ndata\n\n")).toEqual([{ type: "a", data: "" }]);
  });

  test("ignores fields it does not use", () => {
    expect(parse("id: 7\nretry: 10\nother: z\ndata: x\n\n")).toEqual([{ type: "message", data: "x" }]);
  });

  test("waits for the blank line before it dispatches", () => {
    expect(parse("data: x\n")).toEqual([]);
  });

  test("refuses a line longer than 1 MiB, also across chunks", () => {
    const half = new Uint8Array(MAX_LINE_BYTES / 2 + 1).fill(0x61);
    expect(() => parse("data: ", half, half)).toThrow(LineTooLongError);
  });

  test("takes a line of exactly 1 MiB", () => {
    const line = new Uint8Array(MAX_LINE_BYTES).fill(0x61);
    line.set(encoder.encode("data: "));
    expect(parse(line, "\n\n")).toHaveLength(1);
  });
});
