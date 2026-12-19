// The record of every fetch call and every console call of a test run.
//
// test-setup.ts puts recordingFetch in the place of the browser's fetch for
// the whole run. A test gives it a handler, such as a fake daemon. Without a
// handler a call fails, so no test reaches the network.
//
// A fake daemon marks each token and login code that it gives out as a
// secret. After each test, test-setup.ts checks that no recorded address and
// no console call holds one.

import type { Fetch } from "../api/client";

/** One recorded fetch call. */
export interface FetchCall {
  readonly url: string;
  readonly method: string;
  readonly headers: Headers;
  readonly body: string | undefined;
}

/** The state of the record for one test. */
interface Log {
  handler: Fetch | null;
  calls: FetchCall[];
  consoleLines: string[];
  secrets: Set<string>;
}

const log: Log = { handler: null, calls: [], consoleLines: [], secrets: new Set() };

/** Sends every following fetch call of this test to the handler. */
export function setFetchHandler(handler: Fetch | null): void {
  log.handler = handler;
}

/** Returns the fetch calls of this test so far. */
export function fetchCalls(): readonly FetchCall[] {
  return log.calls;
}

/** Names a text that must not appear in an address or in the console. */
export function markSecret(secret: string): void {
  log.secrets.add(secret);
}

/** Returns the secrets of this test. */
export function secrets(): readonly string[] {
  return [...log.secrets];
}

/** Returns the console calls of this test, as text. */
export function consoleLines(): readonly string[] {
  return log.consoleLines;
}

/** The fetch of the test run. */
export const recordingFetch: Fetch = (input, init) => {
  const headers = new Headers(init.headers);
  const body = typeof init.body === "string" ? init.body : undefined;
  log.calls.push({ url: String(input), method: init.method ?? "GET", headers, body });
  if (!log.handler) {
    return Promise.reject(new TypeError("A test called fetch without a handler."));
  }
  return log.handler(String(input), init);
};

/** Turns a value given to the console into text, deep enough to find a secret in it. */
export function consoleText(values: readonly unknown[]): string {
  return values
    .map((value) => {
      if (value instanceof Error) {
        return `${value.name}: ${value.message}\n${value.stack ?? ""}`;
      }
      if (typeof value === "string") {
        return value;
      }
      try {
        return JSON.stringify(value);
      } catch {
        return String(value);
      }
    })
    .join(" ");
}

/** Records one console call. */
export function recordConsole(values: readonly unknown[]): void {
  log.consoleLines.push(consoleText(values));
}

/**
 * Returns what leaked in this test: each recorded address, Authorization
 * header aside, and each console line that holds a secret. Then it clears
 * the record for the next test.
 */
export function finishTest(): string[] {
  const leaks: string[] = [];
  for (const secret of log.secrets) {
    for (const call of log.calls) {
      if (call.url.includes(secret)) {
        leaks.push(`the address of a fetch call holds a secret: ${call.method}`);
      }
    }
    for (const line of log.consoleLines) {
      if (line.includes(secret)) {
        leaks.push("a console call holds a secret");
      }
    }
  }
  log.handler = null;
  log.calls = [];
  log.consoleLines = [];
  log.secrets = new Set();
  return leaks;
}
