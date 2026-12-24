import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { App } from "../App";
import type { Fetch } from "../api/client";
import { SESSION_KEY, type SessionEnv } from "../api/session";
import { NotifyChangeReloaded, TopicNotification } from "../api/types.gen";
import { signedInApi, testApi, type TestApi } from "../test/api";
import { FakeDaemon, fakeMeta, fakeNotification } from "../test/fakeDaemon";
import { fetchCalls } from "../test/fetchLog";

let current: TestApi;

afterEach(() => {
  current.api.stop();
  vi.unstubAllGlobals();
});

/** A daemon that keeps notifications. */
function withNotifications(daemon = new FakeDaemon()): FakeDaemon {
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "notifications"] };
  return daemon;
}

/** Renders the App, and waits until the event stream is open: the daemon sends events only to an open stream. */
async function renderApp(daemon: FakeDaemon, path = "/"): Promise<void> {
  vi.stubGlobal("scrollTo", vi.fn());
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path });
  render(
    <Router hook={hook}>
      <App api={current.api} />
    </Router>,
  );
  await waitFor(() => expect(current.api.stream.status()).toBe("open"), { timeout: 15_000 });
}

async function bell(): Promise<HTMLElement> {
  return screen.findByRole("button", { name: /^Notifications/ });
}

/** The region of the popups. It waits for the event that shows it. */
async function popupRegion(): Promise<HTMLElement> {
  return screen.findByRole("region", { name: "New notifications" });
}

