// A small Markdown reader for the replies of a model. It knows the parts that
// replies use: headings, lists, emphasis, links, inline code, fenced code,
// block quotes, tables and rules. It returns plain data, and Markdown.tsx
// draws it with React elements. It never reads HTML: a tag stays text.
//
// It reads a reply that still streams: a fence without its end is code up to
// the end of the text, and an emphasis without its end is text.
//
// The cost of a parse is linear in the length of the text. Each look-ahead
// that could restart at every marker is answered from a table built once per
// text, and each pass over the text is counted in a Meter when one is passed.

/** One part of a line of text. */
export type Inline =
  | { readonly kind: "text"; readonly text: string }
  | { readonly kind: "code"; readonly text: string }
  | { readonly kind: "strong" | "em" | "del"; readonly children: readonly Inline[] }
  | { readonly kind: "link"; readonly href: string; readonly children: readonly Inline[] };

/** The alignment of a table column. Null leaves it to the table. */
export type Align = "left" | "center" | "right" | null;

/** One block of a reply. The text of a block is still Markdown: parseInline reads it. */
export type Block =
  | { readonly kind: "heading"; readonly level: number; readonly text: string }
  | { readonly kind: "paragraph"; readonly text: string }
  | { readonly kind: "code"; readonly lang: string; readonly text: string }
  | { readonly kind: "quote"; readonly children: readonly Block[] }
  | {
      readonly kind: "list";
      readonly ordered: boolean;
      readonly start: number;
      readonly items: readonly (readonly Block[])[];
    }
  | {
      readonly kind: "table";
      readonly align: readonly Align[];
      readonly head: readonly string[];
      readonly rows: readonly (readonly string[])[];
    }
  | { readonly kind: "rule" };

/**
 * Counts the steps of a parse: each character a loop reads, and each character
 * a native search covers. A test passes a meter to hold the cost. The app does
 * not pass one, and then a count costs one branch.
 */
export interface Meter {
  steps: number;
}

const WORD = /[\p{L}\p{N}]/u;
const ESCAPABLE: ReadonlySet<string> = new Set("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~");

// The emphasis markers, the longer first.
const MARKERS: readonly (readonly [string, "strong" | "em" | "del"])[] = [
  ["**", "strong"],
  ["__", "strong"],
  ["~~", "del"],
  ["*", "em"],
  ["_", "em"],
];

// The schemes that a link may have. Every other scheme, and a relative
// address, stays text.
const SAFE_SCHEMES: ReadonlySet<string> = new Set(["http:", "https:", "mailto:"]);

// How far the reader goes into quotes, lists, links and emphasis. Past this
// depth the text stays text, so a hostile reply cannot exhaust the stack.
const MAX_DEPTH = 16;

// The longest scheme of an autolink, after its first letter.
const MAX_SCHEME_REST = 31;

// The most columns that a table may have. Each row of a table holds one cell
// per column, so this bounds the cells of a row, and a wider header is read as
// paragraph text. The tree and the page must stay proportional to the text.
const MAX_TABLE_COLUMNS = 64;

// The most cells that a table may hold, the header row included. A table ends
// before the row that would pass this budget, and the lines after it are read
// as blocks. This keeps the tree of a table proportional to the text.
const MAX_TABLE_CELLS = 20000;

/**
 * Returns the address of a link when its scheme is safe to open, or else null.
 * A target with no colon has no scheme, so it is refused before the URL parser runs.
 */
export function safeHref(raw: string, meter?: Meter): string | null {
  if (raw === "" || skipWhile(raw, 0, (char) => char !== ":", meter) === raw.length) {
    return null;
  }
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return null;
  }
  return SAFE_SCHEMES.has(url.protocol) ? url.href : null;
}

function advance(meter: Meter | undefined, steps: number): void {
  if (meter !== undefined) {
    meter.steps += steps;
  }
}

// A native search of the text from an index, counted by the distance it covers.
function indexOfCounted(text: string, search: string, from: number, meter: Meter | undefined): number {
  const at = text.indexOf(search, from);
  advance(meter, Math.max(0, (at === -1 ? text.length : at + search.length) - from));
  return at;
}

