import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../api/provider";
import { PLAIN_SPEECH_KEY, PrefsProvider } from "../app/prefs";
import { signedInApi, testApi, type TestApi } from "../test/api";
import {
  FakeDaemon,
  fakeCleanReport,
  fakeDoctorReport,
  fakeEngine,
  fakeInstance,
  fakeModel,
  fakeVitals,
} from "../test/fakeDaemon";
import { settle, settleUntil } from "../test/sessionEnv";
import { formatDate } from "../ui/format";
import { Home } from "./Home";

/** Opens About this Spork, as a person does. The section starts closed. */
async function openAbout(): Promise<HTMLElement> {
  await userEvent.setup().click(screen.getByRole("button", { name: "About this Spork" }));
  return screen.getByRole("group", { name: "About this Spork" });
}

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  Reflect.deleteProperty(document, "visibilityState");
});

// Plays the browser hiding or showing the tab.
function setHidden(hidden: boolean): void {
  if (hidden) {
    Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "hidden" });
  } else {
    Reflect.deleteProperty(document, "visibilityState");
  }
  document.dispatchEvent(new Event("visibilitychange"));
}

function vitalsValue(label: string): string | undefined {
  const vitals = screen.getByRole("region", { name: "Vitals" });
  return within(vitals).getByText(label).closest("div")?.querySelector("dd")?.textContent?.replaceAll("\u00a0", " ");
}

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

  test("keeps About this Spork closed until a person opens it", () => {
    renderHome();
    expect(screen.getByRole("button", { name: "About this Spork" })).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("group", { name: "About this Spork" })).not.toBeInTheDocument();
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
    const about = await openAbout();
    await waitFor(() => expect(within(about).getByText("0.9.1")).toBeInTheDocument());
    const value = (label: string) => within(about).getByText(label).closest("div")?.querySelector("dd")?.textContent;
    expect(value("Workbench and API port")).toBe("49152");
    expect(value("Gateway port")).toBe("49153");
    expect(value("Home folder")).toBe("/home/sample/spork");
    expect(value("Live updates")).toBe("Connected");
  });

  test("names a newer release beside the version", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = {
      ...daemon.meta,
      version: "0.9.1",
      spork_update: { version: "0.9.2", url: "https://github.com/bambash/spork/releases/tag/v0.9.2" },
    };
    await renderSignedIn(daemon);
    const about = await openAbout();
    await waitFor(() =>
      expect(within(about).getByRole("link", { name: /^Spork 0\.9\.2 is available/ })).toHaveAttribute(
        "href",
        "https://github.com/bambash/spork/releases/tag/v0.9.2",
      ),
    );
  });

  test("shows a dash, not a guess, before the meta arrives", async () => {
    renderHome();
    const about = await openAbout();
    expect(within(about).getAllByText("No reading yet")).toHaveLength(5);
  });

  test("links to the licence and credits", async () => {
    renderHome();
    const about = await openAbout();
    expect(within(about).getByRole("link", { name: "Licence and credits" })).toHaveAttribute("href", "/about");
  });

  test("says that the live updates reconnect after a break", async () => {
    const daemon = new FakeDaemon();
    await renderSignedIn(daemon);
    const about = await openAbout();
    await waitFor(() => expect(within(about).getByText("Connected")).toBeInTheDocument());
    daemon.mode = "down";
    daemon.closeStreams();
    await settleUntil(() => current?.api.stream.status() === "down");
    await waitFor(() => expect(within(about).getByText("Reconnecting")).toBeInTheDocument());
  });

  test("shows the instance that the fleet serves, with links to Serve and Chat", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    await renderSignedIn(daemon);
    const serving = screen.getByRole("region", { name: "Now serving" });
    await waitFor(() => expect(within(serving).getByText("Demo Chat 1B")).toBeInTheDocument());
    expect(within(serving).getByText("Ready")).toBeInTheDocument();
    expect(within(serving).getByRole("link", { name: "Open Serve" })).toHaveAttribute("href", "/serve");
    expect(within(serving).getByRole("link", { name: "Open Chat" })).toHaveAttribute("href", "/chat");
    expect(within(serving).queryByText("Nothing is loaded.")).not.toBeInTheDocument();
  });

  test("shows the empty state when the fleet has no instance", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [];
    await renderSignedIn(daemon);
    await waitFor(() => expect(daemon.historyReads).toBe(1));
    const serving = screen.getByRole("region", { name: "Now serving" });
    expect(within(serving).getByText("Nothing is loaded.")).toBeInTheDocument();
  });

  test("draws the plate from the last sample", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    await renderSignedIn(daemon);
    const plate = screen.getByRole("region", { name: "The plate" });
    await waitFor(() =>
      expect(within(plate).getByRole("group", { name: "GPU memory share" })).toHaveTextContent("12 GB of 64 GB used"),
    );
    expect(within(plate).getByRole("group", { name: "Windows RAM" })).toHaveTextContent("12 GB of 32 GB used");
    const commit = within(plate).getByRole("meter", { name: "Commit charge" });
    expect(commit.getAttribute("aria-valuetext")?.replaceAll("\u00a0", " ")).toBe("18 GB of 40 GB");
  });

  test("says that a bar without GPU data has no reading, and never shows zero", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ gpu: { ...fakeVitals().gpu, memory_used_bytes: null } })];
    await renderSignedIn(daemon);
    const plate = screen.getByRole("region", { name: "The plate" });
    await waitFor(() =>
      expect(within(plate).getByRole("group", { name: "Windows RAM" })).toHaveTextContent("12 GB of 32 GB used"),
    );
    const gpu = within(plate).getByRole("group", { name: "GPU memory share" });
    expect(gpu).toHaveTextContent("No reading yet");
    expect(gpu).not.toHaveTextContent("0 MB");
  });

  test("adds each sample from the event stream", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    await renderSignedIn(daemon);
    await waitFor(() => expect(vitalsValue("CPU use")).toBe("22%"));
    daemon.addVitals(fakeVitals({ at: "2026-01-01T00:10:02Z", cpu_use_percent: 64 }));
    await waitFor(() => expect(vitalsValue("CPU use")).toBe("64%"));
    expect(daemon.historyReads).toBe(1);
  });

  test("stops while hidden and reads the history again when shown", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    await renderSignedIn(daemon);
    await waitFor(() => expect(vitalsValue("CPU use")).toBe("22%"));

    const reads = daemon.historyReads;
    act(() => setHidden(true));
    daemon.addVitals(fakeVitals({ at: "2026-01-01T00:10:02Z", cpu_use_percent: 64 }));
    await act(() => settle());
    expect(vitalsValue("CPU use")).toBe("22%");
    expect(daemon.historyReads).toBe(reads);

    act(() => setHidden(false));
    await waitFor(() => expect(daemon.historyReads).toBeGreaterThan(reads));
    await waitFor(() => expect(vitalsValue("CPU use")).toBe("64%"));
  });

  test("shows the grade and the day of the last report of the doctor", async () => {
    await renderSignedIn();
    const grade = screen.getByRole("group", { name: "Health inspection" });
    await waitFor(() => expect(within(grade).getByText("Grade B")).toBeInTheDocument());
    const day = formatDate(new Date(fakeDoctorReport().ran_at));
    expect(within(grade).getByText(`Inspected ${day}`)).toBeInTheDocument();
    expect(within(grade).getByRole("link", { name: "Open Doctor" })).toHaveAttribute("href", "/doctor");
  });

  test("lists the findings that need attention, each with its status and a link to Doctor", async () => {
    await renderSignedIn();
    const attention = screen.getByRole("region", { name: "Needs attention" });
    const link = await within(attention).findByRole("link", { name: "The sample switch is off." });
    expect(link).toHaveAttribute("href", "/doctor");
    expect(within(attention).getByText("Warning")).toBeInTheDocument();
    expect(within(attention).queryByText("The sample folder can be written.")).not.toBeInTheDocument();
    expect(within(attention).queryByText("Nothing to show yet.")).not.toBeInTheDocument();
  });

  test("keeps the empty state of Needs attention when no finding needs it", async () => {
    const daemon = new FakeDaemon();
    daemon.doctorReport = fakeCleanReport();
    await renderSignedIn(daemon);
    const grade = screen.getByRole("group", { name: "Health inspection" });
    await waitFor(() => expect(within(grade).getByText("Grade A")).toBeInTheDocument());
    const attention = screen.getByRole("region", { name: "Needs attention" });
    expect(within(attention).getByText("Nothing to show yet.")).toBeInTheDocument();
    expect(within(attention).queryByRole("link")).not.toBeInTheDocument();
  });

  test("keeps the grade card and Needs attention empty when the doctor is not available", async () => {
    const daemon = new FakeDaemon();
    daemon.doctor = "off";
    await renderSignedIn(daemon);
    await waitFor(() => expect(daemon.doctorReads).toBe(1));
    await act(() => settle());
    const grade = screen.getByRole("group", { name: "Health inspection" });
    expect(within(grade).getByText("Not inspected yet")).toBeInTheDocument();
    const attention = screen.getByRole("region", { name: "Needs attention" });
    expect(within(attention).getByText("Nothing to show yet.")).toBeInTheDocument();
  });

  test("shows Get started first on a new machine, with Install an engine next", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, demo: false };
    daemon.engines = [{ ...fakeEngine, state: "not_found" }];
    daemon.models = [];
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    daemon.instances = [];
    await renderSignedIn(daemon);
    const steps = await screen.findByRole("region", { name: "Get started" });
    expect(within(steps).getByRole("group", { name: "Install an engine: Next" })).toBeInTheDocument();
    expect(within(steps).getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/engines");
    const headings = screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent);
    expect(headings.filter((heading) => heading !== "Set up Spork")[0]).toBe("Get started");
  });

  test("gets Get started out of the way once an engine and a model are there", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, demo: false };
    daemon.engines = [fakeEngine];
    daemon.models = [fakeModel];
    daemon.modelFolders = { dir: "/models/main", extra_dirs: [] };
    daemon.instances = [];
    await renderSignedIn(daemon);
    const serving = screen.getByRole("region", { name: "Now serving" });
    await waitFor(() => expect(within(serving).getByRole("link", { name: "Open Serve" })).toBeInTheDocument());
    expect(screen.queryByRole("region", { name: "Get started" })).not.toBeInTheDocument();
  });

  test("offers Connect a client under a loaded model", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    await renderSignedIn(daemon);
    const serving = screen.getByRole("region", { name: "Now serving" });
    await waitFor(() => expect(within(serving).getByText("Demo Chat 1B")).toBeInTheDocument());
    expect(within(serving).getByRole("link", { name: "Connect a client" })).toHaveAttribute("href", "/integrations");
  });

  test("shows no checklist before the reads answer, so no step flashes", () => {
    renderHome();
    expect(screen.queryByRole("region", { name: "Get started" })).not.toBeInTheDocument();
    expect(screen.queryByText("Install an engine: Next")).not.toBeInTheDocument();
  });

  test("gives the Now serving part no link while the checklist shows", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, demo: false };
    daemon.engines = [{ ...fakeEngine, state: "not_found" }];
    daemon.models = [];
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    daemon.instances = [];
    await renderSignedIn(daemon);
    const steps = await screen.findByRole("region", { name: "Get started" });
    expect(steps).toBeInTheDocument();
    const serving = screen.getByRole("region", { name: "Now serving" });
    expect(within(serving).getByText("Nothing is loaded.")).toBeInTheDocument();
    expect(within(serving).queryByRole("link")).not.toBeInTheDocument();
  });

  test("keeps the checklist gone when the integrations fail on a set-up machine", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, demo: false };
    daemon.engines = [fakeEngine];
    daemon.models = [fakeModel];
    daemon.modelFolders = { dir: "/models/main", extra_dirs: [] };
    daemon.instances = [];
    daemon.integrationService = "off";
    await renderSignedIn(daemon);
    const serving = screen.getByRole("region", { name: "Now serving" });
    await waitFor(() => expect(within(serving).getByRole("link", { name: "Open Serve" })).toBeInTheDocument());
    await act(() => settle());
    expect(screen.queryByRole("region", { name: "Get started" })).not.toBeInTheDocument();
    expect(screen.queryByText("Spork could not read the state of this machine. Reload to try again.")).not.toBeInTheDocument();
  });

  test("still shows step 1 as next when the integrations fail on a new machine", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, demo: false };
    daemon.engines = [{ ...fakeEngine, state: "not_found" }];
    daemon.models = [];
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    daemon.instances = [];
    daemon.integrationService = "off";
    await renderSignedIn(daemon);
    const steps = await screen.findByRole("region", { name: "Get started" });
    expect(within(steps).getByRole("group", { name: "Install an engine: Next" })).toBeInTheDocument();
    expect(within(steps).queryByText("Spork could not read the state of this machine. Reload to try again.")).not.toBeInTheDocument();
  });

  test("shows no Get started in demo mode", async () => {
    const daemon = new FakeDaemon();
    await renderSignedIn(daemon);
    await act(() => settle());
    expect(screen.queryByRole("region", { name: "Get started" })).not.toBeInTheDocument();
  });

  /** A new machine: no working engine and no model. Invented values. */
  function newMachine(): FakeDaemon {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, demo: false };
    daemon.engines = [{ ...fakeEngine, state: "not_found" }];
    daemon.models = [];
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    daemon.instances = [];
    return daemon;
  }

  test("a first run shows the invite above Get started, with the one primary button of Home", async () => {
    await renderSignedIn(newMachine());
    const invite = await screen.findByRole("region", { name: "Set up Spork" });
    await screen.findByRole("region", { name: "Get started" });
    const headings = screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent);
    expect(headings.slice(0, 2)).toEqual(["Set up Spork", "Get started"]);
    expect(within(invite).getByRole("button", { name: "Start setup" })).toHaveAttribute("data-variant", "primary");
    expect(within(invite).getByRole("button", { name: "Not now" })).toHaveAttribute("data-variant", "plain");
    expect(document.querySelectorAll('[data-variant="primary"]')).toHaveLength(1);
  });

  test("a set-up machine shows no invite", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, demo: false };
    daemon.engines = [fakeEngine];
    daemon.models = [fakeModel];
    daemon.modelFolders = { dir: "/models/main", extra_dirs: [] };
    daemon.instances = [];
    await renderSignedIn(daemon);
    const serving = screen.getByRole("region", { name: "Now serving" });
    await waitFor(() => expect(within(serving).getByRole("link", { name: "Open Serve" })).toBeInTheDocument());
    await act(() => settle());
    expect(screen.queryByRole("region", { name: "Set up Spork" })).not.toBeInTheDocument();
  });

  test("demo mode shows the invite, and no Get started", async () => {
    await renderSignedIn(new FakeDaemon());
    expect(await screen.findByRole("region", { name: "Set up Spork" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Get started" })).not.toBeInTheDocument();
  });

  test.each([{ dismissed: true }, { finished: true }])("a setup with %o shows no invite", async (change) => {
    const daemon = new FakeDaemon();
    daemon.setupState = { ...daemon.setupState, ...change };
    await renderSignedIn(daemon);
    await act(() => settle());
    expect(screen.queryByRole("region", { name: "Set up Spork" })).not.toBeInTheDocument();
  });

  test("a failed read of the setup state shows no invite and keeps Get started", async () => {
    const daemon = newMachine();
    daemon.refuseSetupRead = { status: 500, code: "internal_error", message: "Spork could not read the setup state." };
    await renderSignedIn(daemon);
    await screen.findByRole("region", { name: "Get started" });
    await act(() => settle());
    expect(screen.queryByRole("region", { name: "Set up Spork" })).not.toBeInTheDocument();
  });
});
