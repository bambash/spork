// The route registry: one flat list. The shell draws the page header from the
// entry, so a page holds only its content.
//
// A lane that builds a page gives its entry an `element`. An entry without an
// element shows the shared "not built yet" page, with the summary of what the
// page will hold.

import { lazy, type ReactElement } from "react";
import { Redirect } from "wouter";

import { Bench } from "../pages/bench/Bench";
import { Chat } from "../pages/chat/Chat";
import { Doctor } from "../pages/doctor/Doctor";
import { Home } from "../pages/Home";
import { Integrations } from "../pages/integrations/Integrations";
import { ModelsPage } from "../pages/models/ModelsPage";
import { Setup } from "../pages/setup/Setup";
import { Settings } from "../pages/settings/Settings";
import { Usage } from "../pages/usage/Usage";
import type { StringKey } from "../strings";

// The gallery is a reference for contributors. It loads only when it is opened.
const Gallery = lazy(() => import("../pages/gallery/Gallery"));
// The About page carries every licence text. It loads only when it is opened.
const About = lazy(() => import("../pages/about/About"));

/**
 * An old address: it leads to the page that replaced it, with the query and
 * the fragment of the address. Back does not return to it.
 */
function Moved({ to }: { readonly to: string }) {
  return <Redirect to={`${to}${window.location.search}${window.location.hash}`} replace />;
}

/** One page of the workbench. */
export interface RouteEntry {
  /** A stable name. The navigation registry refers to it. */
  readonly id: string;
  /** The path, from the root: "/models". */
  readonly path: string;
  /** The page title. It is literal, and it is also the navigation label. */
  readonly title: StringKey;
  /** The line beside the title. It may be flavoured. */
  readonly strapline: StringKey;
  /** Set this when the page draws its title for a screen reader only, and no strapline. */
  readonly bare?: boolean;
  /** What the page holds, in one literal sentence. */
  readonly summary: StringKey;
  /** The content of the page. Without it the page is "not built yet". */
  readonly element?: ReactElement;
  /**
   * Set this when the page has routes of its own under its path. The entry
   * then matches every address under the path, and the page shows its own
   * "not found" for an address it does not know.
   */
  readonly nest?: boolean;
  /** The parameters that the page takes after its path, as a pattern of the router: "/:id?". The page then moves its own focus and scroll position when they change. */
  readonly params?: string;
}

/** Every page of the workbench. A page adds one entry. */
export const routes: readonly RouteEntry[] = [
  {
    id: "home",
    path: "/",
    title: "nav.home",
    strapline: "page.home.strapline",
    summary: "page.home.summary",
    element: <Home />,
  },
  // The old address of the Models page. Back does not return to it.
  {
    id: "serve",
    path: "/serve",
    title: "nav.models",
    strapline: "page.models.strapline",
    summary: "page.models.summary",
    element: <Moved to="/models" />,
  },
  {
    id: "chat",
    path: "/chat",
    params: "/:id?",
    title: "nav.chat",
    strapline: "page.chat.strapline",
    bare: true,
    summary: "page.chat.summary",
    element: <Chat />,
  },
  // The Models page has three tabs. Each tab has its own address.
  {
    id: "models",
    path: "/models",
    title: "nav.models",
    strapline: "page.models.strapline",
    summary: "page.models.summary",
    element: <ModelsPage tab="models" />,
  },
  {
    id: "discover",
    path: "/models/discover",
    title: "nav.models",
    strapline: "page.discover.strapline",
    summary: "page.discover.summary",
    element: <ModelsPage tab="discover" />,
  },
  {
    id: "engines",
    path: "/models/engines",
    title: "nav.models",
    strapline: "page.engines.strapline",
    summary: "page.engines.summary",
    element: <ModelsPage tab="engines" />,
  },
  // The old addresses of the Discover and Engines pages. They redirect to their tabs.
  {
    id: "discover-old",
    path: "/discover",
    title: "nav.models",
    strapline: "page.discover.strapline",
    summary: "page.discover.summary",
    element: <Moved to="/models/discover" />,
  },
  {
    id: "engines-old",
    path: "/engines",
    title: "nav.models",
    strapline: "page.engines.strapline",
    summary: "page.engines.summary",
    element: <Moved to="/models/engines" />,
  },
  {
    id: "doctor",
    path: "/doctor",
    title: "nav.doctor",
    strapline: "page.doctor.strapline",
    summary: "page.doctor.summary",
    element: <Doctor />,
  },
  {
    id: "bench",
    path: "/bench",
    title: "nav.bench",
    strapline: "page.bench.strapline",
    summary: "page.bench.summary",
    element: <Bench />,
  },
  // Not in the navigation: Home links to it. The request log and Clear usage are here.
  {
    id: "usage",
    path: "/usage",
    title: "nav.usage",
    strapline: "page.usage.strapline",
    summary: "page.usage.summary",
    element: <Usage />,
  },
  {
    id: "integrations",
    path: "/integrations",
    title: "nav.integrations",
    strapline: "page.integrations.strapline",
    summary: "page.integrations.summary",
    element: <Integrations />,
  },
  {
    id: "settings",
    path: "/settings",
    title: "nav.settings",
    strapline: "page.settings.strapline",
    summary: "page.settings.summary",
    element: <Settings />,
  },
  // Not in the navigation: Get started on Home links to it. Nothing opens it on its own.
  {
    id: "setup",
    path: "/setup",
    title: "setup.title",
    strapline: "page.setup.strapline",
    summary: "page.setup.summary",
    element: <Setup />,
  },
  // Not in the navigation: Home links to it from its About section.
  {
    id: "about",
    path: "/about",
    title: "nav.about",
    strapline: "page.about.strapline",
    summary: "page.about.summary",
    element: <About />,
  },
  // Not in the navigation: the living reference of the design system.
  {
    id: "gallery",
    path: "/_gallery",
    title: "nav.gallery",
    strapline: "page.gallery.strapline",
    summary: "page.gallery.summary",
    element: <Gallery />,
  },
];

/** Returns the route with the given id, or undefined. */
export function routeById(id: string): RouteEntry | undefined {
  return routes.find((route) => route.id === id);
}

// The route with parameters that an address shows, or undefined.
function paramPageOf(address: string): RouteEntry | undefined {
  return routes.find(
    (route) => route.params !== undefined && (address === route.path || address.startsWith(`${route.path}/`)),
  );
}

/** Reports whether both addresses show the same page with other parameters, such as /chat and /chat/c-0123456789abcdef. */
export function staysOnPage(from: string, to: string): boolean {
  const page = paramPageOf(from);
  return page !== undefined && page === paramPageOf(to);
}
