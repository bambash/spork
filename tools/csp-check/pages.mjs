// The pages that the browser check opens, and the check that every route of
// the workbench has one. The route table is web/src/app/routes.tsx. This file
// reads its text and does not import it: importing the table would load every
// page, React, and the style sheets into Node.

import { readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const ROUTES = join(resolve(HERE, "..", ".."), "web", "src", "app", "routes.tsx");

// The chat page of the stored conversation. Only the fake daemon has it: the
// check adds the conversation to the fake store with this fixed ID.
export const CHAT_PAGE = "/chat/c-0000000000000001";

// The pages that the fake run opens.
export const PAGES = [
  "/", "/chat", "/models", "/models/discover", "/doctor", "/bench", "/usage",
  "/models/engines", "/integrations", "/settings", "/setup", "/about", "/_gallery", "/no-such-page",
  CHAT_PAGE,
];

// A page that is in no route. The workbench shows its own "not found" for it.
export const EXTRA = new Set(["/no-such-page"]);

// A route that the check does not open, and the reason.
export const SKIPPED = new Map([
  ["/serve", "redirects to /models, which the list holds"],
  ["/discover", "redirects to /models/discover, which the list holds"],
  ["/engines", "redirects to /models/engines, which the list holds"],
]);

// A JavaScript check that a page has drawn its content, for the pages that
// need more than the heading. The chat page draws its table after the heading.
export const PAGE_READY = new Map([[CHAT_PAGE, `document.querySelector("td") !== null`]]);

/**
 * The pages of a run, by mode. "fake" is the default run with the fake daemon.
 * "demo" and "daemon" are a running daemon, which has no stored conversation
 * of the fake.
 */
export function pagesFor(mode) {
  if (mode === "fake") return [...PAGES];
  if (mode === "demo" || mode === "daemon") return PAGES.filter((page) => page !== CHAT_PAGE);
  throw new Error(`no page list for the mode ${mode}`);
}

// The lines of the route list that the reader accepts. Any other line stops the check.
const ENTRY_KEY = /^    (id|path|params|title|strapline|summary|bare|nest|element)\??: /;

/**
 * Reads the route entries from the text of routes.tsx: the path and the params
 * of each. It reads the list between `export const routes` and the line `];`.
 * It accepts one layout only: each entry is `  {`, then one `key: value,` line
 * per line at four spaces, then `  },`. Any other line throws, so that a new
 * layout (a one-line entry, a spread, a nested list) fails the check and does
 * not pass with a page missing.
 */
export function readRoutes(source = readFileSync(ROUTES, "utf8")) {
  const start = source.indexOf("export const routes");
  if (start < 0) throw new Error("routes.tsx has no export const routes");
  const rest = source.slice(start);
  const end = rest.search(/^\];/m);
  if (end < 0) throw new Error("routes.tsx has no end of the route list");
  const lines = rest.slice(0, end).split(/\r?\n/).slice(1);
  const routes = [];
  let entry = null;
  lines.forEach((line, index) => {
    const where = `route list line ${index + 2}`;
    if (line.trim() === "" || /^\s*(\/\/|\/\*|\*)/.test(line)) return;
    if (entry === null) {
      if (line === "  {") {
        entry = { id: false, path: null, params: null };
        return;
      }
      throw new Error(`${where} is not the start of an entry: ${line.trim()}`);
    }
    if (line === "  }," || line === "  },") {
      if (entry.id === false || entry.path === null) throw new Error(`${where}: an entry has no id or no path`);
      routes.push({ path: entry.path, params: entry.params });
      entry = null;
      return;
    }
    const key = ENTRY_KEY.exec(line);
    if (key === null || !line.endsWith(",")) {
      throw new Error(`${where} is not a key of an entry in the known form: ${line.trim()}`);
    }
    if (key[1] === "id") {
      const id = /^    id: "([^"]+)",$/.exec(line);
      if (id === null || entry.id !== false) throw new Error(`${where}: an id must be one string literal, once`);
      entry.id = true;
    } else if (key[1] === "path") {
      const path = /^    path: "([^"]+)",$/.exec(line);
      if (path === null || entry.path !== null) throw new Error(`${where}: a path must be one string literal, once`);
      entry.path = path[1];
    } else if (key[1] === "params") {
      const params = /^    params: "([^"]*)",$/.exec(line);
      if (params === null) throw new Error(`${where}: params must be a string literal`);
      entry.params = params[1];
    }
  });
  if (entry !== null) throw new Error("the route list ends inside an entry");
  if (routes.length === 0) throw new Error("the route list has no entries: the format does not match");
  return routes;
}

/** True when the page is the route's path, or, for a route with params, an address below it. */
function servedBy(page, route) {
  if (page === route.path) return true;
  return route.params !== null && page.startsWith(`${route.path}/`);
}

/**
 * Returns the problems of the page list against the routes, as sentences
 * that name the path. An empty list means that every route has a page.
 */
export function routeProblems(routes, pages = PAGES, extra = EXTRA, skipped = SKIPPED) {
  const problems = [];
  for (const route of routes) {
    if (!pages.some((page) => servedBy(page, route)) && !skipped.has(route.path)) {
      problems.push(`route ${route.path} has no page in PAGES or SKIPPED`);
    }
    if (route.params !== null && !pages.some((page) => page.startsWith(`${route.path}/`))) {
      problems.push(`route ${route.path} takes parameters, and no page of PAGES is below it`);
    }
  }
  for (const page of pages) {
    if (extra.has(page)) continue;
    if (!routes.some((route) => servedBy(page, route))) {
      problems.push(`page ${page} is in no route`);
    }
  }
  for (const path of skipped.keys()) {
    if (!routes.some((route) => route.path === path)) {
      problems.push(`skipped path ${path} is in no route`);
    }
  }
  return problems;
}