// Returns the index of the first character from `from` that the test rejects.
// The test gets "" past the end of the text, and it must reject "".
function skipWhile(
  text: string,
  from: number,
  accepts: (char: string) => boolean,
  meter: Meter | undefined,
): number {
  let at = from;
  while (at < text.length && accepts(text.charAt(at))) {
    at += 1;
  }
  advance(meter, at - from + 1);
  return at;
}

// The JavaScript whitespace set: the characters that \s and trim() remove.
function isSpace(char: string): boolean {
  if (char === "") {
    return false;
  }
  const code = char.charCodeAt(0);
  if (code < 128) {
    return code === 32 || (code >= 9 && code <= 13);
  }
  return /\s/.test(char);
}

function isSpaceOnly(char: string): boolean {
  return char === " ";
}

function isSpaceOrTab(char: string): boolean {
  return char === " " || char === "\t";
}

function isDigit(char: string): boolean {
  return char >= "0" && char <= "9" && char !== "";
}

function isAsciiLetter(char: string): boolean {
  return (char >= "a" && char <= "z") || (char >= "A" && char <= "Z");
}

// The characters of an autolink scheme after its first letter.
function isSchemeChar(char: string): boolean {
  return isAsciiLetter(char) || isDigit(char) || char === "+" || char === "." || char === "-";
}

// The characters that `.` in a regular expression does not match, within a line.
function breaksLine(char: string): boolean {
  return char === "\n" || char === "\r" || char === "\u2028" || char === "\u2029";
}

// True when a line break character sits at or after `from`.
function hasLineBreak(text: string, from: number, meter: Meter | undefined): boolean {
  return skipWhile(text, from, (char) => !breaksLine(char), meter) < text.length;
}

// The text without its leading and trailing whitespace.
function trimmed(text: string, meter: Meter | undefined): string {
  let start = 0;
  let end = text.length;
  while (start < end && isSpace(text.charAt(start))) {
    start += 1;
  }
  while (end > start && isSpace(text.charAt(end - 1))) {
    end -= 1;
  }
  advance(meter, start + (text.length - end) + 1);
  return text.slice(start, end);
}

function isBlank(text: string, meter: Meter | undefined): boolean {
  return skipWhile(text, 0, isSpace, meter) === text.length;
}

function indentOf(line: string, meter: Meter | undefined): number {
  return skipWhile(line, 0, isSpace, meter);
}

// The first word of a trimmed text: the characters before the first whitespace.
function firstWord(text: string, meter: Meter | undefined): string {
  return text.slice(0, skipWhile(text, 0, (char) => !isSpace(char), meter));
}

// Replaces each "\|" with "|", reading left to right.
function unescapePipes(cell: string, meter: Meter | undefined): string {
  let out = "";
  let at = 0;
  while (at < cell.length) {
    if (cell.charAt(at) === "\\" && cell.charAt(at + 1) === "|") {
      out += "|";
      at += 2;
    } else {
      out += cell.charAt(at);
      at += 1;
    }
  }
  advance(meter, cell.length);
  return out;
}

// A fence opens with up to three spaces, then three or more backticks or tildes.
// A backtick fence has no backtick in its info: "```a```" is inline code.
function fenceOf(line: string, meter: Meter | undefined): { readonly marker: string; readonly lang: string } | null {
  const indent = skipWhile(line, 0, isSpaceOnly, meter);
  if (indent > 3) {
    return null;
  }
  const fenceChar = line.charAt(indent);
  if (fenceChar !== "`" && fenceChar !== "~") {
    return null;
  }
  const end = skipWhile(line, indent, (char) => char === fenceChar, meter);
  if (end - indent < 3 || hasLineBreak(line, end, meter)) {
    return null;
  }
  const info = trimmed(line.slice(end), meter);
  if (fenceChar === "`" && indexOfCounted(info, "`", 0, meter) !== -1) {
    return null;
  }
  return { marker: fenceChar.repeat(end - indent), lang: firstWord(info, meter) };
}

// A fence ends with the same character, at least as many times.
function closesFence(line: string, marker: string, meter: Meter | undefined): boolean {
  const text = trimmed(line, meter);
  if (text.length < marker.length) {
    return false;
  }
  return skipWhile(text, 0, (char) => char === marker.charAt(0), meter) === text.length;
}

