// Test oracle only. Nothing in the app imports this file. Its cost grows with
// the square of the text, so a test passes inputs of at most 2,000 characters.
//
// A small Markdown reader for the replies of a model. It knows the parts that
// replies use: headings, lists, emphasis, links, inline code, fenced code,
// block quotes, tables and rules. It returns plain data, and Markdown.tsx
// draws it with React elements. It never reads HTML: a tag stays text.
//
// It reads a reply that still streams: a fence without its end is code up to
// the end of the text, and an emphasis without its end is text.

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

const FENCE = /^ {0,3}(`{3,}|~{3,})(.*)$/;
const HEADING = /^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$/;
const RULE = /^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/;
const QUOTE = /^ {0,3}> ?(.*)$/;
const ITEM = /^( {0,3})([-*+]|\d{1,9}[.)])(?:[ \t]+(.*))?$/;
const DELIMITER = /^ {0,3}\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$/;
const LINK = /^\[([^\]\n]*)\]\(\s*([^\s()]*(?:\([^\s()]*\)[^\s()]*)*)(?:\s+"[^"\n]*")?\s*\)/;
const AUTOLINK = /^<([a-z][a-z0-9+.-]{1,31}:[^\s<>]+)>/i;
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

/** Returns the address of a link when its scheme is safe to open, or else null. */
export function safeHref(raw: string): string | null {
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return null;
  }
  return SAFE_SCHEMES.has(url.protocol) ? url.href : null;
}

function indentOf(line: string): number {
  return line.length - line.trimStart().length;
}

// A backtick fence cannot hold a backtick in its info: "```a```" is inline code.
function fenceOf(line: string): { readonly marker: string; readonly lang: string } | null {
  const match = FENCE.exec(line);
  if (!match) {
    return null;
  }
  const marker = match[1] ?? "";
  const info = (match[2] ?? "").trim();
  if (marker.startsWith("`") && info.includes("`")) {
    return null;
  }
  return { marker, lang: info.split(/\s+/)[0] ?? "" };
}

// A fence ends with the same character, at least as many times.
function closesFence(line: string, marker: string): boolean {
  const trimmed = line.trim();
  return trimmed.length >= marker.length && trimmed === (marker[0] ?? "").repeat(trimmed.length);
}

// A table starts with a row and a delimiter row, both with a pipe.
function isTableStart(lines: readonly string[], at: number): boolean {
  const head = lines[at] ?? "";
  const next = lines[at + 1] ?? "";
  return head.includes("|") && next.includes("|") && DELIMITER.test(next);
}

function startsBlock(lines: readonly string[], at: number): boolean {
  const line = lines[at] ?? "";
  return (
    fenceOf(line) !== null ||
    HEADING.test(line) ||
    RULE.test(line) ||
    QUOTE.test(line) ||
    ITEM.test(line) ||
    isTableStart(lines, at)
  );
}

function splitRow(line: string): string[] {
  let row = line.trim();
  if (row.startsWith("|")) {
    row = row.slice(1);
  }
  if (row.endsWith("|") && !row.endsWith("\\|")) {
    row = row.slice(0, -1);
  }
  return row.split(/(?<!\\)\|/).map((cell) => cell.trim().replace(/\\\|/g, "|"));
}

function alignOf(cell: string): Align {
  const left = cell.startsWith(":");
  const right = cell.endsWith(":");
  return left && right ? "center" : right ? "right" : left ? "left" : null;
}

function isOrdered(marker: string): boolean {
  return /\d/.test(marker);
}

// Reads a list from its first item. Returns the list and the index of the
// line after it. A line indented by two spaces or more belongs to the item
// above it, so a nested list is read inside its item.
function readList(
  lines: readonly string[],
  from: number,
  depth: number,
): { readonly block: Block; readonly next: number } {
  const first = ITEM.exec(lines[from] ?? "");
  const ordered = isOrdered(first?.[2] ?? "");
  const start = ordered ? Number.parseInt(first?.[2] ?? "1", 10) : 1;
  const items: Block[][] = [];
  let i = from;
  while (i < lines.length) {
    const item = ITEM.exec(lines[i] ?? "");
    if (!item || isOrdered(item[2] ?? "") !== ordered) {
      break;
    }
    const indent = Math.min((item[1] ?? "").length + (item[2] ?? "").length + 1, 4);
    const body: string[] = [item[3] ?? ""];
    i += 1;
    while (i < lines.length) {
      const line = lines[i] ?? "";
      if (line.trim() === "") {
        const after = lines[i + 1] ?? "";
        if (after.trim() !== "" && indentOf(after) >= 2) {
          body.push("");
          i += 1;
          continue;
        }
        break;
      }
      if (indentOf(line) >= 2) {
        body.push(line.slice(Math.min(indentOf(line), indent)));
        i += 1;
        continue;
      }
      if (startsBlock(lines, i)) {
        break;
      }
      // A line without indent that goes on with the text of the item.
      body.push(line.trim());
      i += 1;
    }
    items.push(parseBlocks(body.join("\n"), depth + 1));
    // A blank line between two items keeps them in one list.
    let next = i;
    while (next < lines.length && (lines[next] ?? "").trim() === "") {
      next += 1;
    }
    const following = ITEM.exec(lines[next] ?? "");
    if (next > i && following && isOrdered(following[2] ?? "") === ordered) {
      i = next;
    }
  }
  return { block: { kind: "list", ordered, start, items }, next: i };
}

// How far the reader goes into quotes, lists, links and emphasis. Past this
// depth the text stays text, so a hostile reply cannot exhaust the stack.
const MAX_DEPTH = 16;

/**
 * Reads the blocks of a text. Past MAX_DEPTH a line that would open a quote
 * or a list is read as paragraph text.
 */
export function parseBlocks(source: string, depth = 0): Block[] {
  const lines = source.replace(/\r\n?/g, "\n").split("\n");
  const blocks: Block[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i] ?? "";
    if (line.trim() === "") {
      i += 1;
      continue;
    }

    const fence = fenceOf(line);
    if (fence) {
      const body: string[] = [];
      i += 1;
      while (i < lines.length && !closesFence(lines[i] ?? "", fence.marker)) {
        body.push(lines[i] ?? "");
        i += 1;
      }
      // Past the closing fence, or past the end of a fence that is still open.
      i += 1;
      blocks.push({ kind: "code", lang: fence.lang, text: body.join("\n") });
      continue;
    }

    const heading = HEADING.exec(line);
    if (heading) {
      blocks.push({ kind: "heading", level: (heading[1] ?? "#").length, text: heading[2] ?? "" });
      i += 1;
      continue;
    }

    if (RULE.test(line)) {
      blocks.push({ kind: "rule" });
      i += 1;
      continue;
    }

    if (depth < MAX_DEPTH && QUOTE.test(line)) {
      const inner: string[] = [];
      while (i < lines.length) {
        const match = QUOTE.exec(lines[i] ?? "");
        if (!match) {
          break;
        }
        inner.push(match[1] ?? "");
        i += 1;
      }
      blocks.push({ kind: "quote", children: parseBlocks(inner.join("\n"), depth + 1) });
      continue;
    }

    if (isTableStart(lines, i)) {
      const head = splitRow(line);
      const align = splitRow(lines[i + 1] ?? "").map(alignOf);
      const rows: string[][] = [];
      i += 2;
      while (i < lines.length && (lines[i] ?? "").includes("|") && (lines[i] ?? "").trim() !== "") {
        const cells = splitRow(lines[i] ?? "");
        rows.push(head.map((_, column) => cells[column] ?? ""));
        i += 1;
      }
      blocks.push({ kind: "table", align: head.map((_, column) => align[column] ?? null), head, rows });
      continue;
    }

    if (depth < MAX_DEPTH && ITEM.test(line)) {
      const list = readList(lines, i, depth);
      blocks.push(list.block);
      i = list.next;
      continue;
    }

    const text: string[] = [line.trim()];
    i += 1;
    while (i < lines.length && (lines[i] ?? "").trim() !== "" && !startsBlock(lines, i)) {
      text.push((lines[i] ?? "").trim());
      i += 1;
    }
    blocks.push({ kind: "paragraph", text: text.join("\n") });
  }
  return blocks;
}

// Finds a run of backticks of exactly this length.
function findRun(source: string, from: number, run: string): number {
  let at = source.indexOf(run, from);
  while (at !== -1) {
    let end = at + run.length;
    if (source[end] !== "`" && source[at - 1] !== "`") {
      return at;
    }
    while (source[end] === "`") {
      end += 1;
    }
    at = source.indexOf(run, end);
  }
  return -1;
}

