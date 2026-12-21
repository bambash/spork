import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { App } from "../App";
import { SESSION_KEY } from "../api/session";
import { signedInApi, type TestApi } from "../test/api";
import { chatEnd, chatEvent, ChatStream, FakeDaemon, fakeInstance, textChunk } from "../test/fakeDaemon";
import { fetchCalls } from "../test/fetchLog";
import { settleUntil } from "../test/sessionEnv";
import { PLAIN_SPEECH_KEY, THEME_KEY } from "./prefs";

let current: TestApi;

beforeEach(() => {
  vi.stubGlobal("scrollTo", vi.fn());
});

afterEach(() => {
  current.api.stop();
  vi.unstubAllGlobals();
});

async function renderSignedIn(daemon = new FakeDaemon(), path = "/") {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path });
  return render(
    <Router hook={hook}>
      <App api={current.api} />
    </Router>,
  );
}

function rail(): HTMLElement {
  return screen.getByRole("region", { name: "Appearance" });
}

describe("the shell with a session", () => {
  test("shows the version of the daemon at the foot of the rail", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, version: "0.9.3" };
    await renderSignedIn(daemon);
    expect(await within(rail()).findByText("Spork 0.9.3")).toBeInTheDocument();
  });

  test("names a newer release of Spork beside the version", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = {
      ...daemon.meta,
      version: "0.9.0",
      spork_update: { version: "1.0.0", url: "https://github.com/bambash/spork/releases/tag/v1.0.0" },
    };
    await renderSignedIn(daemon);
    expect(await within(rail()).findByText("Spork 0.9.0")).toBeInTheDocument();
    expect(within(rail()).getByRole("link", { name: /^Spork 1\.0\.0 is available/ })).toHaveAttribute(
      "href",
      "https://github.com/bambash/spork/releases/tag/v1.0.0",
    );
  });

  test("shows the newer release as plain text when the daemon names no safe address", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = {
      ...daemon.meta,
      version: "0.9.0",
      spork_update: { version: "1.0.0", url: "http://example.com/x" },
    };
    await renderSignedIn(daemon);
    expect(await within(rail()).findByText("Spork 1.0.0 is available")).toBeInTheDocument();
    expect(within(rail()).queryByRole("link", { name: /is available/ })).not.toBeInTheDocument();
  });

  test("shows no link to a newer release when the daemon names none", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, version: "0.9.0", spork_update: null };
    await renderSignedIn(daemon);
    await within(rail()).findByText("Spork 0.9.0");
    expect(within(rail()).queryByRole("link", { name: /is available/ })).not.toBeInTheDocument();
  });

  test("says in demo mode that the engine and the models are pretend", async () => {
    await renderSignedIn();
    const notice = await screen.findByText("Demo mode");
    expect(notice.closest("div")?.parentElement).toHaveTextContent("The engine and the models are pretend.");
  });

  test("shows no demo notice for a daemon that is not in demo mode", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, demo: false, version: "0.9.4" };
    await renderSignedIn(daemon);
    await within(rail()).findByText("Spork 0.9.4");
    expect(screen.queryByText("Demo mode")).not.toBeInTheDocument();
  });

  test("says quietly in the masthead that live updates are paused while the stream is down", async () => {
    const daemon = new FakeDaemon();
    await renderSignedIn(daemon);
    const banner = screen.getByRole("banner");
    expect(within(banner).queryByText(/Live updates paused/)).not.toBeInTheDocument();

    daemon.mode = "down";
    daemon.closeStreams();
    expect(await within(banner).findByText("Live updates paused. Reconnecting to Spork.")).toBeInTheDocument();
    // The workbench stays for a short break.
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();

    daemon.mode = "spork";
    await settleUntil(() => current.api.stream.status() === "open", 15_000);
    await waitFor(() => expect(within(banner).queryByText(/Live updates paused/)).not.toBeInTheDocument());
  }, 20_000);

  test("signs out from the rail, and keeps the theme and plain speech", async () => {
    const user = userEvent.setup();
    window.localStorage.setItem(THEME_KEY, "cast-iron");
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    const daemon = new FakeDaemon();
    await renderSignedIn(daemon);
    await user.click(within(rail()).getByRole("button", { name: "Sign out" }));

    expect(await screen.findByRole("heading", { level: 1, name: "You signed out" })).toBeInTheDocument();
    expect(fetchCalls().some((call) => call.url === "/api/v1/auth/logout")).toBe(true);
    expect(daemon.sessions.size).toBe(0);
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(window.localStorage.getItem(THEME_KEY)).toBe("cast-iron");
    expect(window.localStorage.getItem(PLAIN_SPEECH_KEY)).toBe("1");
    expect(screen.getByText("Sign-in needed")).toBeInTheDocument();
    expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
  });

  test("forgets the data of the session when it ends", async () => {
    await renderSignedIn();
    await within(rail()).findByText("Spork 0.9.0");
    expect(current.api.queries.getQueryCache().getAll()).not.toHaveLength(0);
    await current.api.session.signOut();
    expect(current.api.queries.getQueryCache().getAll()).toHaveLength(0);
  });

  test("lights the pilot light of the pass while the chat page streams a reply", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 })];
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderSignedIn(daemon, "/chat");
    const pass = screen.getByRole("group", { name: "Now serving" });
    expect(within(pass).getByText("Not generating")).toBeInTheDocument();

    await user.type(await screen.findByRole("textbox", { name: "Message" }), "Hello{Enter}");
    expect(await within(pass).findByText("Generating")).toBeInTheDocument();

    stream.send(chatEvent(textChunk("Hi")) + chatEnd(2));
    expect(await within(pass).findByText("Not generating")).toBeInTheDocument();
  });
});

describe("the loaded model on the pass", () => {
  test("hangs the loaded model on the pass and takes it down after the unload", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [];
    await renderSignedIn(daemon);
    const banner = screen.getByRole("banner");
    expect(await within(banner).findByText("The kitchen is closed")).toBeInTheDocument();

    await current.api.client.request("POST", "/fleet/instances", { body: { model: "demo-chat" } });
    const ticket = await within(banner).findByRole("article", { name: "Demo Chat 1B" });
    expect(within(ticket).getByText("Starting")).toBeInTheDocument();

    daemon.updateInstance("i-test0001", { state: "stopped" });
    await waitFor(() => expect(within(banner).getByText("The kitchen is closed")).toBeInTheDocument());
  });
});
