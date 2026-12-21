import { render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider, type Api } from "../api/provider";
import { PrefsProvider } from "../app/prefs";
import { signedInApi, testApi, type TestApi } from "../test/api";
import { FakeDaemon, fakeVitals } from "../test/fakeDaemon";
import { settle } from "../test/sessionEnv";
import { useVitals } from "../vitals/vitalsData";
import { Machine } from "./Machine";

// The name of a link with the no-break spaces of the units read as spaces.
function plain(text: string | null | undefined): string {
  return (text ?? "").replaceAll("\u00a0", " ");
}

// The text that a person sees in the group: each leaf of the markup, with a
// space between two leaves. The text of the markup alone runs them together.
function shown(link: HTMLElement): string {
  const leaves = [...link.querySelectorAll("span")].filter((span) => span.children.length === 0);
  return plain(leaves.map((span) => span.textContent).join(" "));
}

const GPU_MEMORY_LABEL = "GPU memory";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.useRealTimers();
});

// Sets the clock that the page reads. Only the date is faked, so the timers
// and the waits of the tests run as usual.
function clockAt(iso: string): void {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(iso));
}

function renderMachine(api: Api, props: { readonly narrow?: boolean } = {}) {
  const { hook } = memoryLocation({ path: "/" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={api}>
          <Machine {...props} />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/** Renders the header group signed in to a fake daemon, and returns its link. */
async function renderSignedIn(daemon: FakeDaemon, props: { readonly narrow?: boolean } = {}) {
  current = await signedInApi(daemon);
  renderMachine(current.api, props);
  return screen.getByRole("link", { name: /^Machine/ });
}

const FRESH = "2026-01-01T00:10:01Z";

describe("Machine", () => {
  test("shows the three readings from the newest sample, as one link to Home", async () => {
    clockAt(FRESH);
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    const link = await renderSignedIn(daemon);
    await waitFor(() => expect(plain(link.getAttribute("aria-label"))).toContain("GPU use 37%"));

    expect(link).toHaveAttribute("href", "/");
    expect(plain(link.getAttribute("aria-label"))).toBe(
      "Machine: GPU memory 12 GB of 64 GB, Windows RAM 12 GB of 32 GB, GPU use 37%. Open Home.",
    );
    expect(shown(link)).toBe("GPU memory 12 GB of 64 GB Windows RAM 12 GB of 32 GB GPU use 37%");
  });

  test("has no live region, so the changes of each period are not read out", async () => {
    clockAt(FRESH);
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    const link = await renderSignedIn(daemon);
    await waitFor(() => expect(shown(link)).toContain("37%"));
    expect(link.closest("[aria-live]")).toBeNull();
    expect(link.querySelector("[aria-live]")).toBeNull();
  });

  test("updates from the event stream, without a read of the history", async () => {
    clockAt("2026-01-01T00:10:03Z");
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    const link = await renderSignedIn(daemon);
    await waitFor(() => expect(shown(link)).toContain("GPU use 37%"));

    daemon.addVitals(fakeVitals({ at: "2026-01-01T00:10:02Z", gpu: { ...fakeVitals().gpu, utilization_percent: 64 } }));
    await waitFor(() => expect(shown(link)).toContain("GPU use 64%"));
    expect(daemon.historyReads).toBe(1);
  });

  test("shows no reading, and no zero, before any sample", async () => {
    clockAt(FRESH);
    const daemon = new FakeDaemon();
    daemon.vitals = [];
    const link = await renderSignedIn(daemon);
    await waitFor(() => expect(daemon.historyReads).toBe(1));
    await settle();

    expect(link.textContent).toBe("No reading");
    expect(link).toHaveAttribute("aria-label", "Machine: no reading. Open Home.");
    expect(link.textContent).not.toMatch(/\d/);
  });

  test("shows no reading once the newest sample is older than the gap", async () => {
    clockAt("2026-01-01T00:10:07Z");
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    const link = await renderSignedIn(daemon);
    await waitFor(() => expect(link).toHaveAttribute("aria-label", "Machine: no reading. Open Home."));
    expect(link.textContent).toBe("No reading");
  });

  test("turns to no reading while shown, when the clock moves past the gap", async () => {
    clockAt(FRESH);
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    const link = await renderSignedIn(daemon);
    await waitFor(() => expect(shown(link)).toContain("GPU use 37%"));

    vi.setSystemTime(new Date("2026-01-01T00:10:09Z"));
    await waitFor(() => expect(link).toHaveAttribute("aria-label", "Machine: no reading. Open Home."), {
      timeout: 4000,
    });
  });

  test("shows a dash for a reading without a value, and the others as values", async () => {
    clockAt(FRESH);
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ gpu: { ...fakeVitals().gpu, memory_used_bytes: null } })];
    const link = await renderSignedIn(daemon);
    await waitFor(() => expect(shown(link)).toContain("Windows RAM"));

    expect(plain(link.getAttribute("aria-label"))).toBe(
      "Machine: GPU memory no reading, Windows RAM 12 GB of 32 GB, GPU use 37%. Open Home.",
    );
    expect(within(link).getByText(GPU_MEMORY_LABEL).nextElementSibling).toHaveTextContent("—");
    expect(link.textContent).not.toMatch(/MB|0 GB/);
  });

  test("shows only the GPU memory in a narrow window, and keeps every reading in the name", async () => {
    clockAt(FRESH);
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    const link = await renderSignedIn(daemon, { narrow: true });
    await waitFor(() => expect(shown(link)).toContain("12 GB of 64 GB"));

    expect(shown(link)).toBe("GPU 12 GB of 64 GB");
    expect(plain(link.getAttribute("aria-label"))).toContain("Windows RAM 12 GB of 32 GB");
    expect(plain(link.getAttribute("aria-label"))).toContain("GPU use 37%");
  });

  test("signed out, reads no vitals", async () => {
    current = testApi();
    renderMachine(current.api);
    await settle();
    expect(current.daemon.historyReads).toBe(0);
    expect(screen.getByRole("link", { name: /^Machine/ }).textContent).toBe("No reading");
  });

  test("reads the history once when another part of the page reads it too", async () => {
    clockAt(FRESH);
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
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
            <Reader />
            <Machine />
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    await waitFor(() => expect(screen.getByRole("link", { name: /^Machine/ }).textContent).toContain("37%"));
    await settle();
    expect(daemon.historyReads).toBe(1);
  });
});
