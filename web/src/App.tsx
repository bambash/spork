import { Suspense, useEffect, useRef, type ReactNode } from "react";
import { Route, Switch, useLocation } from "wouter";

import { ApiProvider, useMeta, useSessionState, useSignOut, useStreamStatus, type Api } from "./api/provider";
import { GeneratingProvider, useGenerating } from "./app/generating";
import { PrefsProvider } from "./app/prefs";
import { RootBoundary } from "./app/RootBoundary";
import { routes, staysOnPage, type RouteEntry } from "./app/routes";
import { SessionGate } from "./app/SessionGate";
import { NotificationButton } from "./notify/NotificationButton";
import { NotificationsProvider } from "./notify/NotificationsProvider";
import { PopupRegion } from "./notify/PopupRegion";
import { useNotificationsEnabled } from "./notify/notifyData";
import { ChatDraftProvider } from "./pages/chat/chatDraft";
import { HistoryStepProvider } from "./pages/models/historyStep";
import { modelsTabOf } from "./pages/models/tabs";
import { isActive, useFleet } from "./pages/serve/fleet";
import { InstanceTicket } from "./pages/serve/InstanceTicket";
import { NotBuiltYet } from "./pages/NotBuiltYet";
import { NotFound } from "./pages/NotFound";
import { PAGE_TITLE_ID, Page } from "./shell/Page";
import { PageBoundary } from "./shell/PageBoundary";
import { Shell } from "./shell/Shell";
import { useT, type StringKey } from "./strings";
import { Status } from "./ui/Badge";
import { Notice } from "./ui/Notice";
import { LinuxWords } from "./vitals/LinuxWords";

interface TitledPageProps {
  readonly title: StringKey;
  readonly strapline: StringKey;
  readonly bare?: boolean | undefined;
  /** The open tab of a page with tabs. It names the browser tab and is read after the title. */
  readonly tab?: StringKey | undefined;
  readonly children: ReactNode;
}

// Draws the page header and names the browser tab after the page.
function TitledPage({ title, strapline, bare, tab, children }: TitledPageProps) {
  const t = useT();
  const pageTitle = t(title);
  const tabTitle = tab === undefined ? undefined : t(tab);
  const documentTitle =
    tabTitle === undefined
      ? t("shell.documentTitle", { page: pageTitle })
      : t("shell.documentTitle.tab", { tab: tabTitle, page: pageTitle });
  const titlePart = tabTitle === undefined ? undefined : t("shell.titlePart", { tab: tabTitle });
  useEffect(() => {
    document.title = documentTitle;
  }, [documentTitle]);
  return (
    <Page title={pageTitle} strapline={t(strapline)} bare={bare} titlePart={titlePart}>
      <PageBoundary>
        {/* A page can load its code on demand. The header shows at once. */}
        <Suspense fallback={null}>{children}</Suspense>
      </PageBoundary>
    </Page>
  );
}

function RoutePage({ route }: { readonly route: RouteEntry }) {
  const t = useT();
  // The tabs of the Models page: the part of the title names the open one, except the first.
  const tab = modelsTabOf(route.id);
  return (
    <TitledPage
      title={route.title}
      strapline={route.strapline}
      bare={route.bare}
      tab={tab !== undefined && tab.id !== "models" ? tab.label : undefined}
    >
      {route.element ?? <NotBuiltYet summary={t(route.summary)} />}
    </TitledPage>
  );
}

/**
 * After the user picks another page, the view starts at the top and the page
 * title takes the focus. A screen reader then reads the new title, and the
 * next Tab goes into the page. A first load keeps the browser's own focus,
 * except an old address: its redirect is a navigation, so the title takes the
 * focus. A step through the history keeps the scroll position that the
 * browser restores.
 *
 * A tab that opened the address keeps the focus: the arrow keys go on from
 * it. A change of tab keeps the scroll: the tab panels of the Models page have
 * a minimum height, so the page stays long while a view reads its data. Back and
 * Forward leave the focus on the title, because the tab that has the focus is
 * then no longer open. The Engines tab follows the same rule for the engine
 * that an address names (D1429).
 */
