// The API of the workbench for a test of a page or of the app: a session that
// talks to a fake daemon, through the record of fetch calls.

import { createApi, type Api } from "../api/provider";
import { SESSION_KEY, type SessionEnv } from "../api/session";
import { FakeDaemon } from "./fakeDaemon";
import { settleUntil, testEnv } from "./sessionEnv";

/** An API under test, with its daemon and the means to play another tab. */
export interface TestApi {
  readonly api: Api;
  readonly daemon: FakeDaemon;
  fireStorage(key: string | null, newValue: string | null): void;
}

/** Makes the API of a page under test. It is not started. */
export function testApi(daemon: FakeDaemon = new FakeDaemon(), overrides: Partial<SessionEnv> = {}): TestApi {
  const { env, fireStorage } = testEnv(daemon, overrides);
  return { api: createApi(env), daemon, fireStorage };
}

/**
 * Returns a started API that is signed in, with the event stream open and
 * the meta of the daemon read. Stop it after the test.
 */
export async function signedInApi(daemon: FakeDaemon = new FakeDaemon()): Promise<TestApi> {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon);
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  return made;
}