// A heading: 1 to 6 hashes, then a space or tab or the end of the line. The
// closing hashes, with the spaces before them, are dropped.
function headingOf(line: string, meter: Meter | undefined): { readonly level: number; readonly text: string } | null {
  const indent = skipWhile(line, 0, isSpaceOnly, meter);
  if (indent > 3) {
    return null;
  }
  const hashEnd = skipWhile(line, indent, (char) => char === "#", meter);
  const level = hashEnd - indent;
  if (level < 1 || level > 6) {
    return null;
  }
  const after = line.charAt(hashEnd);
  if (after !== "" && !isSpaceOrTab(after)) {
    return null;
  }
  const rest = line.slice(hashEnd);
  if (rest === "") {
    return { level, text: "" };
  }
  if (hasLineBreak(rest, 0, meter)) {
    return null;
  }
  return { level, text: headingText(rest, meter) };
}

// The text of a heading after its hashes. The text starts after the spaces and
// tabs, ends before the trailing spaces and tabs, and drops closing hashes
// that a space or tab separates from the text.
function headingText(rest: string, meter: Meter | undefined): string {
  const start = skipWhile(rest, 0, isSpaceOrTab, meter);
  if (start === rest.length) {
    return "";
  }
  let end = rest.length;
  while (end > start && isSpaceOrTab(rest.charAt(end - 1))) {
    end -= 1;
  }
  advance(meter, rest.length - end + 1);
  let hashStart = end;
  while (hashStart > start && rest.charAt(hashStart - 1) === "#") {
    hashStart -= 1;
  }
  advance(meter, end - hashStart + 1);
  let cut = end;
  if (hashStart < end) {
    let spaceStart = hashStart;
    while (spaceStart > start && isSpaceOrTab(rest.charAt(spaceStart - 1))) {
      spaceStart -= 1;
    }
    advance(meter, hashStart - spaceStart + 1);
    if (Math.max(start, spaceStart) < hashStart) {
      cut = Math.max(start, spaceStart);
    }
  }
  return rest.slice(start, cut);
}

// A rule: three or more of one of "-", "*" or "_", with spaces or tabs between.
function isRule(line: string, meter: Meter | undefined): boolean {
  const indent = skipWhile(line, 0, isSpaceOnly, meter);
  if (indent > 3) {
    return false;
  }
  const mark = line.charAt(indent);
  if (mark !== "-" && mark !== "*" && mark !== "_") {
    return false;
  }
  let marks = 0;
  let at = indent;
  while (at < line.length) {
    const char = line.charAt(at);
    if (char === mark) {
      marks += 1;
    } else if (!isSpaceOrTab(char)) {
      break;
    }
    at += 1;
  }
  advance(meter, at - indent + 1);
  return at === line.length && marks >= 3;
}

// A quote line: up to three spaces, ">", and one optional space. Returns the
// text after the marker, or null.
function quoteOf(line: string, meter: Meter | undefined): string | null {
  const indent = skipWhile(line, 0, isSpaceOnly, meter);
  if (indent > 3 || line.charAt(indent) !== ">") {
    return null;
  }
  let start = indent + 1;
  if (line.charAt(start) === " ") {
    start += 1;
  }
  if (hasLineBreak(line, start, meter)) {
    return null;
  }
  return line.slice(start);
}

// A list item: up to three spaces, a marker, then a space or tab or the end of
// the line. The marker is "-", "*", "+", or 1 to 9 digits and "." or ")".
interface ItemLine {
  readonly indent: number;
  readonly marker: string;
  readonly body: string;
}

function itemOf(line: string, meter: Meter | undefined): ItemLine | null {
  const indent = skipWhile(line, 0, isSpaceOnly, meter);
  if (indent > 3) {
    return null;
  }
  const mark = line.charAt(indent);
  let markerEnd: number;
  if (mark === "-" || mark === "*" || mark === "+") {
    markerEnd = indent + 1;
  } else if (isDigit(mark)) {
    const digitsEnd = skipWhile(line, indent, isDigit, meter);
    const punct = line.charAt(digitsEnd);
    if (digitsEnd - indent > 9 || (punct !== "." && punct !== ")")) {
      return null;
    }
    markerEnd = digitsEnd + 1;
  } else {
    return null;
  }
  const marker = line.slice(indent, markerEnd);
  const after = line.charAt(markerEnd);
  if (after === "") {
    return { indent, marker, body: "" };
  }
  if (!isSpaceOrTab(after) || hasLineBreak(line, markerEnd, meter)) {
    return null;
  }
  const bodyStart = skipWhile(line, markerEnd, isSpaceOrTab, meter);
  return { indent, marker, body: line.slice(bodyStart) };
}

