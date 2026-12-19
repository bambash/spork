// The session token and the login code never reach the page, the title, the
// address, the console, an error or a query key. Each test makes one failing
// path of the session throw an error whose text holds both, and then looks
// everywhere. The checks after each test also search every fetch address
// and every console call (test-setup.ts).

import { render } from "@testing-library/react";
import { afterEach, describe, expect, test } from "vitest";

import { App } from "../App";
import { SESSION_KEY, type SessionEnv } from "../api/session";
import { testApi, type TestApi } from "../test/api";
import { FakeDaemon } from "../test/fakeDaemon";
import { secrets } from "../test/fetchLog";
import { settleUntil } from "../test/sessionEnv";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Signs in with a code and a stored token, through a browser whose parts fail with both in the text. */
async function run(
  fail: (secret: string, daemon: FakeDaemon) => Partial<SessionEnv>,
  until: (kind: string) => boolean,
) {
  const daemon = new FakeDaemon();
  const token = daemon.newSession();
  const code = daemon.newCode();
  window.localStorage.setItem(SESSION_KEY, token);
  window.history.replaceState(null, "", `/#code=${code}`);
  current = testApi(daemon, fail(`${token} ${code}`, daemon));
  current.api.start();
  const { api } = current;
  render(<App api={api} />);
  await settleUntil(() => until(api.session.getState().kind));
  // Let the page show what follows from the state.
  await settleUntil(() => document.querySelector("h1") !== null);
  return { token, code, api };
}

function expectNoSecretShown(api: TestApi["api"]): void {
  const keys = api.queries
    .getQueryCache()
    .getAll()
    .map((query) => JSON.stringify(query.queryKey));
  const errors = api.queries
    .getQueryCache()
    .getAll()
    .map((query) => query.state.error?.message ?? "");
  const places = [
    document.body.textContent ?? "",
    document.body.innerHTML,
    document.title,
    window.location.href,
    ...keys,
    ...errors,
  ];
  expect(secrets().length).toBeGreaterThan(0);
  for (const secret of secrets()) {
    for (const place of places) {
      expect(place.includes(secret)).toBe(false);
    }
  }
}

describe("no secret in a failure", () => {
  test("when fetch fails with the secrets in its text", async () => {
    const { api } = await run(
      (secret) => ({ fetch: () => Promise.reject(new TypeError(`Failed to fetch ${secret}`)) }),
      (kind) => kind === "unreachable",
    );
    expectNoSecretShown(api);
  });

  test("when storage fails with the secrets in its text", async () => {
    const { api } = await run(
      (secret) => ({
        storage: () => ({
          getItem: () => {
            throw new Error(`getItem ${secret}`);
          },
          setItem: () => {
            throw new Error(`setItem ${secret}`);
          },
          removeItem: () => {
            throw new Error(`removeItem ${secret}`);
          },
        }),
      }),
      (kind) => kind === "signedIn",
    );
    expectNoSecretShown(api);
  });

  test("when the crypto fails with the secrets in its text", async () => {
    const real = globalThis.crypto.subtle;
    const { api } = await run(
      (secret) => ({
        subtle: new Proxy(real, {
          get(target, name) {
            if (name === "digest") {
              return () => Promise.reject(new Error(`digest ${secret}`));
            }
            const value: unknown = Reflect.get(target, name);
            return typeof value === "function" ? value.bind(target) : value;
          },
        }),
      }),
      (kind) => kind === "notSpork",
    );
    expectNoSecretShown(api);
  });

  test("when the daemon refuses the code, and the stored session has ended", async () => {
    const daemon = new FakeDaemon();
    const code = daemon.newCode();
    // The code is used once, so the page gets a refusal.
    await daemon.fetch("/api/v1/auth/session", { method: "POST", body: JSON.stringify({ code }) });
    window.localStorage.setItem(SESSION_KEY, "fixture-token-of-a-session-that-ended");
    window.history.replaceState(null, "", `/#code=${code}`);
    current = testApi(daemon);
    current.api.start();
    const { api } = current;
    render(<App api={api} />);
    await settleUntil(() => api.session.getState().kind === "signedOut");
    expectNoSecretShown(api);
  });

  test("when the meta route gets no answer after the sign-in", async () => {
    let failing = false;
    const { api } = await run(
      (secret, daemon) => ({
        fetch: (input, init) =>
          failing && input === "/api/v1/meta"
            ? Promise.reject(new TypeError(`Failed to fetch ${secret}`))
            : daemon.fetch(input, init),
      }),
      (kind) => kind === "signedIn",
    );
    failing = true;
    await api.queries.refetchQueries();
    expectNoSecretShown(api);
  });
});
