import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeUsageHour } from "../../test/fakeDaemon";
import { settle } from "../../test/sessionEnv";
import type { UseQueryResult } from "@tanstack/react-query";

import { useUsageToday, type TodayUsage } from "./usageDays";
import { dayStarts } from "./usageDays";
import { UsageHistory } from "./UsageHistory";

const HOUR_MS = 3_600_000;

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.useRealTimers();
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

/** The start of today, as the page computes it: local midnight, cut to its hour. */
function todayStartMs(): number {
  return dayStarts(new Date(), 1)[0] ?? 0;
}

/**
 * The reads of the history route, split by their end. The end of a past read
 * is the start of today, a whole UTC hour. The end of a read of today is now.
 */
function reads(daemon: FakeDaemon): { past: number; today: number } {
  let past = 0;
  let today = 0;
  for (const query of daemon.usageHistoryQueries) {
    const to = Date.parse(query.get("to") ?? "");
    if (to % HOUR_MS === 0) {
      past += 1;
    } else {
      today += 1;
    }
  }
  return { past, today };
}

/**
 * Signs in to a fake daemon, then renders the usage of Home, as Home reads it.
 * The sign-in runs on real timers: the event stream takes fake time as a gap
 * in its events, and a gap reads every query again.
 */
async function renderUsage(daemon: FakeDaemon, timers: "real" | "fake" = "real") {
  current = await signedInApi(daemon);
  if (timers === "fake") {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  }
  function Harness() {
    const today = useUsageToday();
    return <UsageHistory today={today} />;
  }
  const { hook } = memoryLocation({ path: "/" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Harness />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

describe("UsageHistory", () => {
  test("reads the past once and today on the timer", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    daemon.usageHours = [fakeUsageHour({ hour: new Date(todayStartMs() - HOUR_MS).toISOString() })];
    await renderUsage(daemon, "fake");
    await waitFor(() => expect(reads(daemon)).toEqual({ past: 1, today: 1 }));

    // Each tick is a read of today. The reads of the past do not come back.
    for (const step of [30_000, 30_000, 5_000]) {
      await act(async () => {
        vi.advanceTimersByTime(step);
        await settle();
      });
    }
    expect(reads(daemon)).toEqual({ past: 1, today: 3 });
  });

  test("reads nothing while the tab is hidden, and reads today again when it shows", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    await renderUsage(daemon, "fake");
    await waitFor(() => expect(reads(daemon)).toEqual({ past: 1, today: 1 }));

    act(() => setHidden(true));
    await act(async () => {
      vi.advanceTimersByTime(120_000);
      await settle();
    });
    expect(reads(daemon)).toEqual({ past: 1, today: 1 });

    // Showing the tab resumes the event stream, which refetches the queries once.
    // The session proves itself first, and that takes real Web Crypto calls,
    // so the test waits for the read instead of a fixed number of turns.
    act(() => setHidden(false));
    await waitFor(() => expect(reads(daemon)).toEqual({ past: 1, today: 2 }));
    // Once it has read, it reads no more.
    await act(async () => {
      await settle();
    });
    expect(reads(daemon)).toEqual({ past: 1, today: 2 });
  });

  test("reads today again when the page opens again, not after the next poll", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    daemon.usageHours = [fakeUsageHour({ hour: new Date(todayStartMs()).toISOString() })];
    const view = await renderUsage(daemon, "fake");
    await waitFor(() => expect(reads(daemon)).toEqual({ past: 1, today: 1 }));

    // Leaving Home and coming back shows the numbers of now, before the 30-second poll.
    view.unmount();
    const { hook } = memoryLocation({ path: "/" });
    function Harness() {
      return <UsageHistory today={useUsageToday()} />;
    }
    render(
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={current?.api ?? (() => { throw new Error("no api"); })()}>
            <Harness />
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    await waitFor(() => expect(reads(daemon).today).toBe(2));
    expect(reads(daemon).past).toBe(1);
  });

  test("counts no hour twice", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    daemon.usageHours = [
      fakeUsageHour({ hour: new Date(todayStartMs() - HOUR_MS).toISOString(), requests: 4, output_tokens: 100 }),
      fakeUsageHour({ hour: new Date(todayStartMs()).toISOString(), requests: 6, output_tokens: 50 }),
    ];
    await renderUsage(daemon);
    expect(await screen.findByRole("cell", { name: "150" })).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "10" })).toBeInTheDocument();
    expect(screen.queryByRole("cell", { name: "200" })).not.toBeInTheDocument();
  });

  test("changes the range: 90 days sends a span of 89 days up to today", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    daemon.usageHours = [fakeUsageHour({ hour: new Date(todayStartMs()).toISOString() })];
    await renderUsage(daemon);
    await waitFor(() => expect(screen.getAllByRole("cell", { name: "120" }).length).toBeGreaterThan(0));
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "90 days" }));
    const span = dayStarts(new Date(todayStartMs() + 12 * HOUR_MS), 90)[0] ?? 0;
    await waitFor(() => {
      const last = daemon.usageHistoryQueries[daemon.usageHistoryQueries.length - 1];
      expect(last?.get("from")).toBe(new Date(span).toISOString());
      expect(last?.get("to")).toBe(new Date(todayStartMs()).toISOString());
    });
  });

  test("links to the request log", async () => {
    const daemon = new FakeDaemon();
    await renderUsage(daemon);
    const link = await screen.findByRole("link", { name: "Open the request log" });
    expect(link).toHaveAttribute("href", "/usage");
  });

  test("keeps the control when the range is empty", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHours = [];
    await renderUsage(daemon);
    const group = await screen.findByRole("group", { name: "Range" });
    expect(within(group).getByRole("radio", { name: "7 days" })).toBeChecked();
    expect(await screen.findByText("No requests yet")).toBeInTheDocument();
  });
});

