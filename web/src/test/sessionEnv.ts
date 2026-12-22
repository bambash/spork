// Builds a session for a test: the browser of jsdom, the fake daemon, and a
// storage event that the test fires by hand, as another tab would.

import { browserEnv } from "../api/provider";
import { Session, type SessionEnv } from "../api/session";
import { FAKE_HOST, type FakeDaemon } from "./fakeDaemon";
import { recordingFetch, setFetchHandler } from "./fetchLog";
import { memoryKeyStore } from "./keyStore";

// Node's own setImmediate, taken before any test fakes the timers. The
// project has no types of Node, so the type is written here.
const realSetImmediate = (globalThis as unknown as { setImmediate: (callback: () => void) => unknown }).setImmediate.bind(
  globalThis,
);

type StorageListener = (event: Pick<StorageEvent, "key" | "newValue">) => void;

/** A session under test, with the means to play another tab. */
export interface TestSession {
  readonly session: Session;
  readonly env: SessionEnv;
  /** Fires the storage event that another tab's change would fire here. */
  fireStorage(key: string | null, newValue: string | null): void;
}

/** Returns the parts of the browser for a session under test. */
export function testEnv(daemon: FakeDaemon, overrides: Partial<SessionEnv> = {}) {
  // A fetch of the test stands between the page and the daemon. Every call
  // still goes through the record.
  const { fetch: handler = daemon.fetch, ...rest } = overrides;
  setFetchHandler(handler);
  const listeners = new Set<StorageListener>();
  const env: SessionEnv = {
    ...browserEnv(),
    fetch: recordingFetch,
    onStorage: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    proofHost: FAKE_HOST,
    random: () => 0,
    // The tests run on loopback, which is a secure context, and keep their
    // keys in memory: jsdom has no IndexedDB.
    subtle: (globalThis.crypto as Crypto | undefined)?.subtle,
    keys: memoryKeyStore(),
    secure: true,
    ...rest,
  };
  const fireStorage = (key: string | null, newValue: string | null): void => {
    for (const listener of [...listeners]) {
      listener({ key, newValue });
    }
  };
  return { env, fireStorage };
}

/** Makes a session under test. It is not started. */
export function testSession(daemon: FakeDaemon, overrides: Partial<SessionEnv> = {}): TestSession {
  const { env, fireStorage } = testEnv(daemon, overrides);
  return { session: new Session(env), env, fireStorage };
}

/**
 * Lets the work of the page run: promises, and the crypto of Node, which
 * answers on a turn of its own. It uses the real setImmediate, so it also
 * works under fake timers.
 */
export async function settle(rounds = 20): Promise<void> {
  for (let i = 0; i < rounds; i++) {
    await new Promise<void>((resolve) => realSetImmediate(() => resolve()));
  }
}

/**
 * Lets the work of the page run until the condition holds, or fails after 5
 * seconds of real time. The tests fake setTimeout and Date at most, never
 * performance.now.
 */
export async function settleUntil(condition: () => boolean, limitMs = 5000): Promise<void> {
  const start = performance.now();
  while (!condition()) {
    if (performance.now() - start > limitMs) {
      throw new Error("The condition did not come true.");
    }
    await settle(1);
  }
}