// One cell of a delimiter row: an optional colon, dashes, an optional colon,
// then spaces and tabs. Returns the index after the cell, or -1.
function delimiterCellEnd(line: string, from: number, meter: Meter | undefined): number {
  let at = from;
  if (line.charAt(at) === ":") {
    at += 1;
  }
  if (line.charAt(at) !== "-") {
    return -1;
  }
  at = skipWhile(line, at, (char) => char === "-", meter);
  if (line.charAt(at) === ":") {
    at += 1;
  }
  return skipWhile(line, at, isSpaceOrTab, meter);
}

// A delimiter row: cells of dashes with optional colons, split by pipes. The
// row may start and end with a pipe. A leading pipe follows at most three spaces.
function isDelimiterRow(line: string, meter: Meter | undefined): boolean {
  const indent = skipWhile(line, 0, isSpaceOnly, meter);
  let at = 0;
  if (line.charAt(indent) === "|") {
    if (indent > 3) {
      return false;
    }
    at = indent + 1;
  }
  at = skipWhile(line, at, isSpaceOrTab, meter);
  at = delimiterCellEnd(line, at, meter);
  if (at === -1) {
    return false;
  }
  while (line.charAt(at) === "|") {
    const cellStart = skipWhile(line, at + 1, isSpaceOrTab, meter);
    const cellEnd = delimiterCellEnd(line, cellStart, meter);
    if (cellEnd !== -1) {
      at = cellEnd;
      continue;
    }
    return skipWhile(line, at + 1, isSpaceOrTab, meter) === line.length;
  }
  return at === line.length;
}

// A table starts with a row and a delimiter row, both with a pipe.
function isTableStart(lines: readonly string[], at: number, meter: Meter | undefined): boolean {
  const head = lines[at] ?? "";
  const next = lines[at + 1] ?? "";
  return (
    isDelimiterRow(next, meter) &&
    indexOfCounted(head, "|", 0, meter) !== -1 &&
    indexOfCounted(next, "|", 0, meter) !== -1 &&
    columnsFit(head, meter)
  );
}

// True when a header line has at most MAX_TABLE_COLUMNS cells. It counts the
// pipes that split the cells the way splitRow does, and stops at the limit.
function columnsFit(line: string, meter: Meter | undefined): boolean {
  let row = trimmed(line, meter);
  if (row.startsWith("|")) {
    row = row.slice(1);
  }
  if (row.endsWith("|") && !row.endsWith("\\|")) {
    row = row.slice(0, -1);
  }
  let pipes = 0;
  for (let at = 0; at < row.length; at += 1) {
    if (row.charAt(at) === "|" && row.charAt(at - 1) !== "\\") {
      pipes += 1;
      if (pipes >= MAX_TABLE_COLUMNS) {
        advance(meter, at + 1);
        return false;
      }
    }
  }
  advance(meter, row.length + 1);
  return true;
}

function startsBlock(lines: readonly string[], at: number, meter: Meter | undefined): boolean {
  const line = lines[at] ?? "";
  return (
    fenceOf(line, meter) !== null ||
    headingOf(line, meter) !== null ||
    isRule(line, meter) ||
    quoteOf(line, meter) !== null ||
    itemOf(line, meter) !== null ||
    isTableStart(lines, at, meter)
  );
}

// Splits a table row at the pipes that are not escaped, and reads each cell.
function splitRow(line: string, meter: Meter | undefined): string[] {
  let row = trimmed(line, meter);
  if (row.startsWith("|")) {
    row = row.slice(1);
  }
  if (row.endsWith("|") && !row.endsWith("\\|")) {
    row = row.slice(0, -1);
  }
  const cells: string[] = [];
  let start = 0;
  for (let at = 0; at < row.length; at += 1) {
    if (row.charAt(at) === "|" && row.charAt(at - 1) !== "\\") {
      cells.push(row.slice(start, at));
      start = at + 1;
    }
  }
  advance(meter, row.length + 1);
  cells.push(row.slice(start));
  return cells.map((cell) => unescapePipes(trimmed(cell, meter), meter));
}

