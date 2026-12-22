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
  fakeUsageHour,
  fakeVitals,
  fakeWarnFinding,
} from "../test/fakeDaemon";
import { settle, settleUntil } from "../test/sessionEnv";
import { formatDate } from "../ui/format";
import { LinuxWords } from "../vitals/LinuxWords";
import { dayStarts } from "./usage/usageDays";
import { Home } from "./Home";

/** Opens About this Spork, as a person does. The section starts closed. */
async function openAbout(): Promise<HTMLElement> {
  await userEvent.setup().click(screen.getByRole("button", { name: "About this Spork" }));
  return screen.getByRole("group", { name: "About this Spork" });
}

/** Opens Machine readings, as a person does. The part starts closed. */
async function openMachine(): Promise<void> {
  await userEvent.setup().click(screen.getByRole("button", { name: "Machine readings" }));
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
          <LinuxWords>
            <Home />
          </LinuxWords>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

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

/** The start of today, as the usage of Home counts it: local midnight, cut to its hour. */
function todayStart(): string {
  return new Date(dayStarts(new Date(), 1)[0] ?? 0).toISOString();
}

describe("Home", () => {
  test("holds its sections, each with an empty state", () => {
    renderHome();
    const serving = screen.getByRole("region", { name: "Now serving" });
    expect(within(serving).getByText("Reading the running model")).toBeInTheDocument();

    expect(screen.getByRole("region", { name: "Today" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Usage" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Connect a tool" })).toBeInTheDocument();

    const grade = screen.getByRole("group", { name: "Health inspection" });
    expect(within(grade).getByText("Not inspected yet")).toBeInTheDocument();
    expect(within(grade).getByRole("link", { name: "Open Doctor" })).toHaveAttribute("href", "/doctor");

    const machine = screen.getByRole("button", { name: "Machine readings" });
    expect(machine).toHaveAttribute("aria-expanded", "false");
  });

  test("invents no number", () => {
    const { container } = renderHome();
    // The only figures are the numbers of the ranges of the usage.
    expect(container.textContent?.match(/\d+/g)).toEqual(["7", "30", "90"]);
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
      "Today",
      "Usage",
      "Connect a tool",
      "Health inspection",
      "About this Spork",
    ]);
    // Only the name of a model is a heading of the third level, and no model is loaded here.
    expect(screen.queryByRole("heading", { level: 3 })).not.toBeInTheDocument();
  });

  test("shows the model name as the one heading of the third level", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", ready_at: new Date().toISOString() })];
    await renderSignedIn(daemon);
    const serving = screen.getByRole("region", { name: "Now serving" });
    await waitFor(() => expect(within(serving).getByRole("heading", { level: 3 })).toHaveTextContent("Demo Chat 1B"));
    expect(screen.getAllByRole("heading", { level: 3 })).toHaveLength(1);
  });

  test("speaks plainly with plain speech", () => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    renderHome();
    expect(screen.getByRole("region", { name: "Loaded models" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Doctor" })).toHaveTextContent("Doctor has not run yet");
    expect(screen.queryByText("Now serving")).not.toBeInTheDocument();
  });

  test("names the memory plate Memory in plain speech, inside Machine readings", async () => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    renderHome();
    await openMachine();
    expect(screen.getByRole("region", { name: "Memory" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "The plate" })).not.toBeInTheDocument();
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
    expect(within(about).getByRole("link", { name: "Open the request log" })).toHaveAttribute("href", "/usage");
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

  test("shows the instance that the fleet serves, with Open Chat and Load another model", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", ready_at: new Date().toISOString() })];
    await renderSignedIn(daemon);
    const serving = screen.getByRole("region", { name: "Now serving" });
    await waitFor(() => expect(within(serving).getByText("Demo Chat 1B")).toBeInTheDocument());
    expect(within(serving).getByText("Ready")).toBeInTheDocument();
    expect(within(serving).getByRole("button", { name: "Open Chat" })).toBeInTheDocument();
    expect(within(serving).getByRole("link", { name: "Load another model" })).toHaveAttribute("href", "/models");
    expect(within(serving).queryByText("Reading the running model")).not.toBeInTheDocument();
  });

  test("shows the empty state when the fleet has no instance", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [];
    await renderSignedIn(daemon);
    await waitFor(() => expect(daemon.historyReads).toBe(1));
    const serving = screen.getByRole("region", { name: "Now serving" });
    expect(await within(serving).findByText("Nothing is loaded.")).toBeInTheDocument();
  });

  test("draws the plate from the last sample", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    await renderSignedIn(daemon);
    await openMachine();
    const plate = screen.getByRole("region", { name: "The plate" });
    await waitFor(() =>
      expect(within(plate).getByRole("group", { name: "GPU memory share" })).toHaveTextContent("12 GB of 64 GB used"),
    );
    expect(within(plate).getByRole("group", { name: "Windows RAM" })).toHaveTextContent("12 GB of 32 GB used");
    const commit = within(plate).getByRole("meter", { name: "Commit charge" });
    expect(commit.getAttribute("aria-valuetext")?.replaceAll("\u00a0", " ")).toBe("18 GB of 40 GB");
  });

  test("on Linux, the bars say GPU memory and RAM, and no commit bar shows without a limit", async () => {
    const daemon = new FakeDaemon();
    const linux = { ...fakeVitals().memory, system: "linux", commit_charge_bytes: null, commit_limit_bytes: null };
    daemon.vitals = [fakeVitals({ memory: linux })];
    await renderSignedIn(daemon);
    await openMachine();
    const plate = screen.getByRole("region", { name: "The plate" });
    await waitFor(() =>
      expect(within(plate).getByRole("group", { name: "RAM" })).toHaveTextContent("12 GB of 32 GB used"),
    );
    expect(within(plate).getByRole("group", { name: "GPU memory" })).toHaveTextContent("12 GB of 64 GB used");
    expect(within(plate).queryByText("Commit charge")).not.toBeInTheDocument();
    expect(within(plate).getByText("One bar for each limit: the GPU memory and the RAM.")).toBeInTheDocument();
  });

  test("on Linux with a commit limit, the commit bar shows its values", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: { ...fakeVitals().memory, system: "linux" } })];
    await renderSignedIn(daemon);
    await openMachine();
    const plate = screen.getByRole("region", { name: "The plate" });
    const commit = await within(plate).findByRole("meter", { name: "Commit charge" });
    expect(commit.getAttribute("aria-valuetext")?.replaceAll("\u00a0", " ")).toBe("18 GB of 40 GB");
  });

  test("on Windows, the commit bar shows without a value when the limit is missing", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: { ...fakeVitals().memory, commit_charge_bytes: null, commit_limit_bytes: null } })];
    await renderSignedIn(daemon);
    await openMachine();
    const plate = screen.getByRole("region", { name: "The plate" });
    await waitFor(() =>
      expect(within(plate).getByRole("group", { name: "Windows RAM" })).toHaveTextContent("12 GB of 32 GB used"),
    );
    expect(within(plate).getByText("Commit charge")).toBeInTheDocument();
    expect(within(plate).getByText("No reading yet", { selector: "span" })).toBeInTheDocument();
  });

  test("says that a bar without GPU data has no reading, and never shows zero", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ gpu: { ...fakeVitals().gpu, memory_used_bytes: null } })];
    await renderSignedIn(daemon);
    await openMachine();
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
    await openMachine();
    await waitFor(() => expect(vitalsValue("CPU use")).toBe("22%"));
    daemon.addVitals(fakeVitals({ at: "2026-01-01T00:10:02Z", cpu_use_percent: 64 }));
    await waitFor(() => expect(vitalsValue("CPU use")).toBe("64%"));
    expect(daemon.historyReads).toBe(1);
  });

  test("stops while hidden and reads the history again when shown", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    await renderSignedIn(daemon);
    await openMachine();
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

  test.each([
    { name: "none", report: fakeCleanReport(), text: "No finding needs a look." },
    { name: "one", report: fakeDoctorReport(), text: "1 finding needs a look." },
    {
      name: "more",
      report: fakeDoctorReport({
        groups: [{ id: "system", title: "This machine", findings: [fakeWarnFinding, fakeWarnFinding] }],
      }),
      text: "2 findings need a look.",
    },
  ])("counts the findings that need a look, with a link to Doctor: $name", async ({ report, text }) => {
    const daemon = new FakeDaemon();
    daemon.doctorReport = report;
    await renderSignedIn(daemon);
    const grade = screen.getByRole("group", { name: "Health inspection" });
    expect(await within(grade).findByText(text)).toBeInTheDocument();
    expect(within(grade).getByRole("link", { name: "Open Doctor" })).toHaveAttribute("href", "/doctor");
  });

  test("keeps the grade card empty when the doctor is not available", async () => {
    const daemon = new FakeDaemon();
    daemon.doctor = "off";
    await renderSignedIn(daemon);
    await waitFor(() => expect(daemon.doctorReads).toBe(1));
    await act(() => settle());
    const grade = screen.getByRole("group", { name: "Health inspection" });
    expect(within(grade).getByText("Not inspected yet")).toBeInTheDocument();
    expect(within(grade).queryByText(/need a look/)).not.toBeInTheDocument();
  });

  test("shows the numbers of today from the usage history", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    daemon.usageHours = [fakeUsageHour({ hour: todayStart(), requests: 3, output_tokens: 77 })];
    await renderSignedIn(daemon);
    const today = screen.getByRole("region", { name: "Today" });
    await waitFor(() => expect(within(today).getByText("77")).toBeInTheDocument());
    expect(within(today).getByText("3")).toBeInTheDocument();
  });

  test("shows Get started first on a new machine, with Install an engine next", async () => {
    await renderSignedIn(newMachine());
    const steps = await screen.findByRole("region", { name: "Get started" });
    expect(within(steps).getByRole("group", { name: "Install an engine: Next" })).toBeInTheDocument();
    expect(within(steps).getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/models/engines");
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
    expect(await within(serving).findByRole("button", { name: "Open Models" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Get started" })).not.toBeInTheDocument();
  });

  test("shows no checklist before the reads answer, so no step flashes", () => {
    renderHome();
    expect(screen.queryByRole("region", { name: "Get started" })).not.toBeInTheDocument();
    expect(screen.queryByText("Install an engine: Next")).not.toBeInTheDocument();
  });

  test("gives the Now serving part no link while the checklist shows", async () => {
    await renderSignedIn(newMachine());
    const steps = await screen.findByRole("region", { name: "Get started" });
    expect(steps).toBeInTheDocument();
    const serving = screen.getByRole("region", { name: "Now serving" });
    expect(within(serving).getByText("Nothing is loaded.")).toBeInTheDocument();
    expect(within(serving).queryByRole("link")).not.toBeInTheDocument();
    expect(within(serving).queryByRole("button")).not.toBeInTheDocument();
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
    await waitFor(() => expect(within(serving).getByText("Nothing is loaded.")).toBeInTheDocument());
    await act(() => settle());
    expect(screen.queryByRole("region", { name: "Get started" })).not.toBeInTheDocument();
    expect(screen.queryByText("Spork could not read the state of this machine. Reload to try again.")).not.toBeInTheDocument();
  });

  test("still shows step 1 as next when the integrations fail on a new machine", async () => {
    const daemon = newMachine();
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

  test("a new machine shows no numbers, no usage and no address", async () => {
    await renderSignedIn(newMachine());
    await screen.findByRole("region", { name: "Get started" });
    expect(screen.queryByRole("region", { name: "Today" })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Usage" })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Connect a tool" })).not.toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Health inspection" })).toBeInTheDocument();
  });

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

  test("a set-up machine with no loaded model has one primary button, Open Models", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, demo: false };
    daemon.setupState = { ...daemon.setupState, finished: true };
    daemon.engines = [fakeEngine];
    daemon.models = [fakeModel];
    daemon.modelFolders = { dir: "/models/main", extra_dirs: [] };
    daemon.instances = [];
    await renderSignedIn(daemon);
    const serving = screen.getByRole("region", { name: "Now serving" });
    expect(await within(serving).findByRole("button", { name: "Open Models" })).toHaveAttribute("data-variant", "primary");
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
    await waitFor(() => expect(within(serving).getByRole("button", { name: "Open Models" })).toBeInTheDocument());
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