// Finds the end of an emphasis: the marker after a character that is not a
// space. A single "*" or "_" skips a double one, which belongs to strong
// text. An "_" ends only before a character that is not a letter or digit,
// so snake_case stays text.
function findClose(source: string, from: number, marker: string): number {
  let at = source.indexOf(marker, from + 1);
  while (at !== -1) {
    const doubled = marker.length === 1 && source[at + 1] === marker;
    const boundary = !marker.startsWith("_") || !WORD.test(source[at + marker.length] ?? "");
    if (!doubled && boundary && (source[at - 1] ?? " ").trim() !== "") {
      return at;
    }
    at = source.indexOf(marker, at + (doubled ? 2 : 1));
  }
  return -1;
}

// Reads an emphasis that starts at this index, or returns null.
function emphasisAt(
  source: string,
  at: number,
): { readonly kind: "strong" | "em" | "del"; readonly open: number; readonly close: number; readonly end: number } | null {
  for (const [marker, kind] of MARKERS) {
    if (!source.startsWith(marker, at)) {
      continue;
    }
    const open = at + marker.length;
    if ((source[open] ?? " ").trim() === "") {
      continue;
    }
    if (marker.startsWith("_") && WORD.test(source[at - 1] ?? "")) {
      continue;
    }
    const close = findClose(source, open, marker);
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
export function parseInline(source: string, depth = 0): Inline[] {
  const parts: Inline[] = [];
  let text = "";
  const flush = (): void => {
    if (text !== "") {
      parts.push({ kind: "text", text });
      text = "";
    }
  };
  let i = 0;
  while (i < source.length) {
    const char = source[i] ?? "";
    const next = source[i + 1] ?? "";
    if (char === "\\" && ESCAPABLE.has(next)) {
      text += next;
      i += 2;
      continue;
    }
    if (char === "`") {
      const run = /^`+/.exec(source.slice(i))?.[0] ?? "`";
      const close = findRun(source, i + run.length, run);
      if (close === -1) {
        text += run;
        i += run.length;
        continue;
      }
      flush();
      parts.push({ kind: "code", text: source.slice(i + run.length, close).trim() });
      i = close + run.length;
      continue;
    }
    if (char === "[" && depth < MAX_DEPTH) {
      const link = LINK.exec(source.slice(i));
      if (link) {
        flush();
        const children = parseInline(link[1] ?? "", depth + 1);
        const href = safeHref(link[2] ?? "");
        if (href === null) {
          parts.push(...children);
        } else {
          parts.push({ kind: "link", href, children });
        }
        i += link[0].length;
        continue;
      }
    }
    if (char === "<") {
      const auto = AUTOLINK.exec(source.slice(i));
      const href = auto ? safeHref(auto[1] ?? "") : null;
      if (auto && href !== null) {
        flush();
        parts.push({ kind: "link", href, children: [{ kind: "text", text: auto[1] ?? "" }] });
        i += auto[0].length;
        continue;
      }
    }
    const emphasis =
      depth < MAX_DEPTH && (char === "*" || char === "_" || char === "~") ? emphasisAt(source, i) : null;
    if (emphasis) {
      flush();
      parts.push({
        kind: emphasis.kind,
        children: parseInline(source.slice(emphasis.open, emphasis.close), depth + 1),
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
