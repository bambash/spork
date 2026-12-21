import { afterEach, describe, expect, test, vi } from "vitest";

import { FakeDaemon } from "../test/fakeDaemon";
import { fetchCalls } from "../test/fetchLog";
import { settle, settleUntil, testSession, type TestSession } from "../test/sessionEnv";
import { pauseBefore } from "./backoff";
import { EventStream, SILENCE_MS } from "./events";
import { SESSION_KEY } from "./session";

let started: { session: TestSession; stream: EventStream }[] = [];

afterEach(() => {
  for (const { session, stream } of started) {
    stream.stop();
    session.session.stop();
  }
  started = [];
  vi.useRealTimers();
});

/** Starts a signed-in session and its stream. */
async function open(daemon: FakeDaemon, overrides: Parameters<typeof testSession>[1] = {}) {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const t = testSession(daemon, overrides);
  const stream = new EventStream(t.session, { random: () => 0 });
  started.push({ session: t, stream });
  const statuses: string[] = [];
  stream.onStatus(() => statuses.push(stream.status()));
  const missed = vi.fn();
  stream.onMissed(missed);
  t.session.start();
  stream.start();
  return { t, stream, statuses, missed };
}

function streamCalls(): number {
  return fetchCalls().filter((call) => call.url === "/api/v1/events").length;
}

function fake(): void {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
}

