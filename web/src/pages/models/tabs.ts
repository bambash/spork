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