describe("the notifications in the workbench", () => {
  test("a daemon without notifications shows no bell and asks nothing", async () => {
    const daemon = new FakeDaemon();
    await renderApp(daemon);
    await screen.findByRole("banner");
    expect(screen.queryByRole("button", { name: /^Notifications/ })).not.toBeInTheDocument();
    expect(daemon.notificationCalls).toEqual([]);
  });

  test("a new notification shows as one popup, and a repeated event shows nothing new", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    const entry = fakeNotification();
    act(() => daemon.raiseNotification(entry));
    const region = await popupRegion();
    expect(within(region).getAllByRole("article")).toHaveLength(1);
    expect(within(region).getByText("Mirepoix 9B did not load")).toBeInTheDocument();

    // The same notification again: its event reads the list once more, and no popup is added.
    const reads = daemon.notificationCalls.length;
    act(() => daemon.raiseNotification(entry));
    await waitFor(() => expect(daemon.notificationCalls.length).toBeGreaterThan(reads));
    await waitFor(() => expect(screen.getByRole("button", { name: "Notifications, 1 unread" })).toBeInTheDocument());
    expect(within(await popupRegion()).getAllByRole("article")).toHaveLength(1);
  });

  test("the region of the popups comes after the main area, so a page can move it", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    act(() => daemon.raiseNotification(fakeNotification()));
    const region = await popupRegion();
    expect(document.querySelector("main ~ [data-popups]")).toBe(region);
  });

  test("three popups at most, the newest first", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    for (const n of [1, 2, 3, 4]) {
      act(() =>
        daemon.raiseNotification(
          fakeNotification({ id: `n-${n}`, kind: "download_failed", params: { repo: `example/model-${n}` } }),
        ),
      );
      await screen.findByText(`Download failed: example/model-${n}`);
    }
    const region = await popupRegion();
    const articles = within(region).getAllByRole("article");
    expect(articles).toHaveLength(3);
    expect(articles[0]).toHaveTextContent("Download failed: example/model-4");
    expect(within(region).queryByText("Download failed: example/model-1")).not.toBeInTheDocument();
  });

  test("a second failure of a model takes the place of its popup, and the bell keeps both", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    act(() => daemon.raiseNotification(fakeNotification({ id: "n-1" })));
    await screen.findByText("Mirepoix 9B did not load");
    act(() => daemon.raiseNotification(fakeNotification({ id: "n-2" })));
    await waitFor(() => expect(screen.getByRole("button", { name: "Notifications, 2 unread" })).toBeInTheDocument());
    expect(within(await popupRegion()).getAllByRole("article")).toHaveLength(1);
  });

  test("failures of two models show two popups", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    act(() => daemon.raiseNotification(fakeNotification({ id: "n-1" })));
    act(() =>
      daemon.raiseNotification(fakeNotification({ id: "n-2", params: { model_name: "Heron 4B", class: "crash" } })),
    );
    const region = await popupRegion();
    await waitFor(() => expect(within(region).getAllByRole("article")).toHaveLength(2));
    expect(within(region).getByText("Mirepoix 9B did not load")).toBeInTheDocument();
    expect(within(region).getByText("Heron 4B did not load")).toBeInTheDocument();
  });

  test("a popup with the focus stays when its model fails again", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    act(() => daemon.raiseNotification(fakeNotification({ id: "n-1" })));
    const close = within(await popupRegion()).getByRole("button", { name: "Close" });
    act(() => close.focus());
    act(() => daemon.raiseNotification(fakeNotification({ id: "n-2" })));
    const region = await popupRegion();
    await waitFor(() => expect(screen.getByRole("button", { name: "Notifications, 2 unread" })).toBeInTheDocument());
    expect(within(region).getAllByRole("article")).toHaveLength(2);
    expect(close).toHaveFocus();
  });

  test("a fresh unread notification shows at load, an old one does not", async () => {
    const daemon = withNotifications();
    daemon.notifications = [
      fakeNotification({
        id: "n-new",
        created_at: new Date().toISOString(),
        params: { model_name: "Heron 4B", class: "crash" },
      }),
      fakeNotification({ id: "n-old" }),
    ];
    await renderApp(daemon);
    const region = await popupRegion();
    expect(within(region).getAllByRole("article")).toHaveLength(1);
    expect(within(region).getByText("Heron 4B did not load")).toBeInTheDocument();
    expect(within(region).queryByText("Mirepoix 9B did not load")).not.toBeInTheDocument();
  });

  test("closing a popup marks it read and keeps it in the list", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    act(() => daemon.raiseNotification(fakeNotification()));
    const user = userEvent.setup();
    await user.click(within(await popupRegion()).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "New notifications" })).not.toBeInTheDocument());
    expect(daemon.notificationCalls).toContain("POST /api/v1/notifications/n-1a2b3c4d/read");

    await user.click(await bell());
    const dialog = await screen.findByRole("dialog", { name: "Notifications" });
    expect(within(dialog).getByText("Mirepoix 9B did not load")).toBeInTheDocument();
  });

  test("after a popup closes, the focus is where it was, else on the page title", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    const bellButton = await bell();
    act(() => daemon.raiseNotification(fakeNotification()));
    const close = within(await popupRegion()).getByRole("button", { name: "Close" });
    const user = userEvent.setup();

    // The focus was on the bell before it went into the popup.
    act(() => bellButton.focus());
    await user.click(close);
    await waitFor(() => expect(screen.queryByRole("region", { name: "New notifications" })).not.toBeInTheDocument());
    expect(bellButton).toHaveFocus();

    // The element before the popup is gone: the focus goes to the page title.
    const gone = document.createElement("button");
    document.body.append(gone);
    act(() => daemon.raiseNotification(fakeNotification({ id: "n-second" })));
    const next = within(await popupRegion()).getByRole("button", { name: "Close" });
    act(() => gone.focus());
    act(() => next.focus());
    act(() => gone.remove());
    await user.click(next);
    await waitFor(() => expect(screen.queryByRole("region", { name: "New notifications" })).not.toBeInTheDocument());
    expect(document.getElementById("page-title")).toHaveFocus();
  });

  test("opening the list marks every notification read", async () => {
    const daemon = withNotifications();
    daemon.notifications = [
      fakeNotification({ id: "n-a", params: { model_name: "Mirepoix 9B", class: "crash" } }),
      fakeNotification({ id: "n-b", kind: "download_finished", severity: "info", params: { repo: "example/tern-9b" } }),
    ];
    await renderApp(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Notifications, 2 unread" }));
    const dialog = await screen.findByRole("dialog", { name: "Notifications" });
    await waitFor(() => expect(daemon.notificationCalls).toContain("POST /api/v1/notifications/read"));
    expect(within(dialog).getByText("Mirepoix 9B did not load")).toBeInTheDocument();
    expect(within(dialog).getByText("Download finished: example/tern-9b")).toBeInTheDocument();
    await waitFor(async () => expect((await bell()).getAttribute("aria-label")).toBe("Notifications"));
  });

  test("dismiss one and dismiss all", async () => {
    const daemon = withNotifications();
    daemon.notifications = [
      fakeNotification({ id: "n-a", params: { model_name: "Mirepoix 9B", class: "crash" } }),
      fakeNotification({ id: "n-b", params: { model_name: "Heron 4B", class: "crash" } }),
    ];
    await renderApp(daemon);
    const user = userEvent.setup();
    await user.click(await bell());
    const dialog = await screen.findByRole("dialog", { name: "Notifications" });
    await user.click(within(dialog).getByRole("button", { name: "Dismiss: Mirepoix 9B did not load" }));
    await waitFor(() => expect(within(dialog).queryByText("Mirepoix 9B did not load")).not.toBeInTheDocument());
    expect(within(dialog).getByText("Heron 4B did not load")).toBeInTheDocument();

    await user.click(within(dialog).getByRole("button", { name: "Dismiss all" }));
    expect(await within(dialog).findByText("No notifications")).toBeInTheDocument();
    expect(daemon.notificationCalls).toContain("DELETE /api/v1/notifications/n-a");
    expect(daemon.notificationCalls).toContain("DELETE /api/v1/notifications");
  });

  test("View leads to the page and closes the list", async () => {
    const daemon = withNotifications();
    daemon.notifications = [fakeNotification({ id: "n-v", target: "serve" })];
    await renderApp(daemon, "/models");
    const user = userEvent.setup();
    await user.click(await bell());
    const dialog = await screen.findByRole("dialog", { name: "Notifications" });
    await user.click(within(dialog).getByRole("link", { name: "View" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Notifications" })).not.toBeInTheDocument());
    expect(await screen.findByRole("heading", { level: 1, name: "Models" })).toBeInTheDocument();
  });

  test("View on a failed conversion focuses Prep, when both reads are cached from another page", async () => {
    const daemon = withNotifications();
    daemon.notifications = [
      fakeNotification({
        id: "n-prep",
        kind: "prep_failed",
        severity: "problem",
        target: "models",
        action: "",
        params: { source: "Example-27B-NVFP4", code: "converter_failed", message: "The converter stopped with an error." },
      }),
    ];
    // The browser's address is used, as in the browser: the link to #prep then routes by its path.
    vi.stubGlobal("scrollTo", vi.fn());
    current = await signedInApi(daemon);
    window.history.replaceState(null, "", "/models");
    render(<App api={current.api} />);
    await waitFor(() => expect(current.api.stream.status()).toBe("open"), { timeout: 15_000 });
    await screen.findByRole("table");
    await screen.findByRole("button", { name: /^Prep/ });
    // Leave Models for Home. Its reads stay cached, so the next mount has both at once.
    const user = userEvent.setup();
    await user.click(screen.getByRole("link", { name: "Home" }));
    await screen.findByRole("banner");
    const scrolled: string[] = [];
    const element = Element.prototype as { scrollIntoView?: unknown };
    const original = element.scrollIntoView;
    element.scrollIntoView = function (this: Element) {
      scrolled.push(this.id);
    };
    try {
      await user.click(await bell());
      const dialog = await screen.findByRole("dialog", { name: "Notifications" });
      await user.click(within(dialog).getByRole("link", { name: "View" }));
      await screen.findByRole("table");
      const prep = await screen.findByRole("button", { name: /^Prep/ });
      await waitFor(() => expect(prep).toHaveFocus());
      expect(prep).toHaveAttribute("aria-expanded", "true");
      expect(scrolled.at(-1)).toBe("prep");
    } finally {
      window.history.replaceState(null, "", "/");
      if (original === undefined) {
        delete element.scrollIntoView;
      } else {
        element.scrollIntoView = original;
      }
    }
  });

  test("the bell and the list work by keyboard", async () => {
    const daemon = withNotifications();
    daemon.notifications = [fakeNotification({ id: "n-k" })];
    await renderApp(daemon);
    const user = userEvent.setup();
    const button = await bell();
    button.focus();
    await user.keyboard("{Enter}");
    const dialog = await screen.findByRole("dialog", { name: "Notifications" });
    expect(dialog.contains(document.activeElement)).toBe(true);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Notifications" })).not.toBeInTheDocument());
    expect(document.activeElement).toBe(button);
  });

  test("a notification that another tab dismissed leaves the popups", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    act(() => daemon.raiseNotification(fakeNotification()));
    await popupRegion();
    act(() => daemon.publish(TopicNotification, { change: "dismissed", id: "n-1a2b3c4d", entry: null }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "New notifications" })).not.toBeInTheDocument());
  });

  test("the list is read again when the event stream connects", async () => {
    // The stream is refused at first, so the list is read before the first connection.
    const daemon = withNotifications();
    daemon.refuseStream = true;
    vi.stubGlobal("scrollTo", vi.fn());
    // signedInApi waits for an open stream, which this test holds back, so the session starts here.
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    current = testApi(daemon);
    current.api.start();
    const { hook } = memoryLocation({ path: "/" });
    render(
      <Router hook={hook}>
        <App api={current.api} />
      </Router>,
    );
    await waitFor(() => expect(daemon.notificationCalls).toContain("GET /api/v1/notifications"));
    // A notification arrives while no stream is open, so no event tells the page.
    daemon.notifications = [fakeNotification({ id: "n-quiet", kind: "download_finished", severity: "info", params: { repo: "example/tern-9b" } })];
    daemon.refuseStream = false;
    // The stream retries after a pause that grows, so this wait is longer than the default.
    await waitFor(() => expect(current.api.stream.status()).toBe("open"), { timeout: 15_000 });
    expect(await screen.findByRole("button", { name: "Notifications, 1 unread" })).toBeInTheDocument();
  }, 20_000);

  test("a failed read request is sent once, and the list does not send it again", async () => {
    const daemon = withNotifications();
    daemon.notifications = [fakeNotification({ id: "n-a" })];
    await startApp(daemon, { fetch: failing(daemon, (method, path) => method === "POST" && path === "/api/v1/notifications/read") });
    const user = userEvent.setup();
    const listReadsBefore = listReads(daemon);
    await user.click(await screen.findByRole("button", { name: "Notifications, 1 unread" }));
    await screen.findByRole("dialog", { name: "Notifications" });
    expect(await screen.findByText(FAILED_CHANGE)).toBeInTheDocument();
    // The failed request makes the list read again. That read must not send the request again.
    await waitFor(() => expect(listReads(daemon)).toBeGreaterThan(listReadsBefore));
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(postsTo("/notifications/read")).toBe(1);
  });

  test("a failed dismiss shows a notice and keeps the entry in the list", async () => {
    const daemon = withNotifications();
    daemon.notifications = [fakeNotification({ id: "n-a" })];
    await startApp(daemon, { fetch: failing(daemon, (method, path) => method === "DELETE" && path === "/api/v1/notifications/n-a") });
    const user = userEvent.setup();
    await user.click(await bell());
    const dialog = await screen.findByRole("dialog", { name: "Notifications" });
    await user.click(within(dialog).getByRole("button", { name: "Dismiss: Mirepoix 9B did not load" }));
    expect(await within(dialog).findByText(FAILED_CHANGE)).toBeInTheDocument();
    expect(within(dialog).getByText("Mirepoix 9B did not load")).toBeInTheDocument();
  });

  test("the bell shows 99+ for more than 99 unread", async () => {
    const daemon = withNotifications();
    daemon.notifications = Array.from({ length: 100 }, (_, i) => fakeNotification({ id: `n-${i}` }));
    await startApp(daemon);
    expect(await screen.findByRole("button", { name: "Notifications, 100 unread" })).toBeInTheDocument();
    expect(screen.getByText("99+")).toBeInTheDocument();
  });

  test("a popup that leaves by its timer leaves the notification unread", async () => {
    const daemon = withNotifications();
    await startApp(daemon);
    await bell();
    act(() =>
      daemon.raiseNotification(
        fakeNotification({ id: "n-info", kind: "download_finished", severity: "info", params: { repo: "example/tern-9b" } }),
      ),
    );
    await popupRegion();
    // An information popup with no action leaves after 12 seconds.
    await waitFor(() => expect(screen.queryByRole("region", { name: "New notifications" })).not.toBeInTheDocument(), {
      timeout: 20_000,
    });
    expect(postsTo("/notifications/")).toBe(0);
    expect(await screen.findByRole("button", { name: "Notifications, 1 unread" })).toBeInTheDocument();
  }, 30_000);

  test.each(["resolved", "dismissed"])("a notification that is %s shows no popup when its raise comes later", async (change) => {
    const daemon = withNotifications();
    await startApp(daemon);
    await bell();
    act(() => daemon.publish(TopicNotification, { change, id: "n-gone", entry: null }));
    act(() => daemon.raiseNotification(fakeNotification({ id: "n-gone" })));
    // The list shows the notification once the raise has been read. Then the popups are checked.
    expect(await screen.findByRole("button", { name: "Notifications, 1 unread" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "New notifications" })).not.toBeInTheDocument();
  });

  test("a notification that a read after a reconnect finds shows once, and not again on the next read", async () => {
    const daemon = withNotifications();
    await startApp(daemon);
    await bell();
    // Raised while no stream is open: no event reaches the page, only the list shows it.
    daemon.notifications = [fakeNotification({ id: "n-late", created_at: new Date().toISOString() })];
    daemon.closeStreams();
    const region = await screen.findByRole("region", { name: "New notifications" }, { timeout: 15_000 });
    expect(within(region).getAllByRole("article")).toHaveLength(1);

    const readsBefore = listReads(daemon);
    daemon.closeStreams();
    await waitFor(() => expect(listReads(daemon)).toBeGreaterThan(readsBefore), { timeout: 15_000 });
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(within(region).getAllByRole("article")).toHaveLength(1);
  }, 30_000);
});

