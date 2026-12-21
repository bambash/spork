// Reads a streamed reply block by block. A block that cannot change as the
// text grows is kept, and only the blocks after it are read again. The result
// is the same as one parse of the whole text.
//
// A reply only grows, so a line that is followed by a newline never changes.
// A block is settled when every line it reads is complete. The lines a block
// reads run to the first line that is not blank after it, plus one line of
// look-ahead (a table delimiter row is read from the line after a header).

import { parseBlockLines, splitLines, type Block, type Meter } from "./markdownParser";

/** Runs a callback on a later frame. It returns a function that cancels the callback. */
export type FrameScheduler = (callback: () => void) => () => void;

/** The frame of the browser. */
export const animationFrame: FrameScheduler = (callback) => {
  const id = requestAnimationFrame(() => callback());
  return () => cancelAnimationFrame(id);
};

// Tells whether a block that ends before `end` reads only complete lines. The
// last line of the text is partial, so a read that reaches it is not settled.
function isSettled(lines: readonly string[], end: number, last: number): boolean {
  let at = end;
  while (at < lines.length && (lines[at] ?? "").trim() === "") {
    at += 1;
  }
  return at + 1 < last;
}

/**
 * The blocks of a reply that grows. Call update with each new text. The text
 * must start with the text of the call before, or the reader starts again.
 */
export class ReplyReader {
  private source = "";
  private settled: Block[] = [];
  // The line where the next block that is read starts: the end of the last settled block.
  private resume = 0;
  private readonly meter: Meter | undefined;

  constructor(meter?: Meter) {
    this.meter = meter;
  }

  /** Returns the blocks of the text. Each settled block keeps its object from one call to the next. */
  update(text: string): Block[] {
    if (!text.startsWith(this.source)) {
      this.settled = [];
      this.resume = 0;
    }
    this.source = text;
    const lines = splitLines(text);
    const last = lines.length - 1;
    const read = parseBlockLines(lines, this.resume, this.meter);
    let count = 0;
    for (const block of read.blocks) {
      const end = read.ends[count];
      if (end === undefined || !isSettled(lines, end, last)) {
        break;
      }
      this.settled.push(block);
      this.resume = end;
      count += 1;
    }
    return [...this.settled, ...read.blocks.slice(count)];
  }
}
