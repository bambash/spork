// The Hub as the Discover tab reads it: a search, the detail of a repo and
// its model card, and the rules that prepare a card for the renderer.
//
// The page asks the daemon only when the user presses Search, opens a repo, or
// opens an address that names one. The daemon then asks the Hugging Face Hub.

import { useQuery, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  HubChoiceCheckpoint,
  HubChoiceGGUF,
  HubChoicePack,
  HubFormatGGUF,
  HubFormatPack,
  HubFormatParameter,
  HubFormatSafetensors,
  HubQueryParameter,
  HubRepoParameter,
  HubSortDownloads,
  HubSortLikes,
  HubSortParameter,
  HubSortTrending,
  HubSortUpdated,
  HubTaskParameter,
  type HubCard,
  type HubChoiceKind,
  type HubFormat,
  type HubRepo,
  type HubSearchResponse,
  type HubSort,
} from "../../api/types.gen";
import type { StringKey } from "../../strings";

/** The name of the Hub client in the features of the meta. */
export const HUB_FEATURE = "hub";

/** How long an answer of the Hub stays fresh in the query cache, in milliseconds. */
export const HUB_STALE_MS = 5 * 60_000;

/** The longest search text that the field takes. The daemon refuses more than 200 bytes. */
export const MAX_QUERY_LENGTH = 200;

/** The format filter of the page. "any" keeps every repo. */
export type FormatFilter = "any" | "pack" | "gguf" | "safetensors";

/** A search as the user sets it. */
export interface SearchInput {
  readonly text: string;
  readonly format: FormatFilter;
  /** A task of the Hub, or "" for every task. */
  readonly task: string;
  readonly sort: HubSort;
}

/** The search before the user changes anything. */
export const EMPTY_SEARCH: SearchInput = { text: "", format: "any", task: "", sort: HubSortDownloads };

/** The format filters, with the key of each label. */
export const FORMAT_FILTERS: readonly (readonly [FormatFilter, StringKey])[] = [
  ["any", "discover.format.any"],
  ["pack", "discover.format.pack"],
  ["gguf", "discover.format.gguf"],
  ["safetensors", "discover.format.safetensors"],
];

/** The tasks that the page offers, with the key of each label. */
export const TASKS: readonly (readonly [string, StringKey])[] = [
  ["", "discover.task.any"],
  ["text-generation", "discover.task.textGeneration"],
  ["image-text-to-text", "discover.task.imageTextToText"],
];

/** The orders, with the key of each label. */
export const SORTS: readonly (readonly [HubSort, StringKey])[] = [
  [HubSortDownloads, "discover.sort.downloads"],
  [HubSortLikes, "discover.sort.likes"],
  [HubSortUpdated, "discover.sort.updated"],
  [HubSortTrending, "discover.sort.trending"],
];

/** Returns the order that a select gives, or the default for a value that is no order. */
export function toSort(value: string): HubSort {
  return SORTS.find(([sort]) => sort === value)?.[0] ?? HubSortDownloads;
}

/** Returns the query of the search route: the text trimmed, and only the filters that are set. */
export function searchQuery(input: SearchInput): Record<string, string> {
  const query: Record<string, string> = {};
  const text = input.text.trim();
  if (text !== "") {
    query[HubQueryParameter] = text;
  }
  if (input.format !== "any") {
    query[HubFormatParameter] = input.format;
  }
  if (input.task !== "") {
    query[HubTaskParameter] = input.task;
  }
  query[HubSortParameter] = input.sort;
  return query;
}

/** Returns the key of the name of a format. */
export function formatKey(format: HubFormat): StringKey {
  switch (format) {
    case HubFormatPack:
      return "discover.format.pack";
    case HubFormatGGUF:
      return "discover.format.gguf";
    case HubFormatSafetensors:
      return "discover.format.safetensors";
    default:
      return "discover.format.any";
  }
}

/** Returns the key of the name of a kind of choice. */
export function kindKey(kind: HubChoiceKind): StringKey {
  switch (kind) {
    case HubChoicePack:
      return "discover.kind.pack";
    case HubChoiceGGUF:
      return "discover.kind.gguf";
    case HubChoiceCheckpoint:
    default:
      return "discover.kind.checkpoint";
  }
}

/** Runs a search when input is set: only after the user pressed Search. */
export function useHubSearch(input: SearchInput | null): UseQueryResult<HubSearchResponse> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.hubSearch, input],
    queryFn: ({ signal }) =>
      client.request<HubSearchResponse>("GET", "/hub/search", { signal, query: searchQuery(input ?? EMPTY_SEARCH) }),
    enabled: state.kind === "signedIn" && input !== null,
    staleTime: HUB_STALE_MS,
  });
}

/** Reads a repo and its choices at the main revision. */
export function useHubRepo(repo: string): UseQueryResult<HubRepo> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.hubRepo, repo],
    queryFn: ({ signal }) => client.request<HubRepo>("GET", "/hub/repo", { signal, query: { [HubRepoParameter]: repo } }),
    enabled: state.kind === "signedIn",
    staleTime: HUB_STALE_MS,
  });
}