/** The text of a failed change, as the panel shows it. */
const FAILED_CHANGE = "Spork could not change the notifications. Try again.";

/** Answers the routes that `fails` names with 500, and sends every other call to the fake daemon. */
function failing(daemon: FakeDaemon, fails: (method: string, path: string) => boolean): Fetch {
  return async (input, init) => {
    const path = new URL(String(input), "http://workbench.invalid").pathname;
    if (fails(init?.method ?? "GET", path)) {
      return new Response(JSON.stringify({ error: { code: "internal", message: "The test fails this request." } }), {
        status: 500,
        headers: { "Content-Type": "application/json" },
      });
    }
    return daemon.fetch(String(input), init ?? {});
  };
}

/** Starts the App for a session, with the given fetch. The stream opens before the test goes on. */
async function startApp(daemon: FakeDaemon, overrides: Partial<SessionEnv> = {}): Promise<void> {
  vi.stubGlobal("scrollTo", vi.fn());
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  current = testApi(daemon, overrides);
  current.api.start();
  const { hook } = memoryLocation({ path: "/" });
  render(
    <Router hook={hook}>
      <App api={current.api} />
    </Router>,
  );
  await waitFor(() => expect(current.api.stream.status()).toBe("open"), { timeout: 15_000 });
}

/** The number of reads of the list that the daemon answered. */
function listReads(daemon: FakeDaemon): number {
  return daemon.notificationCalls.filter((call) => call === "GET /api/v1/notifications").length;
}

