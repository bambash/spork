// The navigation registry. The rail shows the entries in this order, under
// the heading of their group. A lane that adds a page to the navigation adds
// one entry here and one route in routes.tsx.

import type { StringKey } from "../strings";

/** The groups of the rail. They read like the sections of a menu. */
export type NavGroupId = "service" | "provisions" | "measures" | "house";

/** One group of the rail. */
export interface NavGroup {
  readonly id: NavGroupId;
  /** The heading. It may be flavoured; the labels of the entries are literal. */
  readonly title: StringKey;
}

/** One entry of the rail. */
export interface NavEntry {
  /** The id of the route in routes.tsx. The label is the title of the route. */
  readonly route: string;
  readonly group: NavGroupId;
}

/** The groups of the rail, in the order they show. */
export const navGroups: readonly NavGroup[] = [
  { id: "service", title: "rail.group.service" },
  { id: "provisions", title: "rail.group.provisions" },
  { id: "measures", title: "rail.group.measures" },
  { id: "house", title: "rail.group.house" },
];

/** The entries of the rail, in the order they show. A page adds one line. */
export const nav: readonly NavEntry[] = [
  { route: "home", group: "service" },
  { route: "serve", group: "service" },
  { route: "chat", group: "service" },
  { route: "models", group: "provisions" },
  { route: "discover", group: "provisions" },
  { route: "engines", group: "provisions" },
  { route: "doctor", group: "measures" },
  { route: "bench", group: "measures" },
  { route: "usage", group: "measures" },
  { route: "integrations", group: "house" },
  { route: "settings", group: "house" },
];