/** Reads the model card of a repo once enabled is true: after the repo itself was read. */
export function useHubCard(repo: string, enabled: boolean): UseQueryResult<HubCard> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.hubCard, repo],
    queryFn: ({ signal }) => client.request<HubCard>("GET", "/hub/card", { signal, query: { [HubRepoParameter]: repo } }),
    enabled: state.kind === "signedIn" && enabled,
    staleTime: HUB_STALE_MS,
  });
}

// A fence of a code block: three or more backticks or tildes.
const FENCE = /^ {0,3}(`{3,}|~{3,})/;
// An image: ![alt](address). The address goes, the alt text stays.
const IMAGE = /!\[([^\]\n]*)\]\([^)\n]*\)/g;
// An HTML tag, opening or closing. A tag needs a letter after "<", so
// "a < b" and an address in angle brackets stay.
const TAG = /<\/?[A-Za-z][A-Za-z0-9-]*(?:\s[^<>]*)?\/?>/g;
// An HTML comment, also one that never ends.
const COMMENT = /<!--[\s\S]*?(?:-->|$)/g;
// A code span: the text between two equal runs of backticks.
const CODE_SPAN = /(`+[^`]*`+)/;

// Reports whether a line ends the fence that started with this marker.
function closesFence(line: string, marker: string): boolean {
  const trimmed = line.trim();
  return trimmed.length >= marker.length && trimmed === (marker[0] ?? "").repeat(trimmed.length);
}

// Changes the parts of a line that are outside its code spans.
function outsideCode(line: string, change: (part: string) => string): string {
  return line
    .split(CODE_SPAN)
    .map((part, index) => (index % 2 === 1 ? part : change(part)))
    .join("");
}

/** The longest model card that Spork reads, in characters. The rest is cut. */
export const CARD_MAX_CHARS = 100_000;
/** The longest line of a model card that Spork reads, in characters. The rest of the line is cut. */
export const CARD_MAX_LINE_CHARS = 2_000;
/** The most lines of one paragraph. A longer run of lines gets a blank line after each group of this many. */
export const CARD_MAX_PARAGRAPH_LINES = 200;

// The marker of a fenced block that starts a line, after up to three spaces. Empty when none.
// A plain scan, with no regular expression, so a hostile line costs time in step with its length.
function fenceMarkerOf(line: string): string {
  let at = 0;
  while (at < 3 && line[at] === " ") {
    at += 1;
  }
  const start = line.slice(at, at + 3);
  return start === "```" || start === "~~~" ? start : "";
}

/**
 * Shortens a model card before any regular expression reads it: the text is
 * cut to CARD_MAX_CHARS, each line to CARD_MAX_LINE_CHARS, and a run of more
 * than CARD_MAX_PARAGRAPH_LINES lines without a blank line gets a blank line
 * after each group of that many. Lines inside a fenced code block are never
 * joined or split. `shortened` says whether a cut was made.
 */
export function limitCard(text: string): { text: string; shortened: boolean } {
  let shortened = text.length > CARD_MAX_CHARS;
  const body = shortened ? text.slice(0, CARD_MAX_CHARS) : text;
  const out: string[] = [];
  let run = 0;
  let fence = "";
  for (const raw of body.split("\n")) {
    let line = raw;
    if (line.length > CARD_MAX_LINE_CHARS) {
      line = line.slice(0, CARD_MAX_LINE_CHARS);
      shortened = true;
    }
    if (fence !== "") {
      if (fenceMarkerOf(line) === fence) {
        fence = "";
      }
      out.push(line);
      run = 0;
      continue;
    }
    const marker = fenceMarkerOf(line);
    if (marker !== "") {
      fence = marker;
      out.push(line);
      run = 0;
      continue;
    }
    if (line.trim() === "") {
      run = 0;
      out.push(line);
      continue;
    }
    if (run === CARD_MAX_PARAGRAPH_LINES) {
      out.push("");
      run = 0;
    }
    run += 1;
    out.push(line);
  }
  return { text: out.join("\n"), shortened };
}

/**
 * Prepares a model card for the parser, after limitCard has shortened it. An
 * image becomes its alt text, and HTML comments and tags go, outside fenced
 * code blocks and code spans. A comment is cut only outside a fence, so a
 * fence that holds "<!--" keeps the rest of the card. The parser never reads
 * HTML, so a tag that stays is text: this step is for reading, and the
 * renderer is what keeps the card safe.
 */
export function cardSource(text: string): string {
  const lines = text.replace(/\r\n?/g, "\n").split("\n");
  const out: string[] = [];
  // The lines outside fences, not yet cleaned. A comment can span lines, so the
  // comments go on the whole run at once.
  let outside: string[] = [];
  let fence: string | null = null;
  const flush = (): void => {
    if (outside.length === 0) {
      return;
    }
    const kept = outside.join("\n").replace(COMMENT, "").split("\n");
    for (const line of kept) {
      out.push(outsideCode(line, (part) => part.replace(IMAGE, "$1").replace(TAG, "")));
    }
    outside = [];
  };
  for (const line of lines) {
    if (fence !== null) {
      if (closesFence(line, fence)) {
        fence = null;
      }
      out.push(line);
      continue;
    }
    const open = FENCE.exec(line);
    if (open) {
      flush();
      fence = open[1] ?? null;
      out.push(line);
      continue;
    }
    outside.push(line);
  }
  flush();
  return out.join("\n");
}
