// The tabs of the Models page. Each tab is a route of its own in app/routes.tsx, with the same id and path.

import type { StringKey } from "../../strings";

/** The id of a tab. It is also the id of its route. */
export type ModelsTabId = "models" | "discover" | "engines";

/** One tab of the Models page. */
export interface ModelsTab {
  readonly id: ModelsTabId;
  readonly path: string;
  readonly label: StringKey;
}

/** The tabs, in the order they show. */
export const modelsTabs: readonly ModelsTab[] = [
  { id: "models", path: "/models", label: "models.tab.machine" },
  { id: "discover", path: "/models/discover", label: "nav.discover" },
  { id: "engines", path: "/models/engines", label: "nav.engines" },
];

/** Returns the tab that a route shows, or undefined for a route that is no tab. */
export function modelsTabOf(routeId: string): ModelsTab | undefined {
  return modelsTabs.find((tab) => tab.id === routeId);
}

/**
 * Returns the address of a tab with the query of now and the given changes: a
 * value sets a name, and null removes it. Every other name stays, such as the
 * theme.
 */
export function tabAddress(id: ModelsTabId, search: string, changes: Readonly<Record<string, string | null>>): string {
  const path = modelsTabs.find((tab) => tab.id === id)?.path ?? "/models";
  const query = new URLSearchParams(search);
  for (const [name, value] of Object.entries(changes)) {
    if (value === null) {
      query.delete(name);
    } else {
      query.set(name, value);
    }
  }
  // A slash needs no escaping in a query, and the address reads better without it.
  const text = query.toString().replaceAll("%2F", "/");
  return text === "" ? path : `${path}?${text}`;
}
