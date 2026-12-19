import { render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../api/provider";
import { PLAIN_SPEECH_KEY, PrefsProvider } from "../app/prefs";
import { signedInApi, testApi, type TestApi } from "../test/api";
import { FakeDaemon } from "../test/fakeDaemon";
import { settleUntil } from "../test/sessionEnv";
import { Home } from "./Home";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders Home without a session: what it shows before any data arrives. */
function renderHome() {
  current = testApi();
  const { hook } = memoryLocation({ path: "/" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Home />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/** Renders Home signed in to a fake daemon. */
async function renderSignedIn(daemon = new FakeDaemon()) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Home />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

describe("Home", () => {
  test("holds its sections, each with an empty state", () => {
    renderHome();
    const serving = screen.getByRole("region", { name: "Now serving" });
    expect(within(serving).getByText("Nothing is loaded.")).toBeInTheDocument();
    expect(within(serving).getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");

    const plate = screen.getByRole("region", { name: "The plate" });
    expect(within(plate).getByRole("group", { name: "GPU memory share" })).toHaveTextContent("No reading yet");
    expect(within(plate).getByRole("group", { name: "Windows RAM" })).toHaveTextContent("No reading yet");

    const attention = screen.getByRole("region", { name: "Needs attention" });
    expect(within(attention).getByText("Nothing to show yet.")).toBeInTheDocument();

    const grade = screen.getByRole("group", { name: "Health inspection" });
    expect(within(grade).getByText("Not inspected yet")).toBeInTheDocument();
    expect(within(grade).getByRole("link", { name: "Open Doctor" })).toHaveAttribute("href", "/doctor");

    const vitals = screen.getByRole("region", { name: "Vitals" });
    expect(within(vitals).getByText("No readings yet.")).toBeInTheDocument();
  });

  test("invents no number", () => {
    const { container } = renderHome();
    // The only figure is the zero at the start of each empty ruler.
    const figures = container.textContent?.match(/\d+/g) ?? [];
    expect(figures).toEqual(["0", "0"]);
    expect(screen.queryByRole("meter")).not.toBeInTheDocument();
    expect(screen.queryByRole("article")).not.toBeInTheDocument();
  });

  test("gives every part a heading of the same level, and the grade card names itself", () => {
    renderHome();
    expect(screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent)).toEqual([
      "Now serving",
      "The plate",
      "Needs attention",
      "Health inspection",
      "Vitals",
      "About this Spork",
    ]);
    // No heading sits under another one: the page has no part inside a part.
    expect(screen.queryByRole("heading", { level: 3 })).not.toBeInTheDocument();
  });

  test("speaks plainly with plain speech", () => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    renderHome();
    expect(screen.getByRole("region", { name: "Loaded models" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Memory" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Doctor" })).toHaveTextContent("Doctor has not run yet");
    expect(screen.queryByText("Now serving")).not.toBeInTheDocument();
    expect(screen.queryByText("The plate")).not.toBeInTheDocument();
  });

  test("says what this Spork is, from its meta route and the event stream", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, version: "0.9.1", control_port: 49152, gateway_port: 49153, home: "/home/sample/spork" };
    await renderSignedIn(daemon);
    const about = screen.getByRole("region", { name: "About this Spork" });
    await waitFor(() => expect(within(about).getByText("0.9.1")).toBeInTheDocument());
    const value = (label: string) => within(about).getByText(label).closest("div")?.querySelector("dd")?.textContent;
    expect(value("Workbench and API port")).toBe("49152");
    expect(value("Gateway port")).toBe("49153");
    expect(value("Home folder")).toBe("/home/sample/spork");
    expect(value("Live updates")).toBe("Connected");
  });

  test("shows a dash, not a guess, before the meta arrives", () => {
    renderHome();
    const about = screen.getByRole("region", { name: "About this Spork" });
    expect(within(about).getAllByText("No reading yet")).toHaveLength(5);
  });

  test("says that the live updates reconnect after a break", async () => {
    const daemon = new FakeDaemon();
    await renderSignedIn(daemon);
    const about = screen.getByRole("region", { name: "About this Spork" });
    await waitFor(() => expect(within(about).getByText("Connected")).toBeInTheDocument());
    daemon.mode = "down";
    daemon.closeStreams();
    await settleUntil(() => current?.api.stream.status() === "down");
    await waitFor(() => expect(within(about).getByText("Reconnecting")).toBeInTheDocument());
  });
});
