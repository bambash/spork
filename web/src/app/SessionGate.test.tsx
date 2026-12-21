import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../api/provider";
import { SESSION_KEY } from "../api/session";
import { testApi, type TestApi } from "../test/api";
import { FakeDaemon } from "../test/fakeDaemon";
import { settleUntil } from "../test/sessionEnv";
import { PLAIN_SPEECH_KEY, PrefsProvider } from "./prefs";
import { HTTPSRequiredPage, httpsAddressOf } from "../pages/session/SessionPages";
import { SessionGate } from "./SessionGate";

const HOST = "127.0.0.1:7776";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** Starts a session against the daemon and renders the gate around a stand-in workbench. */
async function renderGate(daemon: FakeDaemon, settled: (kind: string) => boolean, path = "/") {
  current = testApi(daemon);
  current.api.start();
  const { api } = current;
  await settleUntil(() => settled(api.session.getState().kind));
  const { hook } = memoryLocation({ path });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={api}>
          <SessionGate host={HOST}>
            <p>The workbench</p>
          </SessionGate>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

function title(): HTMLElement {
  return screen.getByRole("heading", { level: 1 });
}

/** The command of the page and its caption. */
function command(): { text: string; caption: string } {
  const figure = screen.getByRole("figure");
  return {
    text: figure.querySelector("code")?.textContent ?? "",
    caption: figure.querySelector("figcaption")?.textContent ?? "",
  };
}

// Each page, how to reach it, and what it says in both speech modes.
const pages = [
  {
    name: "signed out",
    reach: (daemon: FakeDaemon) => void daemon,
    kind: "signedOut",
    title: "This browser is not signed in",
    flavoured: "Staff only",
    literal: "Sign-in needed",
    command: "spork open",
  },
  {
    name: "a sign-in link that did not work",
    reach: () => window.history.replaceState(null, "", "/#code=fixture-code-that-was-used"),
    kind: "signedOut",
    title: "This sign-in link did not work",
    flavoured: "Already picked up",
    literal: "Used, or too old",
    command: "spork open",
  },
  {
    name: "not reachable",
    reach: (daemon: FakeDaemon) => {
      window.localStorage.setItem(SESSION_KEY, daemon.newSession());
      daemon.mode = "down";
    },
    kind: "unreachable",
    title: "Spork does not answer",
    flavoured: "The kitchen is dark",
    literal: "No answer at this address",
    command: "spork start",
  },
  {
    name: "not Spork",
    reach: (daemon: FakeDaemon) => {
      window.localStorage.setItem(SESSION_KEY, daemon.newSession());
      daemon.mode = "impostor";
    },
    kind: "notSpork",
    title: "Another program answers at this address",
    flavoured: "Nothing was sent to it",
    literal: "Nothing was sent to it",
    command: "spork open",
  },
] as const;

describe("the pages without a session", () => {
  describe.each(pages)("$name", (page) => {
    test.each([
      ["flavoured speech", false],
      ["plain speech", true],
    ])("says what happened and names the one command, in %s", async (_mode, plain) => {
      if (plain) {
        window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
      }
      const daemon = new FakeDaemon();
      page.reach(daemon);
      await renderGate(daemon, (kind) => kind === page.kind);

      expect(title()).toHaveTextContent(page.title);
      expect(screen.getByText(plain ? page.literal : page.flavoured)).toBeInTheDocument();
      if (page.flavoured !== page.literal) {
        expect(screen.queryByText(plain ? page.flavoured : page.literal)).not.toBeInTheDocument();
      }
      expect(command().text).toBe(page.command);
      expect(screen.getByRole("button", { name: "Copy" })).toBeInTheDocument();
      expect(document.title).toBe(`${page.title} · Spork`);
      // No rail and no workbench: nothing behind it can be opened.
      expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
      expect(screen.queryByText("The workbench")).not.toBeInTheDocument();
      expect(screen.getByRole("banner")).toBeInTheDocument();
      expect(screen.getByRole("main")).toBeInTheDocument();
    });
  });

  test("says which address answers, and that nothing was sent to it", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    daemon.mode = "impostor";
    await renderGate(daemon, (kind) => kind === "notSpork");
    expect(screen.getByText(/A program at 127\.0\.0\.1:7776 answered/)).toHaveTextContent(
      "Spork sent no session or sign-in data.",
    );
  });

  test("tries again on request, and shows the workbench once Spork answers", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    daemon.mode = "down";
    await renderGate(daemon, (kind) => kind === "unreachable");
    expect(screen.getByText("Trying again by itself")).toBeInTheDocument();

    daemon.mode = "spork";
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await screen.findByText("The workbench");
  });

  test("says when the user signed out, and that the preferences stay", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    await renderGate(daemon, (kind) => kind === "signedIn");
    expect(screen.getByText("The workbench")).toBeInTheDocument();
    await current?.api.session.signOut();
    expect(await screen.findByRole("heading", { level: 1 })).toHaveTextContent("You signed out");
    expect(screen.getByText(/settings are unchanged/)).toBeInTheDocument();
  });

  test("says when the daemon ended the session", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, "fixture-token-of-a-session-that-ended");
    await renderGate(daemon, (kind) => kind === "signedOut");
    expect(title()).toHaveTextContent("Your session ended");
  });

  test("says when the browser gives no random numbers", async () => {
    current = testApi(new FakeDaemon(), { fillRandom: undefined });
    current.api.start();
    render(
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <SessionGate host={HOST}>
            <p>The workbench</p>
          </SessionGate>
        </ApiProvider>
      </PrefsProvider>,
    );
    expect(title()).toHaveTextContent("This browser cannot check Spork");
    expect(screen.getByText("The browser gives no random numbers")).toBeInTheDocument();
    expect(command().text).toBe("spork open");
  });

  test("lets the gallery open without a session", async () => {
    await renderGate(new FakeDaemon(), (kind) => kind === "signedOut", "/_gallery");
    expect(screen.getByText("The workbench")).toBeInTheDocument();
  });

  test("shows a quiet frame while the check runs, with a line only after a moment", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    // The ping never answers.
    current = testApi(daemon, { fetch: () => new Promise<Response>(() => {}) });
    current.api.start();
    render(
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <SessionGate host={HOST}>
            <p>The workbench</p>
          </SessionGate>
        </ApiProvider>
      </PrefsProvider>,
    );
    const status = screen.getByRole("status");
    expect(status).toBeEmptyDOMElement();
    await act(() => vi.advanceTimersByTimeAsync(600));
    expect(status).toHaveTextContent("Checking the connection to Spork");
  });
});

