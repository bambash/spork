import { render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider, type Api } from "../api/provider";
import { PrefsProvider } from "../app/prefs";
import { signedInApi, testApi, type TestApi } from "../test/api";
import { FakeDaemon, fakeVitals } from "../test/fakeDaemon";
import { settle } from "../test/sessionEnv";
import { LinuxWords } from "../vitals/LinuxWords";
import { ClockContext, useVitals, type Clock } from "../vitals/vitalsData";
import { Machine, type MachineProps } from "./Machine";

// The text with the no-break spaces of the units read as spaces.
function plain(text: string | null | undefined): string {
  return (text ?? "").replaceAll("\u00a0", " ");
}

// The text that a person sees in the group: each leaf of the markup, with a
// space between two leaves. The text of the markup alone runs them together.
function shown(link: HTMLElement): string {
  const leaves = [...link.querySelectorAll("span")].filter(
    (span) => span.children.length === 0 && !span.closest("[aria-hidden='true']"),
  );
  return plain(leaves.map((span) => span.textContent).join(" "));
}

// A clock of the browser that the test moves by hand.
function fakeClock(start = 10_000): { clock: Clock; advance: (ms: number) => void } {
  let time = start;
  return {
    clock: { now: () => time },
    advance: (ms) => {
      time += ms;
    },
  };
}

const SAMPLE_START = Date.parse("2026-01-01T00:10:00Z");

// The time of the nth sample, two seconds apart, in the daemon's clock.
function sampleAt(index: number): string {
  return new Date(SAMPLE_START + index * 2_000).toISOString();
}

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.useRealTimers();
});