function alignOf(cell: string): Align {
  const left = cell.startsWith(":");
  const right = cell.endsWith(":");
  return left && right ? "center" : right ? "right" : left ? "left" : null;
}

// A marker is ordered when it has a digit. The marker is at most ten characters.
function isOrdered(marker: string, meter: Meter | undefined): boolean {
  return skipWhile(marker, 0, (char) => !isDigit(char), meter) < marker.length;
}

// Reads a list from its first item. Returns the list and the index of the
// line after it. A line indented by two spaces or more belongs to the item
// above it, so a nested list is read inside its item.
function readList(
  lines: readonly string[],
  from: number,
  first: ItemLine,
  depth: number,
  meter: Meter | undefined,
): { readonly block: Block; readonly next: number } {
  const ordered = isOrdered(first.marker, meter);
  const start = ordered ? Number.parseInt(first.marker, 10) : 1;
  const items: Block[][] = [];
  let i = from;
  while (i < lines.length) {
    const item = i === from ? first : itemOf(lines[i] ?? "", meter);
    if (!item || isOrdered(item.marker, meter) !== ordered) {
      break;
    }
    const indent = Math.min(item.indent + item.marker.length + 1, 4);
    const body: string[] = [item.body];
    i += 1;
    while (i < lines.length) {
      const line = lines[i] ?? "";
      if (isBlank(line, meter)) {
        const after = lines[i + 1] ?? "";
        if (!isBlank(after, meter) && indentOf(after, meter) >= 2) {
          body.push("");
          i += 1;
          continue;
        }
        break;
      }
      const lineIndent = indentOf(line, meter);
      if (lineIndent >= 2) {
        body.push(line.slice(Math.min(lineIndent, indent)));
        i += 1;
        continue;
      }
      if (startsBlock(lines, i, meter)) {
        break;
      }
      // A line without indent that goes on with the text of the item.
      body.push(trimmed(line, meter));
      i += 1;
    }
    items.push(parseBlocks(body.join("\n"), depth + 1, meter));
    // A blank line between two items keeps them in one list.
    let next = i;
    while (next < lines.length && isBlank(lines[next] ?? "", meter)) {
      next += 1;
    }
    const following = itemOf(lines[next] ?? "", meter);
    if (next > i && following && isOrdered(following.marker, meter) === ordered) {
      i = next;
    }
  }
  return { block: { kind: "list", ordered, start, items }, next: i };
}

/**
 * Reads the blocks of a text. Past MAX_DEPTH a line that would open a quote
 * or a list is read as paragraph text.
 */
export function parseBlocks(source: string, depth = 0, meter?: Meter): Block[] {
  advance(meter, source.length);
  return readBlocks(splitLines(source), 0, depth, meter).blocks;
}

/** Splits a text into the lines that the block reader reads. A "\r\n" or a "\r" is one line break. */
export function splitLines(source: string): string[] {
  return source.replace(/\r\n?/g, "\n").split("\n");
}

/** The top-level blocks read from one line on, and the line where each block ends. */
export interface LineBlocks {
  readonly blocks: Block[];
  /** ends[k] is the index of the first line after blocks[k]. */
  readonly ends: number[];
}

/**
 * Reads the top-level blocks of lines from one line on. Each block is read
 * from the line where the block before it ends, so a parse that starts at the
 * end of a block gives the blocks that parseBlocks gives after it. A streamed
 * reply uses this to read only the lines that are new. The cost is counted for
 * the lines read, not for the whole text.
 */
export function parseBlockLines(lines: readonly string[], from: number, meter?: Meter): LineBlocks {
  return readBlocks(lines, from, 0, meter);
}