function useFocusOnNavigation(): void {
  const [location] = useLocation();
  const previous = useRef(location);
  const address = useRef(window.location.pathname);
  const throughHistory = useRef(false);

  useEffect(() => {
    // The browser also fires this event for a link to a part of the same
    // page, such as the skip link. Only a step to another page counts. The
    // flag would else wait, and the next page would keep the old offset.
    const onPopState = (): void => {
      if (window.location.pathname !== address.current) {
        throughHistory.current = true;
      }
    };
    // Capture: this must run before the router's own listener renders the page.
    window.addEventListener("popstate", onPopState, true);
    return () => window.removeEventListener("popstate", onPopState, true);
  }, []);

  useEffect(() => {
    if (previous.current === location) {
      return;
    }
    const from = previous.current;
    previous.current = location;
    address.current = window.location.pathname;
    // The chat page changes its own address while a reply streams, when the
    // daemon gives the ID. That is no navigation: the focus stays in the box.
    if (staysOnPage(from, location)) {
      throughHistory.current = false;
      return;
    }
    // A tab that opened the address keeps the focus: the arrow keys go on from it.
    const focused = document.activeElement;
    if (focused?.getAttribute("role") === "tab" && focused.getAttribute("aria-selected") === "true") {
      throughHistory.current = false;
      return;
    }
    if (throughHistory.current) {
      throughHistory.current = false;
    } else {
      window.scrollTo(0, 0);
    }
    document.getElementById(PAGE_TITLE_ID)?.focus({ preventScroll: true });
  }, [location]);
}

/** The shell with what the daemon says (its version, demo mode, the state of live updates) and whether a reply streams. */
function LiveShell({ children }: { readonly children: ReactNode }) {
  const t = useT();
  const session = useSessionState();
  const stream = useStreamStatus();
  const signOut = useSignOut();
  const meta = useMeta().data;
  // The loaded models hang on the pass. A fleet that cannot be read shows none.
  const fleet = useFleet();
  const tickets = (fleet.data?.instances ?? [])
    .filter(isActive)
    .map((instance) => <InstanceTicket key={instance.id} instance={instance} compact />);
  const signedIn = session.kind === "signedIn";
  const generating = useGenerating();
  const notifications = useNotificationsEnabled();
  // The first connection is quick on loopback, so only a break is worth a word.
  const paused = signedIn && (stream === "down" || !session.proved);
  return (
    <Shell
      status={paused ? <Status tone="waiting">{t("live.paused")}</Status> : null}
      notice={
        meta?.demo ? (
          <Notice kind="info" title={t("demo.title")}>
            {t("demo.body")}
          </Notice>
        ) : null
      }
      tickets={tickets}
      generating={generating}
      version={meta?.version}
      sporkUpdate={meta?.spork_update}
      onSignOut={signedIn ? () => void signOut() : undefined}
      tools={notifications ? <NotificationButton /> : null}
      overlay={notifications ? <PopupRegion /> : null}
    >
      {children}
    </Shell>
  );
}

function Workbench() {
  useFocusOnNavigation();
  return (
    <GeneratingProvider>
      <NotificationsProvider>
        <LiveShell>
          <Switch>
            {routes.map((route) => (
              // The tabs of the Models page share one key: the tab list stays mounted, so the pressed tab keeps the focus.
              <Route
                key={modelsTabOf(route.id) === undefined ? route.id : "models"}
                path={`${route.path}${route.params ?? ""}`}
                nest={route.nest ?? false}
              >
                <RoutePage route={route} />
              </Route>
            ))}
            <Route>
              <TitledPage title="notfound.title" strapline="notfound.strapline">
                <NotFound />
              </TitledPage>
            </Route>
          </Switch>
        </LiveShell>
      </NotificationsProvider>
    </GeneratingProvider>
  );
}

// Keeps the chat draft above the pages, and empties it when the session ends.
// It sits inside the API provider, which holds the session, and above the
// gate, so a visit to another page does not unmount it.
function DraftScope({ children }: { readonly children: ReactNode }) {
  const ended = useSessionState().kind === "signedOut";
  return <ChatDraftProvider ended={ended}>{children}</ChatDraftProvider>;
}

/** Props of the app. */
export interface AppProps {
  /** The session, the client, the event stream and the query cache of the page. */
  readonly api: Api;
}

/**
 * The workbench. It uses the address of the browser. A test wraps it in a
 * router with a location held in memory.
 *
 * Two boundaries catch a failure. Each page has its own, inside the shell,
 * so the shell stays. The outer one catches a failure of the shell itself,
 * so the window never goes blank.
 *
 * Without a session the gate shows the page for the state, without the
 * rail.
 */
export function App({ api }: AppProps) {
  return (
    <RootBoundary>
      <PrefsProvider>
        <ApiProvider api={api}>
          <LinuxWords>
            <DraftScope>
              <SessionGate>
                <HistoryStepProvider>
                  <Workbench />
                </HistoryStepProvider>
              </SessionGate>
            </DraftScope>
          </LinuxWords>
        </ApiProvider>
      </PrefsProvider>
    </RootBoundary>
  );
}