/** The number of POST requests to a notification route that holds the path, sent by the page. */
function postsTo(path: string): number {
  return fetchCalls().filter((call) => call.method === "POST" && call.url.includes(path)).length;
}

/** A notice of a newer release of Spork, as the daemon raises it. */
function sporkEntry(url: string) {
  return fakeNotification({
    id: "n-spork-0-2-0",
    kind: "spork_update",
    severity: "info",
    target: "",
    action: "spork_release",
    params: { version: "0.2.0", current_version: "0.1.0", url },
  });
}

describe("a notice of a newer release of Spork", () => {
  test("a notice of a newer release of Spork links to its release page and the update steps", async () => {
    const release = "https://github.com/bambash/spork/releases/tag/v0.2.0";
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    act(() => daemon.raiseNotification(sporkEntry(release)));
    const region = await popupRegion();
    expect(within(region).getByText("Spork 0.2.0 is available")).toBeInTheDocument();
    const releaseLink = within(region).getByRole("link", { name: /^Release page/ });
    expect(releaseLink).toHaveAttribute("href", release);
    expect(releaseLink).toHaveAttribute("target", "_blank");
    expect(releaseLink).toHaveAttribute("rel", expect.stringContaining("noopener"));
    expect(releaseLink).toHaveAttribute("rel", expect.stringContaining("noreferrer"));
    expect(within(region).queryByRole("link", { name: /^Install steps/ })).not.toBeInTheDocument();
    expect(within(region).getByText(/Update Spork/)).toBeInTheDocument();
    expect(within(region).queryByRole("link", { name: "View" })).not.toBeInTheDocument();
  });

  test("a release address that is not safe to open shows the text with no link", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    act(() => daemon.raiseNotification(sporkEntry("http://example.com/x")));
    const region = await popupRegion();
    expect(within(region).getByText("Spork 0.2.0 is available")).toBeInTheDocument();
    expect(within(region).queryByRole("link", { name: /^Release page/ })).not.toBeInTheDocument();
  });

  test("a Spork notice reads the meta again", async () => {
    const release = "https://github.com/bambash/spork/releases/tag/v0.2.0";
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    const metaReads = () => fetchCalls().filter((call) => call.url.includes("/api/v1/meta")).length;
    const before = metaReads();
    daemon.meta = { ...daemon.meta, spork_update: { version: "0.2.0", url: release } };
    act(() => daemon.raiseNotification(sporkEntry(release)));
    await waitFor(() => expect(metaReads()).toBeGreaterThan(before));
    const rail = screen.getByRole("region", { name: "Appearance" });
    expect(await within(rail).findByRole("link", { name: /^Spork 0\.2\.0 is available/ })).toHaveAttribute("href", release);
  });

  test("a reloaded change reads the meta again and shows no popup", async () => {
    const daemon = withNotifications();
    await renderApp(daemon);
    await bell();
    const metaReads = () => fetchCalls().filter((call) => call.url.includes("/api/v1/meta")).length;
    const before = metaReads();
    act(() => daemon.publish(TopicNotification, { change: NotifyChangeReloaded, id: "", entry: null }));
    await waitFor(() => expect(metaReads()).toBeGreaterThan(before));
    expect(screen.queryByRole("region", { name: "New notifications" })).not.toBeInTheDocument();
  });
});