function readBlocks(lines: readonly string[], from: number, depth: number, meter: Meter | undefined): LineBlocks {
  const blocks: Block[] = [];
  const ends: number[] = [];
  let i = from;
  while (i < lines.length) {
    // The line where the block before this one ends is the line that this iteration starts at.
    while (ends.length < blocks.length) {
      ends.push(i);
    }
    const line = lines[i] ?? "";
    if (isBlank(line, meter)) {
      i += 1;
      continue;
    }

    const fence = fenceOf(line, meter);
    if (fence) {
      const body: string[] = [];
      i += 1;
      while (i < lines.length && !closesFence(lines[i] ?? "", fence.marker, meter)) {
        body.push(lines[i] ?? "");
        i += 1;
      }
      // Past the closing fence, or past the end of a fence that is still open.
      i += 1;
      blocks.push({ kind: "code", lang: fence.lang, text: body.join("\n") });
      continue;
    }

    const heading = headingOf(line, meter);
    if (heading) {
      blocks.push({ kind: "heading", level: heading.level, text: heading.text });
      i += 1;
      continue;
    }

    if (isRule(line, meter)) {
      blocks.push({ kind: "rule" });
      i += 1;
      continue;
    }

    const firstQuote = depth < MAX_DEPTH ? quoteOf(line, meter) : null;
    if (firstQuote !== null) {
      const inner: string[] = [firstQuote];
      i += 1;
      while (i < lines.length) {
        const content = quoteOf(lines[i] ?? "", meter);
        if (content === null) {
          break;
        }
        inner.push(content);
        i += 1;
      }
      blocks.push({ kind: "quote", children: parseBlocks(inner.join("\n"), depth + 1, meter) });
      continue;
    }

    if (isTableStart(lines, i, meter)) {
      const head = splitRow(line, meter);
      const align = splitRow(lines[i + 1] ?? "", meter).map(alignOf);
      const rows: string[][] = [];
      i += 2;
      while (
        i < lines.length &&
        indexOfCounted(lines[i] ?? "", "|", 0, meter) !== -1 &&
        !isBlank(lines[i] ?? "", meter) &&
        (rows.length + 2) * head.length <= MAX_TABLE_CELLS
      ) {
        const cells = splitRow(lines[i] ?? "", meter);
        advance(meter, head.length);
        rows.push(head.map((_, column) => cells[column] ?? ""));
        i += 1;
      }
      blocks.push({ kind: "table", align: head.map((_, column) => align[column] ?? null), head, rows });
      continue;
    }

    const item = depth < MAX_DEPTH ? itemOf(line, meter) : null;
    if (item !== null) {
      const list = readList(lines, i, item, depth, meter);
      blocks.push(list.block);
      i = list.next;
      continue;
    }

    const text: string[] = [trimmed(line, meter)];
    i += 1;
    while (i < lines.length && !isBlank(lines[i] ?? "", meter) && !startsBlock(lines, i, meter)) {
      text.push(trimmed(lines[i] ?? "", meter));
      i += 1;
    }
    blocks.push({ kind: "paragraph", text: text.join("\n") });
  }
  while (ends.length < blocks.length) {
    ends.push(i);
  }
  return { blocks, ends };
}

/**
 * The lookup tables of one inline text. A table is built when a look-up first
 * needs it, and each table is read in order, so a parse of n characters costs
 * O(n) per table.
 */
interface InlineTables {
  /** The closer of an emphasis with this marker, searched from this index, or -1. */
  closerAt(marker: string, from: number): number;
  /** The first run of exactly this many backticks that starts at or after this index, or -1. */
  codeRunAt(length: number, from: number): number;
  /** The link that starts with "[" at this index, or null. */
  linkAt(at: number): { readonly text: string; readonly href: string; readonly end: number } | null;
}

/** Tells whether a closer at this index ends an emphasis: a non-space before it, and no letter or digit after "_". */
function closesAt(text: string, at: number, marker: string): boolean {
  const before = text.charAt(at - 1);
  if (before === "" || isSpace(before)) {
    return false;
  }
  return !marker.startsWith("_") || !WORD.test(text.charAt(at + marker.length));
}

// Builds the closer table of a marker. Entry p is the closer that a search from p
// returns: a marker at p that closes, or else the closer after it. A doubled
// single marker belongs to strong text, so the search skips both of its characters.
function buildCloserTable(text: string, marker: string, meter: Meter | undefined): Int32Array {
  const end = text.length;
  const table = new Int32Array(end + 3).fill(-1);
  for (let at = end - 1; at >= 0; at -= 1) {
    if (!text.startsWith(marker, at)) {
      table[at] = table[at + 1] ?? -1;
    } else if (marker.length === 1 && text.charAt(at + 1) === marker) {
      table[at] = table[at + 2] ?? -1;
    } else {
      table[at] = closesAt(text, at, marker) ? at : (table[at + 1] ?? -1);
    }
  }
  advance(meter, end + 1);
  return table;
}