describe("the command of a page", () => {
  test("copies the command with the button", async () => {
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    await renderGate(new FakeDaemon(), (kind) => kind === "signedOut");
    await user.click(screen.getByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith("spork open");
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
    expect(within(screen.getByRole("figure")).getByRole("status")).toHaveTextContent("Copied");
  });

  test("selects the command when the browser refuses the clipboard", async () => {
    const user = userEvent.setup();
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("denied"));
    await renderGate(new FakeDaemon(), (kind) => kind === "signedOut");
    await user.click(screen.getByRole("button", { name: "Copy" }));
    expect(await within(screen.getByRole("figure")).findByText("Selected. Copy it with Ctrl+C.")).toBeInTheDocument();
    expect(window.getSelection()?.toString()).toBe("spork open");
  });
});

describe("a page over plain HTTP from another device", () => {
  test("shows the https page, not the page of another program, for a tab that the daemon answers over HTTPS only", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    daemon.mode = "plainHttp";
    await renderGate(daemon, (kind) => kind === "httpsRequired");
    expect(title()).toHaveTextContent("Open Spork over HTTPS");
    expect(screen.getByText("Spork answers other devices over HTTPS only. Open this page at its https address.")).toBeInTheDocument();
    expect(screen.queryByText("Another program answers at this address")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open over HTTPS" })).toBeInTheDocument();
  });

  test("keeps the host, the port, the path and the query, and changes only the scheme", () => {
    expect(httpsAddressOf("http://192.168.1.20:8765/models?tab=2#top")).toBe("https://192.168.1.20:8765/models?tab=2#top");
    expect(httpsAddressOf("http://example.invalid:8765/")).toBe("https://example.invalid:8765/");
  });

  test("opens the https address of the page with the button", async () => {
    const open = vi.fn();
    const user = userEvent.setup();
    render(
      <PrefsProvider>
        <HTTPSRequiredPage href="http://192.168.1.20:8765/serve?x=1" open={open} />
      </PrefsProvider>,
    );
    await user.click(screen.getByRole("button", { name: "Open over HTTPS" }));
    expect(open).toHaveBeenCalledWith("https://192.168.1.20:8765/serve?x=1");
  });
});
