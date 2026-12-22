import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach, beforeAll } from "vitest";

import { finishTest, recordConsole, recordingFetch } from "./test/fetchLog";
import { resetKeyStore } from "./test/keyStore";

// Every fetch call of the run goes through the record, and so does every
// console call. No test reaches the network.
// A worker can run several test files with one console. The console keeps
// its first methods here, so the wrappers of two files do not nest.
const ORIGINALS = Symbol.for("spork.test.console");
type Wrapped = Console & { [ORIGINALS]?: Partial<Record<string, (...values: unknown[]) => void>> };

beforeAll(() => {
  globalThis.fetch = recordingFetch as typeof fetch;
  const wrapped = console as Wrapped;
  const originals = (wrapped[ORIGINALS] ??= {});
  for (const method of ["log", "info", "warn", "error", "debug"] as const) {
    // The record wraps every method, also the ones that the product may not
    // call: a test must see a leak wherever it goes.
    // eslint-disable-next-line no-console
    const original = (originals[method] ??= console[method].bind(console));
    // eslint-disable-next-line no-console
    console[method] = (...values: unknown[]) => {
      recordConsole(values);
      original(...values);
    };
  }
});

// A test may store a preference, set the theme or change the address. The
// next test starts without them.
afterEach(() => {
  cleanup();
  window.localStorage.clear();
  resetKeyStore();
  document.documentElement.removeAttribute("data-theme");
  document.documentElement.removeAttribute("style");
  window.history.replaceState(null, "", "/");
  // No address and no console call of the test may hold a session token or
  // a login code that a fake daemon gave out.
  const leaks = finishTest();
  if (leaks.length > 0) {
    throw new Error(leaks.join("\n"));
  }
});