// Reads the URL and the title of a link, from the "(" after its "]". Returns the
// address and the index after the ")", or null. The address may hold balanced
// parentheses, one level deep, and it ends at a space or at an unbalanced parenthesis.
function scanLinkTail(text: string, open: number, meter: Meter | undefined): { readonly href: string; readonly end: number } | null {
  const start = skipWhile(text, open + 1, isSpace, meter);
  let at = start;
  for (;;) {
    at = skipWhile(text, at, isAddressChar, meter);
    if (text.charAt(at) !== "(") {
      break;
    }
    const close = skipWhile(text, at + 1, isAddressChar, meter);
    if (text.charAt(close) !== ")") {
      break;
    }
    at = close + 1;
  }
  const href = text.slice(start, at);
  if (isSpace(text.charAt(at))) {
    const quote = skipWhile(text, at, isSpace, meter);
    if (text.charAt(quote) === '"') {
      const quoteEnd = skipWhile(text, quote + 1, (char) => char !== '"' && char !== "\n", meter);
      if (text.charAt(quoteEnd) === '"') {
        const close = skipWhile(text, quoteEnd + 1, isSpace, meter);
        if (text.charAt(close) === ")") {
          return { href, end: close + 1 };
        }
      }
    }
  }
  const close = skipWhile(text, at, isSpace, meter);
  return text.charAt(close) === ")" ? { href, end: close + 1 } : null;
}

function isAddressChar(char: string): boolean {
  return char !== "" && !isSpace(char) && char !== "(" && char !== ")";
}

function createInlineTables(text: string, meter: Meter | undefined): InlineTables {
  const closers = new Map<string, Int32Array>();
  let runs: Map<number, number[]> | null = null;
  const cursors = new Map<number, number>();
  let brackets: Int32Array | null = null;
  const tails = new Map<number, { readonly href: string; readonly end: number } | null>();

  // The runs of backticks, grouped by length, each in order of position.
  const buildRuns = (): Map<number, number[]> => {
    const byLength = new Map<number, number[]>();
    let at = 0;
    while (at < text.length) {
      if (text.charAt(at) === "`" && text.charAt(at - 1) !== "`") {
        const end = skipWhile(text, at, (char) => char === "`", meter);
        const starts = byLength.get(end - at) ?? [];
        starts.push(at);
        byLength.set(end - at, starts);
        at = end;
      } else {
        at += 1;
      }
    }
    advance(meter, text.length);
    return byLength;
  };

  // The first ']' or line break at or after each index: a link text ends there.
  const buildBrackets = (): Int32Array => {
    const table = new Int32Array(text.length + 1);
    table[text.length] = text.length;
    for (let at = text.length - 1; at >= 0; at -= 1) {
      const char = text.charAt(at);
      table[at] = char === "]" || char === "\n" ? at : (table[at + 1] ?? text.length);
    }
    advance(meter, text.length + 1);
    return table;
  };

  return {
    closerAt(marker, from) {
      let table = closers.get(marker);
      if (table === undefined) {
        table = buildCloserTable(text, marker, meter);
        closers.set(marker, table);
      }
      return table[from] ?? -1;
    },
    codeRunAt(length, from) {
      if (runs === null) {
        runs = buildRuns();
      }
      const starts = runs.get(length);
      if (starts === undefined) {
        return -1;
      }
      const begin = cursors.get(length) ?? 0;
      let cursor = begin;
      while (cursor < starts.length && (starts[cursor] ?? 0) < from) {
        cursor += 1;
      }
      advance(meter, cursor - begin + 1);
      cursors.set(length, cursor);
      return starts[cursor] ?? -1;
    },
    linkAt(at) {
      if (brackets === null) {
        brackets = buildBrackets();
      }
      const close = brackets[at + 1] ?? text.length;
      if (text.charAt(close) !== "]" || text.charAt(close + 1) !== "(") {
        return null;
      }
      let tail = tails.get(close);
      if (tail === undefined) {
        tail = scanLinkTail(text, close + 1, meter);
        tails.set(close, tail);
      }
      return tail === null ? null : { text: text.slice(at + 1, close), href: tail.href, end: tail.end };
    },
  };
}

