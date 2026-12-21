import { describe, expect, test } from "vitest";

import { table, translate, type StringKey } from "../strings";
import { nav, navGroups } from "./nav";
import { routeById, routes } from "./routes";

describe("the route registry", () => {
  test("gives every route its own id and its own path", () => {
    expect(new Set(routes.map((route) => route.id)).size).toBe(routes.length);
    expect(new Set(routes.map((route) => route.path)).size).toBe(routes.length);
  });

  test("starts every path at the root", () => {
    for (const route of routes) {
      expect(route.path, route.id).toMatch(/^\/[a-z_-]*$/);
    }
  });

  test.each(routes.map((route) => [route.id, route] as const))(
    "%s has a literal title, a strapline and a literal summary",
    (_id, route) => {
      expect(typeof table[route.title]).toBe("string");
      expect(table[route.strapline]).toBeDefined();
      expect(typeof table[route.summary]).toBe("string");
      expect(translate(route.strapline, true)).not.toBe("");
    },
  );

  test("finds a route by its id", () => {
    expect(routeById("models")?.path).toBe("/models");
    expect(routeById("nothing")).toBeUndefined();
  });

  test("keeps the gallery at /_gallery", () => {
    expect(routeById("gallery")?.path).toBe("/_gallery");
  });

  test("keeps the setup page at /setup, out of the navigation", () => {
    expect(routeById("setup")?.path).toBe("/setup");
    expect(nav.some((entry) => entry.route === "setup")).toBe(false);
  });

  test("keeps the About page at /about, out of the navigation", () => {
    expect(routeById("about")?.path).toBe("/about");
    expect(nav.some((entry) => entry.route === "about")).toBe(false);
  });
});

describe("the navigation registry", () => {
  test("lists the eleven pages in order, with literal labels", () => {
    const labels = nav.map((entry) => {
      const route = routeById(entry.route);
      return route ? translate(route.title, false) : `no route for ${entry.route}`;
    });
    expect(labels).toEqual([
      "Home",
      "Serve",
      "Chat",
      "Models",
      "Discover",
      "Engines",
      "Doctor",
      "Bench",
      "Usage",
      "Integrations",
      "Settings",
    ]);
  });

  test("shows the same labels with plain speech", () => {
    for (const entry of nav) {
      const title = routeById(entry.route)?.title as StringKey;
      expect(translate(title, true)).toBe(translate(title, false));
    }
  });

  test("lists every entry once", () => {
    expect(new Set(nav.map((entry) => entry.route)).size).toBe(nav.length);
  });

  test("leaves the gallery out", () => {
    expect(nav.some((entry) => entry.route === "gallery")).toBe(false);
  });

  test("puts every entry in a group that exists, and leaves no group empty", () => {
    const ids = navGroups.map((group) => group.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const entry of nav) {
      expect(ids, entry.route).toContain(entry.group);
    }
    for (const group of navGroups) {
      expect(nav.some((entry) => entry.group === group.id), group.id).toBe(true);
    }
  });

  test("keeps the entries of a group together", () => {
    const order = nav.map((entry) => entry.group);
    const seen: string[] = [];
    for (const group of order) {
      if (seen[seen.length - 1] !== group) {
        expect(seen, `${group} appears twice`).not.toContain(group);
        seen.push(group);
      }
    }
    expect(seen).toEqual(navGroups.map((group) => group.id));
  });

  test("gives every group heading a literal twin", () => {
    for (const group of navGroups) {
      expect(translate(group.title, true)).not.toBe("");
      expect(translate(group.title, true)).not.toBe(translate(group.title, false));
    }
  });
});