function renderMachine(api: Api, clock: Clock, props: MachineProps = {}) {
  const { hook } = memoryLocation({ path: "/" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={api}>
          <LinuxWords>
            <ClockContext.Provider value={clock}>
              <Machine {...props} />
            </ClockContext.Provider>
          </LinuxWords>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/** Renders the group signed in to a fake daemon, and returns its link. */
async function renderSignedIn(daemon: FakeDaemon, clock: Clock, props: MachineProps = {}) {
  current = await signedInApi(daemon);
  renderMachine(current.api, clock, props);
  return screen.getByRole("link", { name: /^Machine/ });
}

describe("Machine", () => {
  test("shows the three readings from the newest sample, as one link to Home", async () => {
    const { clock } = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0) })];
    const link = await renderSignedIn(daemon, clock);
    await waitFor(() => expect(shown(link)).toContain("GPU use 37%"));

    expect(link).toHaveAttribute("href", "/");
    expect(plain(link.getAttribute("aria-label"))).toBe(
      "Machine: GPU memory 12 GB of 64 GB, Windows RAM 12 GB of 32 GB, GPU use 37%. Open Home.",
    );
    expect(shown(link)).toBe("GPU memory 12 GB of 64 GB Windows RAM 12 GB of 32 GB GPU use 37%");
  });

  test("says RAM, not Windows RAM, on a Linux daemon", async () => {
    const { clock } = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0), memory: { ...fakeVitals().memory, system: "linux" } })];
    const link = await renderSignedIn(daemon, clock);
    await waitFor(() => expect(shown(link)).toContain("GPU use 37%"));
    expect(plain(link.getAttribute("aria-label"))).toBe(
      "Machine: GPU memory 12 GB of 64 GB, RAM 12 GB of 32 GB, GPU use 37%. Open Home.",
    );
    expect(shown(link)).toBe("GPU memory 12 GB of 64 GB RAM 12 GB of 32 GB GPU use 37%");
  });

  test("lists the readings in the order of their priority, so GPU use gives way first", async () => {
    const { clock } = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0) })];
    const link = await renderSignedIn(daemon, clock);
    await waitFor(() => expect(shown(link)).toContain("GPU use 37%"));
    const order = [...link.querySelectorAll("[data-reading]")].map((node) => node.getAttribute("data-reading"));
    expect(order).toEqual(["memory", "ram", "gpu"]);
    // The focus word is for the eye: the name of the link holds the readings.
    expect(link.querySelector("[aria-hidden='true']")).toHaveTextContent("Machine");
  });

  test("has no live region, so the changes of each period are not read out", async () => {
    const { clock } = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0) })];
    const link = await renderSignedIn(daemon, clock);
    await waitFor(() => expect(shown(link)).toContain("37%"));
    expect(link.closest("[aria-live]")).toBeNull();
    expect(link.querySelector("[aria-live]")).toBeNull();
  });

  test("updates from the event stream, without a read of the history", async () => {
    const timer = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0) })];
    const link = await renderSignedIn(daemon, timer.clock);
    await waitFor(() => expect(shown(link)).toContain("GPU use 37%"));

    timer.advance(2_000);
    daemon.addVitals(fakeVitals({ at: sampleAt(1), gpu: { ...fakeVitals().gpu, utilization_percent: 64 } }));
    await waitFor(() => expect(shown(link)).toContain("GPU use 64%"));
    expect(daemon.historyReads).toBe(1);
  });

  test("shows no reading, and no zero, before any sample", async () => {
    const { clock } = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [];
    const link = await renderSignedIn(daemon, clock);
    await waitFor(() => expect(daemon.historyReads).toBe(1));
    await settle();

    expect(shown(link)).toBe("No reading");
    expect(link).toHaveAttribute("aria-label", "Machine: no reading. Open Home.");
    expect(link.textContent).not.toMatch(/\d/);
  });

  test("shows no reading once no newer sample has arrived for longer than the gap", async () => {
    const timer = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0) })];
    const link = await renderSignedIn(daemon, timer.clock);
    await waitFor(() => expect(shown(link)).toContain("GPU use 37%"));

    timer.advance(7_000);
    await waitFor(() => expect(link).toHaveAttribute("aria-label", "Machine: no reading. Open Home."), {
      timeout: 4000,
    });
    expect(shown(link)).toBe("No reading");
  });

  // The browser's clock and the daemon's clock differ. The age of a reading is
  // read on the browser's clock only, so a skew of either direction changes
  // nothing: the readings show while samples arrive, and "No reading" shows
  // once they stop.
  test.each([
    ["ahead by one minute", 60_000],
    ["behind by one minute", -60_000],
  ])("keeps the readings while samples arrive, with the browser's date %s", async (_label, skew) => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date(SAMPLE_START + skew));
    const timer = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0) })];
    const link = await renderSignedIn(daemon, timer.clock);
    await waitFor(() => expect(shown(link)).toContain("GPU use 37%"));

    for (let index = 1; index <= 3; index += 1) {
      timer.advance(2_000);
      daemon.addVitals(
        fakeVitals({ at: sampleAt(index), gpu: { ...fakeVitals().gpu, utilization_percent: 37 + index } }),
      );
      await waitFor(() => expect(shown(link)).toContain(`GPU use ${37 + index}%`));
      expect(link.textContent).not.toContain("No reading");
    }

    timer.advance(7_000);
    await waitFor(() => expect(link).toHaveAttribute("aria-label", "Machine: no reading. Open Home."), {
      timeout: 4000,
    });
  });

  test("shows a dash for a reading without a value, and the others as values", async () => {
    const { clock } = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0), gpu: { ...fakeVitals().gpu, memory_used_bytes: null } })];
    const link = await renderSignedIn(daemon, clock);
    await waitFor(() => expect(shown(link)).toContain("Windows RAM"));

    expect(plain(link.getAttribute("aria-label"))).toBe(
      "Machine: GPU memory no reading, Windows RAM 12 GB of 32 GB, GPU use 37%. Open Home.",
    );
    expect(within(link).getByText("GPU memory").nextElementSibling).toHaveTextContent("—");
    expect(link.textContent).not.toMatch(/MB|0 GB/);
  });

  test("lays the readings out one under another in the drawer, with the same name", async () => {
    const { clock } = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0) })];
    const link = await renderSignedIn(daemon, clock, { layout: "stack" });
    await waitFor(() => expect(shown(link)).toContain("GPU use 37%"));
    expect(plain(link.getAttribute("aria-label"))).toContain("Windows RAM 12 GB of 32 GB");
    expect(link.querySelectorAll("[data-reading]")).toHaveLength(3);
  });

  test("signed out, reads no vitals", async () => {
    current = testApi();
    renderMachine(current.api, fakeClock().clock);
    await settle();
    expect(current.daemon.historyReads).toBe(0);
    expect(shown(screen.getByRole("link", { name: /^Machine/ }))).toBe("No reading");
  });

  test("reads the history once when another part of the page reads it too", async () => {
    const { clock } = fakeClock();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: sampleAt(0) })];
    function Reader() {
      useVitals();
      return null;
    }
    current = await signedInApi(daemon);
    const { hook } = memoryLocation({ path: "/" });
    render(
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={current.api}>
            <ClockContext.Provider value={clock}>
              <Reader />
              <Machine />
            </ClockContext.Provider>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    await waitFor(() => expect(screen.getByRole("link", { name: /^Machine/ }).textContent).toContain("37%"));
    await settle();
    expect(daemon.historyReads).toBe(1);
  });
});
