// Tests of the page list of the browser check. Run them with node --test.
// They read the route table as text. They need no browser and no network.

import assert from "node:assert/strict";
import { test } from "node:test";

import { EXTRA, readRoutes, routeProblems } from "./pages.mjs";

const entry = (id, path, params) =>
  `  {\n    id: "${id}",\n    path: "${path}",\n${params ? `    params: "${params}",\n` : ""}    title: "nav.x",\n  },\n`;

const table = (...entries) => `export const routes: readonly RouteEntry[] = [\n${entries.join("")}];\n`;

test("every route of the workbench has a page, a skipped entry, or nothing to open", () => {
  assert.deepEqual(routeProblems(readRoutes()), []);
});

test("the real table has the routes that the page list names", () => {
  const paths = readRoutes().map((route) => route.path);
  assert.ok(paths.includes("/"));
  assert.ok(paths.includes("/chat"));
  assert.ok(paths.includes("/serve"));
  assert.equal(readRoutes().find((route) => route.path === "/chat").params, "/:id?");
});

test("a route with no page is reported by its path", () => {
  const routes = [{ path: "/", params: null }, { path: "/new-page", params: null }];
  assert.deepEqual(routeProblems(routes, ["/"], EXTRA, new Map()), ["route /new-page has no page in PAGES or SKIPPED"]);
});

test("a page with no route is reported by its path, and an extra page is not", () => {
  const routes = [{ path: "/", params: null }];
  assert.deepEqual(routeProblems(routes, ["/", "/gone"], EXTRA, new Map()), ["page /gone is in no route"]);
  assert.deepEqual(routeProblems(routes, ["/", "/no-such-page"], EXTRA, new Map()), []);
});

test("a skipped entry with no route is reported by its path", () => {
  const routes = [{ path: "/", params: null }];
  assert.deepEqual(routeProblems(routes, ["/"], EXTRA, new Map([["/old", "gone"]])), ["skipped path /old is in no route"]);
});

test("a route with parameters and no page below it is reported", () => {
  const routes = [{ path: "/chat", params: "/:id?" }];
  assert.deepEqual(routeProblems(routes, ["/chat"], EXTRA, new Map()), [
    "route /chat takes parameters, and no page of PAGES is below it",
  ]);
  assert.deepEqual(routeProblems(routes, ["/chat", "/chat/c-0000000000000001"], EXTRA, new Map()), []);
});

test("readRoutes reads the path and the params of each entry", () => {
  const source = table(entry("home", "/"), entry("chat", "/chat", "/:id?"));
  assert.deepEqual(readRoutes(source), [
    { path: "/", params: null },
    { path: "/chat", params: "/:id?" },
  ]);
});

test("readRoutes throws on a source with no routes, and when an entry has an id and no path", () => {
  assert.throws(() => readRoutes("export const routes = [\n];\n"), /format does not match/);
  assert.throws(() => readRoutes("export const other = 1;\n"), /no export const routes/);
  const noPath = table(`  {\n    id: "broken",\n    title: "nav.x",\n  },\n`);
  assert.throws(() => readRoutes(noPath), /format does not match|no path/);
});