// Reads an autolink: "<", a scheme of 2 to 32 characters, ":", then one or more
// characters that are not spaces, "<" or ">", then ">".
function autolinkAt(text: string, at: number, meter: Meter | undefined): { readonly target: string; readonly end: number } | null {
  if (!isAsciiLetter(text.charAt(at + 1))) {
    return null;
  }
  let rest = 0;
  while (rest <= MAX_SCHEME_REST && isSchemeChar(text.charAt(at + 2 + rest))) {
    rest += 1;
  }
  advance(meter, rest + 1);
  if (rest < 1 || rest > MAX_SCHEME_REST || text.charAt(at + 2 + rest) !== ":") {
    return null;
  }
  const urlStart = at + 3 + rest;
  const urlEnd = skipWhile(text, urlStart, (char) => char !== "" && !isSpace(char) && char !== "<" && char !== ">", meter);
  if (urlEnd === urlStart || text.charAt(urlEnd) !== ">") {
    return null;
  }
  return { target: text.slice(at + 1, urlEnd), end: urlEnd + 1 };
}

// Reads an emphasis that starts at this index, or returns null. The opener is
// followed by a non-space. "_" does not open after a letter or digit.
function emphasisAt(
  text: string,
  at: number,
  tables: InlineTables,
): { readonly kind: "strong" | "em" | "del"; readonly open: number; readonly close: number; readonly end: number } | null {
  for (const [marker, kind] of MARKERS) {
    if (!text.startsWith(marker, at)) {
      continue;
    }
    const open = at + marker.length;
    const first = text.charAt(open);
    if (first === "" || isSpace(first)) {
      continue;
    }
    if (marker.startsWith("_") && WORD.test(text.charAt(at - 1))) {
      continue;
    }
    const close = tables.closerAt(marker, open + 1);
    if (close === -1) {
      continue;
    }
    return { kind, open, close, end: close + marker.length };
  }
  return null;
}

/**
 * Reads the inline parts of the text of a block. A line break stays in the
 * text. Past MAX_DEPTH, links and emphasis stay text.
 */
export function parseInline(source: string, depth = 0, meter?: Meter): Inline[] {
  const parts: Inline[] = [];
  const tables = createInlineTables(source, meter);
  let text = "";
  const flush = (): void => {
    if (text !== "") {
      parts.push({ kind: "text", text });
      text = "";
    }
  };
  let i = 0;
  while (i < source.length) {
    advance(meter, 1);
    const char = source.charAt(i);
    const next = source.charAt(i + 1);
    if (char === "\\" && ESCAPABLE.has(next)) {
      text += next;
      i += 2;
      continue;
    }
    if (char === "`") {
      const runEnd = skipWhile(source, i, (mark) => mark === "`", meter);
      const length = runEnd - i;
      const close = tables.codeRunAt(length, runEnd);
      if (close === -1) {
        text += source.slice(i, runEnd);
        i = runEnd;
        continue;
      }
      flush();
      parts.push({ kind: "code", text: trimmed(source.slice(runEnd, close), meter) });
      i = close + length;
      continue;
    }
    if (char === "[" && depth < MAX_DEPTH) {
      const link = tables.linkAt(i);
      if (link) {
        flush();
        const children = parseInline(link.text, depth + 1, meter);
        const href = safeHref(link.href, meter);
        if (href === null) {
          // A loop, not a spread: a spread of a very long list of arguments can throw.
          for (const child of children) {
            parts.push(child);
          }
        } else {
          parts.push({ kind: "link", href, children });
        }
        i = link.end;
        continue;
      }
    }
    if (char === "<") {
      const auto = autolinkAt(source, i, meter);
      const href = auto ? safeHref(auto.target, meter) : null;
      if (auto && href !== null) {
        flush();
        parts.push({ kind: "link", href, children: [{ kind: "text", text: auto.target }] });
        i = auto.end;
        continue;
      }
    }
    const emphasis =
      depth < MAX_DEPTH && (char === "*" || char === "_" || char === "~") ? emphasisAt(source, i, tables) : null;
    if (emphasis) {
      flush();
      parts.push({
        kind: emphasis.kind,
        children: parseInline(source.slice(emphasis.open, emphasis.close), depth + 1, meter),
      });
      i = emphasis.end;
      continue;
    }
    text += char;
    i += 1;
  }
  flush();
  return parts;
}
