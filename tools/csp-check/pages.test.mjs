// Tests of the page list of the browser check. Run them with node --test.
// They read the route table as text. They need no browser and no network.

import assert from "node:assert/strict";
import { test } from "node:test";

import { CHAT_PAGE, EXTRA, PAGES, pagesFor, readRoutes, routeProblems } from "./pages.mjs";

const entry = (id, path, params) =>
  `  {\n    id: "${id}",\n    path: "${path}",\n${params ? `    params: "${params}",\n` : ""}    title: "nav.x",\n  },\n`;

const table = (...entries) => `export const routes: readonly RouteEntry[] = [\n${entries.join("")}];\n`;

test("every route of the workbench has a page, a skipped entry, or nothing to open", () => {
  assert.deepEqual(routeProblems(readRoutes()), []);
});

test("the real table has the routes that the page list names", () => {
  const routes = readRoutes();
  assert.equal(routes.length, 16);
  assert.ok(routes.some((route) => route.path === "/serve"));
  assert.ok(routes.some((route) => route.path === "/discover"));
  assert.ok(routes.some((route) => route.path === "/engines"));
  assert.equal(routes.find((route) => route.path === "/chat").params, "/:id?");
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
  assert.deepEqual(routeProblems(routes, ["/chat", CHAT_PAGE], EXTRA, new Map()), []);
});

test("readRoutes reads the path and the params of each entry", () => {
  const source = table(entry("home", "/"), entry("chat", "/chat", "/:id?"));
  assert.deepEqual(readRoutes(source), [
    { path: "/", params: null },
    { path: "/chat", params: "/:id?" },
  ]);
});

test("readRoutes throws on a list with no entries", () => {
  assert.throws(() => readRoutes("export const routes = [\n];\n"), /no entries/);
  assert.throws(() => readRoutes("export const other = 1;\n"), /no export const routes/);
});

test("readRoutes throws on an entry with an id and no path", () => {
  const noPath = table(`  {\n    id: "broken",\n    title: "nav.x",\n  },\n`);
  assert.throws(() => readRoutes(noPath), /no id or no path/);
});

test("readRoutes throws on a one-line entry, which would pass unread", () => {
  const oneLine = table(entry("home", "/"), `  { id: "x", path: "/x", title: "nav.x", element: <X /> },\n`);
  assert.throws(() => readRoutes(oneLine), /not the start of an entry/);
});

test("readRoutes throws on a spread of another list", () => {
  const spread = table(entry("home", "/"), "  ...labRoutes,\n");
  assert.throws(() => readRoutes(spread), /not the start of an entry/);
});

test("readRoutes throws on a nested list inside an entry", () => {
  const nested = table(
    `  {\n    id: "parent",\n    path: "/parent",\n    title: "nav.x",\n    children: [\n      { id: "child", path: "/parent/child" },\n    ],\n  },\n`,
  );
  assert.throws(() => readRoutes(nested), /not a key of an entry in the known form/);
});

test("readRoutes throws on a path that is not a string literal", () => {
  const constant = table(`  {\n    id: "x",\n    path: X_PATH,\n    title: "nav.x",\n  },\n`);
  assert.throws(() => readRoutes(constant), /path must be one string literal|known form/);
});

test("readRoutes throws on an entry that is not closed before the end of the list", () => {
  const open = `export const routes = [\n  {\n    id: "x",\n    path: "/x",\n    title: "nav.x",\n];\n`;
  assert.throws(() => readRoutes(open), /ends inside an entry/);
});

test("the fake run opens every page, and the demo run leaves out the stored conversation", () => {
  assert.deepEqual(pagesFor("fake"), PAGES);
  assert.equal(pagesFor("fake").length, 15);
  assert.ok(pagesFor("fake").includes(CHAT_PAGE));
  assert.ok(!pagesFor("demo").includes(CHAT_PAGE));
  assert.equal(pagesFor("demo").length, 14);
  assert.deepEqual(pagesFor("demo"), PAGES.filter((page) => page !== CHAT_PAGE));
});

test("the demo run covers every route except the parameter page of the stored conversation", () => {
  // The demo daemon has no stored conversation, so /chat has no page below it.
  assert.deepEqual(routeProblems(readRoutes(), pagesFor("demo")), [
    "route /chat takes parameters, and no page of PAGES is below it",
  ]);
});

test("the daemon run opens the same fourteen pages as the demo run", () => {
  assert.deepEqual(pagesFor("daemon"), pagesFor("demo"));
  assert.equal(pagesFor("daemon").length, 14);
  assert.ok(!pagesFor("daemon").includes(CHAT_PAGE));
});

test("an unknown mode has no page list", () => {
  assert.throws(() => pagesFor("daemon-bin"), /no page list/);
});
