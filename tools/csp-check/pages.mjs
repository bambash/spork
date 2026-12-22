// The pages that the browser check opens, and the check that every route of
// the workbench has one. The route table is web/src/app/routes.tsx. This file
// reads its text and does not import it: importing the table would load every
// page, React, and the style sheets into Node.

import { readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const ROUTES = join(resolve(HERE, "..", ".."), "web", "src", "app", "routes.tsx");

// The pages that every run opens. The last one is a chat with a stored
// conversation. The check adds it to the store with the fixed ID.
export const PAGES = [
  "/", "/chat", "/models", "/discover", "/doctor", "/bench", "/usage",
  "/engines", "/integrations", "/settings", "/setup", "/about", "/_gallery", "/no-such-page",
  "/chat/c-0000000000000001",
];

// A page that is in no route. The workbench shows its own "not found" for it.
export const EXTRA = new Set(["/no-such-page"]);

// A route that the check does not open, and the reason.
export const SKIPPED = new Map([["/serve", "redirects to /models, which the list holds"]]);

/**
 * Reads the route entries from the text of routes.tsx: the path and the
 * params of each. It reads the lines between `export const routes` and the
 * line `];`. It throws when the format does not match, so that a new format
 * fails and does not pass with no routes.
 */
export function readRoutes(source = readFileSync(ROUTES, "utf8")) {
  const start = source.indexOf("export const routes");
  if (start < 0) throw new Error("routes.tsx has no export const routes");
  const rest = source.slice(start);
  const end = rest.search(/^\];/m);
  if (end < 0) throw new Error("routes.tsx has no end of the route list");
  const routes = [];
  let ids = 0;
  let paths = 0;
  let current = null;
  for (const line of rest.slice(0, end).split(/\r?\n/)) {
    if (/^    id: "/.test(line)) {
      ids++;
      current = { path: null, params: null };
      routes.push(current);
      continue;
    }
    const path = /^    path: "([^"]+)",/.exec(line);
    if (path) {
      paths++;
      if (current === null || current.path !== null) throw new Error("a route has a path with no id before it");
      current.path = path[1];
      continue;
    }
    const params = /^    params: "([^"]*)"/.exec(line);
    if (params) {
      if (current === null) throw new Error("a route has params with no id before it");
      current.params = params[1];
    }
  }
  if (ids === 0 || ids !== paths) {
    throw new Error(`routes.tsx has ${ids} id(s) and ${paths} path(s): the format does not match`);
  }
  for (const route of routes) {
    if (route.path === null) throw new Error("a route has an id and no path");
  }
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