describe("EventStream", () => {
  test("opens once the session is proved, with the token, and is open at its hello", async () => {
    const daemon = new FakeDaemon();
    const { stream, statuses } = await open(daemon);
    await settleUntil(() => stream.status() === "open");
    expect(statuses).toEqual(["connecting", "open"]);
    expect(streamCalls()).toBe(1);
    const call = fetchCalls().find((c) => c.url === "/api/v1/events");
    expect(call?.headers.get("Authorization")).toMatch(/^Bearer /);
    expect(daemon.openStreams).toBe(1);
  });

  test("gives each event to the listeners of its topic", async () => {
    const daemon = new FakeDaemon();
    const { stream } = await open(daemon);
    const fleet = vi.fn();
    const other = vi.fn();
    stream.subscribe("fleet.instance", fleet);
    stream.subscribe("jobs", other);
    await settleUntil(() => stream.status() === "open");

    daemon.publish("fleet.instance", { id: "a" });
    await settleUntil(() => fleet.mock.calls.length > 0);
    expect(fleet).toHaveBeenCalledWith({ topic: "fleet.instance", time: "2026-01-01T00:00:00Z", data: { id: "a" } });
    expect(other).not.toHaveBeenCalled();
  });

  test("skips an event whose data is not an envelope of its topic", async () => {
    const daemon = new FakeDaemon();
    const { stream } = await open(daemon);
    const listener = vi.fn();
    stream.subscribe("jobs", listener);
    await settleUntil(() => stream.status() === "open");
    daemon.write("event: jobs\ndata: not json\n\n");
    daemon.write(`event: jobs\ndata: ${JSON.stringify({ topic: "other", time: "t", data: 1 })}\n\n`);
    daemon.publish("jobs", 2);
    await settleUntil(() => listener.mock.calls.length > 0);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  test("says that events were missed when the daemon says lagged", async () => {
    const daemon = new FakeDaemon();
    const { stream, missed } = await open(daemon);
    await settleUntil(() => stream.status() === "open");
    expect(missed).not.toHaveBeenCalled();
    daemon.publish("lagged", { dropped: 3 });
    await settleUntil(() => missed.mock.calls.length > 0);
  });

  test("after a break, asks for the proof, comes back after a pause, and says that events were missed", async () => {
    fake();
    const daemon = new FakeDaemon();
    const { t, stream, statuses, missed } = await open(daemon);
    await settleUntil(() => stream.status() === "open");

    daemon.closeStreams();
    await settleUntil(() => stream.status() === "down");
    const pingsBefore = fetchCalls().filter((call) => call.url.startsWith("/api/v1/ping")).length;
    await vi.advanceTimersByTimeAsync(pauseBefore(0, 0));
    await settleUntil(() => stream.status() === "open");

    expect(statuses).toEqual(["connecting", "open", "down", "open"]);
    expect(streamCalls()).toBe(2);
    expect(missed).toHaveBeenCalledTimes(1);
    expect(t.session.getState()).toEqual({ kind: "signedIn", proved: true });
    // The proof was asked for again before the token travelled again.
    const routes = fetchCalls().map((call) => call.url.split("?")[0]);
    expect(routes.lastIndexOf("/api/v1/ping")).toBeLessThan(routes.lastIndexOf("/api/v1/events"));
    expect(fetchCalls().filter((call) => call.url.startsWith("/api/v1/ping")).length).toBe(pingsBefore + 1);
  });

  test("waits longer after each failed attempt, up to 10 seconds", async () => {
    fake();
    const daemon = new FakeDaemon();
    daemon.refuseStream = true;
    const { stream } = await open(daemon);
    await settleUntil(() => streamCalls() === 1 && stream.status() === "down");

    const waits: number[] = [];
    for (let attempt = 1; attempt <= 7; attempt++) {
      let waited = 0;
      while (streamCalls() === attempt) {
        await vi.advanceTimersByTimeAsync(250);
        await settle(5);
        waited += 250;
      }
      waits.push(waited);
    }
    expect(waits).toEqual([500, 1000, 2000, 4000, 8000, 10_000, 10_000]);
  });

  test("takes long silence as a break", async () => {
    fake();
    const daemon = new FakeDaemon();
    const { stream } = await open(daemon);
    await settleUntil(() => stream.status() === "open");

    // A heartbeat keeps the stream open.
    await vi.advanceTimersByTimeAsync(SILENCE_MS - 1000);
    daemon.write(": heartbeat\n\n");
    await settle();
    await vi.advanceTimersByTimeAsync(SILENCE_MS - 1000);
    expect(stream.status()).toBe("open");

    await vi.advanceTimersByTimeAsync(1000);
    await settleUntil(() => stream.status() === "down");
  });

  test("ends with the session: a sign-out closes it", async () => {
    const daemon = new FakeDaemon();
    const { t, stream } = await open(daemon);
    await settleUntil(() => stream.status() === "open");
    await t.session.signOut();
    expect(stream.status()).toBe("off");
    await settleUntil(() => daemon.openStreams === 0);
  });

  test("a pause closes the stream and keeps the session, and a resume proves the daemon, opens again and says that events were missed", async () => {
    const daemon = new FakeDaemon();
    const { t, stream, statuses, missed } = await open(daemon);
    await settleUntil(() => stream.status() === "open");

    stream.pause();
    expect(stream.status()).toBe("off");
    await settleUntil(() => daemon.openStreams === 0);
    expect(t.session.getState()).toEqual({ kind: "signedIn", proved: true });
    expect(missed).not.toHaveBeenCalled();

    const pingsBefore = fetchCalls().filter((call) => call.url.startsWith("/api/v1/ping")).length;
    stream.resume();
    await settleUntil(() => stream.status() === "open");

    expect(statuses).toEqual(["connecting", "open", "off", "connecting", "open"]);
    expect(streamCalls()).toBe(2);
    expect(daemon.openStreams).toBe(1);
    expect(missed).toHaveBeenCalledTimes(1);
    // The proof was asked for again before the token travelled again.
    expect(fetchCalls().filter((call) => call.url.startsWith("/api/v1/ping")).length).toBe(pingsBefore + 1);
    const routes = fetchCalls().map((call) => call.url.split("?")[0]);
    expect(routes.lastIndexOf("/api/v1/ping")).toBeLessThan(routes.lastIndexOf("/api/v1/events"));
  });

  test("stays closed while paused, also when the session is proved again", async () => {
    const daemon = new FakeDaemon();
    const { t, stream } = await open(daemon);
    await settleUntil(() => stream.status() === "open");

    stream.pause();
    stream.pause();
    t.session.lost();
    t.session.retry();
    await settleUntil(() => {
      const state = t.session.getState();
      return state.kind === "signedIn" && state.proved;
    });
    await settle();
    expect(stream.status()).toBe("off");
    expect(streamCalls()).toBe(1);

    stream.resume();
    stream.resume();
    await settleUntil(() => stream.status() === "open");
    expect(streamCalls()).toBe(2);
  });

  test("signs the browser out when the reconnect gets 401", async () => {
    fake();
    const daemon = new FakeDaemon();
    let refuse = false;
    const { t, stream } = await open(daemon, {
      fetch: (input, init) =>
        refuse && input === "/api/v1/events"
          ? Promise.resolve(
              new Response(JSON.stringify({ error: { code: "unauthorized", message: "No.", detail: {} } }), {
                status: 401,
                headers: { "Content-Type": "application/json", "WWW-Authenticate": "Bearer" },
              }),
            )
          : daemon.fetch(input, init),
    });
    await settleUntil(() => stream.status() === "open");

    // The session still proves, but the stream route refuses it: the
    // session ended between the ping and the reconnect.
    refuse = true;
    daemon.closeStreams();
    await settleUntil(() => stream.status() === "down");
    await vi.advanceTimersByTimeAsync(10_000);
    await settleUntil(() => t.session.getState().kind === "signedOut");
    expect(t.session.getState()).toEqual({ kind: "signedOut", reason: "ended" });
    expect(stream.status()).toBe("off");
  });

  test("reads a line longer than 1 MiB as a break", async () => {
    const daemon = new FakeDaemon();
    const { stream } = await open(daemon);
    await settleUntil(() => stream.status() === "open");
    daemon.write(`data: ${"a".repeat(1 << 20)}`);
    await settleUntil(() => stream.status() === "down");
  });
});

describe("pauseBefore", () => {
  test("grows from 0.5 s to 10 s, less up to a quarter of jitter", () => {
    expect([0, 1, 2, 3, 4, 5, 6, 50].map((attempt) => pauseBefore(attempt, 0))).toEqual([
      500, 1000, 2000, 4000, 8000, 10_000, 10_000, 10_000,
    ]);
    expect(pauseBefore(0, 1)).toBe(375);
    expect(pauseBefore(6, 0.5)).toBe(8750);
  });
});