const DAY_MS = 24 * HOUR_MS;

/**
 * Renders the usage with a day that can be moved back: the shift stands for
 * a day change, so the read of the past starts a day earlier.
 */
async function renderMovable(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/" });
  function Harness({ shift }: { readonly shift: number }) {
    const today = useUsageToday();
    const data = today.data && shift > 0 ? { ...today.data, from: today.data.from - shift * DAY_MS } : today.data;
    return <UsageHistory today={{ ...today, data } as UseQueryResult<TodayUsage>} />;
  }
  const tree = (shift: number) => (
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current?.api ?? (() => { throw new Error("no api"); })()}>
          <Harness shift={shift} />
        </ApiProvider>
      </PrefsProvider>
    </Router>
  );
  const view = render(tree(0));
  return { ...view, move: (shift: number) => view.rerender(tree(shift)) };
}

/** Holds the reads of the usage history until the returned release is called. */
function hold(daemon: FakeDaemon): () => void {
  let release: () => void = () => undefined;
  daemon.usageHold = new Promise<void>((resolve) => {
    release = resolve;
  });
  return () => {
    daemon.usageHold = null;
    release();
  };
}

describe("UsageHistory while another range is read", () => {
  test("shows no bar, no row and no model of another range until the answer arrives", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    daemon.usageHours = [
      fakeUsageHour({ hour: new Date(todayStartMs() - HOUR_MS).toISOString(), output_tokens: 100 }),
      fakeUsageHour({ hour: new Date(todayStartMs()).toISOString(), output_tokens: 50 }),
    ];
    await renderUsage(daemon);
    await screen.findByRole("cell", { name: "150" });
    const release = hold(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "90 days" }));
    expect(screen.getByRole("radio", { name: "90 days" })).toBeEnabled();
    expect(screen.getByText("Reading the usage")).toBeInTheDocument();
    expect(screen.queryByRole("table", { name: "Output tokens for each day" })).not.toBeInTheDocument();
    expect(screen.queryByRole("cell", { name: "150" })).not.toBeInTheDocument();
    release();
    const table = await screen.findByRole("table", { name: "Output tokens for each day" });
    expect(within(table).getAllByRole("row").slice(1)).toHaveLength(90);
    expect(screen.getByRole("cell", { name: "150" })).toBeInTheDocument();
  });

  test("shows no number of the old day when the day changes, until the new past arrives", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    daemon.usageHours = [
      fakeUsageHour({ hour: new Date(todayStartMs() - HOUR_MS).toISOString(), output_tokens: 100 }),
      fakeUsageHour({ hour: new Date(todayStartMs()).toISOString(), output_tokens: 7 }),
    ];
    const view = await renderMovable(daemon);
    await waitFor(() => expect(screen.getAllByRole("cell", { name: "100" }).length).toBeGreaterThan(0));
    const release = hold(daemon);
    act(() => view.move(1));
    expect(screen.getByText("Reading the usage")).toBeInTheDocument();
    expect(screen.queryByRole("table", { name: "Output tokens for each day" })).not.toBeInTheDocument();
    expect(screen.queryAllByRole("cell", { name: "100" })).toHaveLength(0);
    release();
    await screen.findByRole("table", { name: "Output tokens for each day" });
  });

  test("gives the usage table one scroll box, the table's own", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    daemon.usageHours = [fakeUsageHour({ hour: new Date(todayStartMs()).toISOString() })];
    await renderUsage(daemon);
    const table = await screen.findByRole("table", { name: "Tokens by model in the chosen range" }).catch(() => null);
    const modelTable = table ?? screen.getByText("Model", { selector: "th" }).closest("table") as HTMLElement;
    const box = modelTable.parentElement as HTMLElement;
    expect(box.className).toMatch(/scroll/);
    expect(box.parentElement?.className ?? "").not.toMatch(/scroll/);
  });

  test("shows the reply speed of each model in the table, and a dash with no streamed reply", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHoursInSpan = true;
    daemon.usageHours = [
      fakeUsageHour({ hour: new Date(todayStartMs()).toISOString(), model: "fast", decode_requests: 1, decode_tokens: 90, decode_seconds: 3 }),
      fakeUsageHour({ hour: new Date(todayStartMs()).toISOString(), model: "plain", decode_requests: 0, decode_tokens: 0, decode_seconds: 0 }),
    ];
    await renderUsage(daemon);
    const table = (await screen.findByText("Model", { selector: "th" })).closest("table") as HTMLElement;
    const row = (name: string) => within(table).getByRole("row", { name: new RegExp(`^${name}\\b`) });
    expect(within(row("fast")).getByRole("cell", { name: /^30\s+tok\/s$/ })).toBeInTheDocument();
    expect(within(row("plain")).getByRole("cell", { name: "None" })).toBeInTheDocument();
  });

});
