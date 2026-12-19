// A parser of server-sent events, as the HTML standard defines the format
// (section 9.2.6). The browser's own EventSource cannot send a header, so the
// workbench reads the stream with fetch and parses it here.

/** The longest line that the parser takes, in bytes: 1 MiB. */
export const MAX_LINE_BYTES = 1 << 20;

/** One event of the stream. */
export interface ServerEvent {
  /** The event name. "message" when the stream gave none. */
  readonly type: string;
  /** The data lines, joined with a line break. */
  readonly data: string;
}

/** The parser met a line longer than MAX_LINE_BYTES. */
export class LineTooLongError extends Error {
  override readonly name = "LineTooLongError";
  constructor() {
    super("A line of the event stream is longer than 1 MiB.");
  }
}

const LF = 0x0a;
const CR = 0x0d;

/** Reads the bytes of a stream in chunks of any size, and calls back for each event. */
export class SseParser {
  readonly #onEvent: (event: ServerEvent) => void;
  readonly #decoder = new TextDecoder("utf-8");
  /** The text of the line that has not ended yet. */
  #line = "";
  /** The bytes of that line. */
  #lineBytes = 0;
  /** The last chunk ended with CR: a LF at the start of the next one belongs to it. */
  #afterCR = false;
  #type = "";
  #data: string[] = [];

  constructor(onEvent: (event: ServerEvent) => void) {
    this.#onEvent = onEvent;
  }

  /**
   * Takes the next chunk of bytes. A line may be cut anywhere, also inside a
   * character or between CR and LF.
   *
   * @throws LineTooLongError when a line grows beyond MAX_LINE_BYTES. The
   *   stream is then unusable.
   */
  push(chunk: Uint8Array): void {
    let start = 0;
    let i = 0;
    if (this.#afterCR && chunk.length > 0) {
      this.#afterCR = false;
      if (chunk[0] === LF) {
        start = 1;
        i = 1;
      }
    }
    for (; i < chunk.length; i++) {
      const byte = chunk[i];
      if (byte !== LF && byte !== CR) {
        continue;
      }
      this.#take(chunk.subarray(start, i), true);
      if (byte === CR) {
        if (i + 1 < chunk.length) {
          if (chunk[i + 1] === LF) {
            i++;
          }
        } else {
          this.#afterCR = true;
        }
      }
      start = i + 1;
    }
    this.#take(chunk.subarray(start), false);
  }

  /** Adds bytes to the current line, and ends the line when `ends` is true. */
  #take(bytes: Uint8Array, ends: boolean): void {
    this.#lineBytes += bytes.length;
    if (this.#lineBytes > MAX_LINE_BYTES) {
      throw new LineTooLongError();
    }
    this.#line += this.#decoder.decode(bytes, { stream: !ends });
    if (!ends) {
      return;
    }
    const line = this.#line;
    this.#line = "";
    this.#lineBytes = 0;
    this.#field(line);
  }

  #field(line: string): void {
    if (line === "") {
      this.#dispatch();
      return;
    }
    if (line.startsWith(":")) {
      // A comment, such as the heartbeat. The bytes count as a sign of life
      // for the reader; the parser has nothing to do.
      return;
    }
    const colon = line.indexOf(":");
    const name = colon < 0 ? line : line.slice(0, colon);
    let value = colon < 0 ? "" : line.slice(colon + 1);
    if (value.startsWith(" ")) {
      value = value.slice(1);
    }
    if (name === "event") {
      this.#type = value;
    } else if (name === "data") {
      this.#data.push(value);
    }
    // "id" and "retry" have no use here: the reader reconnects on its own
    // terms, and the daemon keeps no events to replay.
  }

  #dispatch(): void {
    const type = this.#type || "message";
    const data = this.#data;
    this.#type = "";
    this.#data = [];
    if (data.length === 0) {
      return;
    }
    this.#onEvent({ type, data: data.join("\n") });
  }
}
