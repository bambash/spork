import { afterEach, describe, expect, test, vi } from "vitest";

import { PLAIN_SPEECH_KEY, THEME_KEY } from "../app/prefs";
import { FakeDaemon } from "../test/fakeDaemon";
import { fetchCalls, markSecret } from "../test/fetchLog";
import { keyStoreSize, memoryKeyStore, storedRecords } from "../test/keyStore";
import { settle, settleUntil, testSession, type TestSession } from "../test/sessionEnv";
import { NoAnswerError, NotSignedInError } from "./errors";
import type { KeyStore } from "./keyStore";
import { sessionDigest, sessionId } from "./proof";
import { SESSION_KEY, type SessionState } from "./session";

let running: TestSession[] = [];

/** The public ID of a session token, as the page stores it. */
function idOf(token: string): string {
  return sessionId(sessionDigest(token));
}

/** The token of the one session that the daemon knows. */
function sessionTokenOf(daemon: FakeDaemon): string {
  const [token] = [...daemon.sessions];
  if (token === undefined) {
    throw new Error("The daemon knows no session.");
  }
  return token;
}

/** Every value that the page keeps in the browser: both storages and the key store. */
function storedValues(): string[] {
  const values: string[] = [];
  for (const storage of [window.localStorage, window.sessionStorage]) {
    for (let i = 0; i < storage.length; i++) {
      const key = storage.key(i);
      if (key !== null) {
        values.push(key, storage.getItem(key) ?? "");
      }
    }
  }
  return values;
}

function make(daemon: FakeDaemon, overrides: Parameters<typeof testSession>[1] = {}): TestSession {
  const made = testSession(daemon, overrides);
  running.push(made);
  return made;
}

afterEach(() => {
  for (const { session } of running) {
    session.stop();
  }
  running = [];
  vi.useRealTimers();
  vi.restoreAllMocks();
});

async function until(t: TestSession, state: SessionState): Promise<void> {
  await vi.waitFor(() => expect(t.session.getState()).toEqual(state), { timeout: 2000 });
}

/** The calls that carried a token, by route. */
function withToken(): string[] {
  return fetchCalls()
    .filter((call) => call.headers.has("Authorization"))
    .map((call) => `${call.method} ${call.url.split("?")[0]}`);
}

describe("the sign-in with a login code", () => {
  test("takes the code out of the address before start returns", () => {
    const daemon = new FakeDaemon();
    window.history.replaceState(null, "", `/models?x=1#code=${daemon.newCode()}`);
    make(daemon).session.start();
    expect(window.location.hash).toBe("");
    expect(window.location.pathname + window.location.search).toBe("/models?x=1");
  });

  test("trades the code for a token, stores it under one key, and proves it", async () => {
    const daemon = new FakeDaemon();
    const code = daemon.newCode();
    const hashes: string[] = [];
    const t = make(daemon, {
      fetch: (input, init) => {
        hashes.push(window.location.hash);
        return daemon.fetch(input, init);
      },
    });
    window.history.replaceState(null, "", `/#code=${code}`);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });

    // The address had no code when the first request left.
    expect(hashes[0]).toBe("");
    // The storage holds the public ID of the session, and no token.
    expect(window.localStorage.getItem(SESSION_KEY)).toBe(idOf(sessionTokenOf(daemon)));
  });

  test("says so when the code was used already", async () => {
    const daemon = new FakeDaemon();
    const code = daemon.newCode();
    window.history.replaceState(null, "", `/#code=${code}`);
    const first = make(daemon);
    first.session.start();
    await until(first, { kind: "signedIn", proved: true });

    window.localStorage.clear();
    window.history.replaceState(null, "", `/#code=${code}`);
    const second = make(daemon);
    second.session.start();
    await until(second, { kind: "signedOut", reason: "codeRefused" });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
  });

  test("keeps a stored session that still works when the code is refused", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    window.history.replaceState(null, "", "/#code=not-a-code-of-this-daemon");
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
  });

  test("tries the code again after no answer", async () => {
    const daemon = new FakeDaemon();
    daemon.mode = "down";
    window.history.replaceState(null, "", `/#code=${daemon.newCode()}`);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "unreachable" });

    daemon.mode = "spork";
    t.session.retry();
    await until(t, { kind: "signedIn", proved: true });
  });
});

describe("the proof", () => {
  test("comes before the token travels", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    const t = make(daemon);
    t.session.start();
    const meta = t.session.client.request("GET", "/meta");
    await until(t, { kind: "signedIn", proved: true });
    await meta;

    const routes = fetchCalls().map((call) => `${call.method} ${call.url.split("?")[0]}`);
    expect(routes).toEqual(["GET /api/v1/ping", "GET /api/v1/meta"]);
    expect(withToken()).toEqual(["GET /api/v1/meta"]);
  });

  test("names the session by its public ID and sends a fresh challenge each time", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    t.session.lost();
    await until(t, { kind: "signedIn", proved: true });

    const pings = fetchCalls().map((call) => new URL(call.url, "http://x.invalid").searchParams);
    expect(pings).toHaveLength(2);
    expect(pings[0]?.get("session")).toHaveLength(22);
    expect(pings[0]?.get("session")).toBe(pings[1]?.get("session"));
    expect(pings[0]?.get("challenge")).toHaveLength(43);
    expect(pings[0]?.get("challenge")).not.toBe(pings[1]?.get("challenge"));
  });

  test("shows 'not Spork' for a wrong proof, keeps the session, and sends its credential nowhere", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    daemon.mode = "impostor";
    const t = make(daemon);
    t.session.start();
    const meta = t.session.client.request("GET", "/meta").catch((e: unknown) => e);
    await until(t, { kind: "notSpork" });
    expect(await meta).toBeInstanceOf(NotSignedInError);
    // The old token became keys before the proof, so the storage holds the
    // ID now, and the session is kept for the daemon that proves itself.
    expect(window.localStorage.getItem(SESSION_KEY)).toBe(idOf(token));
    expect(withToken()).toEqual([]);
  });

  test("shows 'not Spork' for a proof made for another host", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    daemon.host = "127.0.0.1:49152";
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "notSpork" });
    expect(withToken()).toEqual([]);
  });

  test("shows 'not Spork' for an answer that is not JSON", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    daemon.mode = "html";
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "notSpork" });
  });

  test("drops the token when the daemon answers well and knows no such session", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, "fixture-token-that-the-daemon-does-not-know");
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedOut", reason: "ended" });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(withToken()).toEqual([]);
  });

  test("shows 'not reachable' when nothing answers at the first load", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    daemon.mode = "down";
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "unreachable" });
    await expect(t.session.client.request("GET", "/meta")).rejects.toBeInstanceOf(NoAnswerError);
    expect(withToken()).toEqual([]);
  });

  test("asks again after a request with no answer, and holds requests until then", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });

    daemon.mode = "down";
    await expect(t.session.client.request("GET", "/meta")).rejects.toBeInstanceOf(NoAnswerError);
    expect(t.session.getState()).toEqual({ kind: "signedIn", proved: false });
    const sentWithToken = withToken().length;

    const meta = t.session.client.request("GET", "/meta");
    daemon.mode = "spork";
    await until(t, { kind: "signedIn", proved: true });
    await expect(meta).resolves.toMatchObject({ version: "0.9.0" });
    // One ping came between the failed request and the next one with the token.
    const routes = fetchCalls().map((call) => `${call.method} ${call.url.split("?")[0]}`);
    expect(routes.slice(-3)).toEqual(["GET /api/v1/meta", "GET /api/v1/ping", "GET /api/v1/meta"]);
    expect(withToken()).toHaveLength(sentWithToken + 1);
  });

  test("gives way to 'not reachable' after 5 seconds without an answer, and comes back by itself", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    const t = make(daemon);
    t.session.start();
    await settleUntil(() => t.session.getState().kind === "signedIn");

    daemon.mode = "down";
    t.session.lost();
    const lostAt = Date.now();
    for (let i = 0; i < 12 && t.session.getState().kind === "signedIn"; i++) {
      await vi.advanceTimersByTimeAsync(1000);
      await settle(50);
    }
    expect(t.session.getState()).toEqual({ kind: "unreachable" });
    // The checks came after 0.5, 1.5, 3.5 and 7.5 seconds: the fourth one was
    // the first after 5 seconds.
    expect(Date.now() - lostAt).toBe(8000);

    daemon.mode = "spork";
    await vi.advanceTimersByTimeAsync(10_000);
    await settleUntil(() => t.session.getState().kind === "signedIn");
    expect(t.session.getState()).toEqual({ kind: "signedIn", proved: true });
  });

  test("fails a request that waits longer than 10 seconds for the proof", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    // The ping never answers.
    const t = make(daemon, { fetch: () => new Promise<Response>(() => {}) });
    t.session.start();
    const meta = t.session.client.request("GET", "/meta").catch((e: unknown) => e);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(await meta).toBeInstanceOf(NoAnswerError);
    expect(withToken()).toEqual([]);
  });
});

describe("the session in storage", () => {
  test("is signed out without a token or a code, and sends nothing", () => {
    const t = make(new FakeDaemon());
    t.session.start();
    expect(t.session.getState()).toEqual({ kind: "signedOut", reason: "none" });
    expect(fetchCalls()).toHaveLength(0);
  });

  test("lives in this tab when storage throws", async () => {
    const daemon = new FakeDaemon();
    const broken = {
      getItem: () => {
        throw new Error("storage is off");
      },
      setItem: () => {
        throw new Error("storage is off");
      },
      removeItem: () => {
        throw new Error("storage is off");
      },
    };
    window.history.replaceState(null, "", `/#code=${daemon.newCode()}`);
    const t = make(daemon, { storage: () => broken });
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    await expect(t.session.client.request("GET", "/meta")).resolves.toMatchObject({ demo: true });
    await t.session.signOut();
    expect(t.session.getState()).toEqual({ kind: "signedOut", reason: "byUser" });
  });

  test("lives in this tab when the storage itself cannot be reached", async () => {
    const daemon = new FakeDaemon();
    window.history.replaceState(null, "", `/#code=${daemon.newCode()}`);
    const t = make(daemon, {
      storage: () => {
        throw new Error("no storage");
      },
    });
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
  });

  test("follows another tab that signs out and signs in", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const a = make(daemon);
    const b = make(daemon);
    a.session.start();
    b.session.start();
    await until(a, { kind: "signedIn", proved: true });
    await until(b, { kind: "signedIn", proved: true });

    await a.session.signOut();
    b.fireStorage(SESSION_KEY, null);
    expect(b.session.getState()).toEqual({ kind: "signedOut", reason: "none" });
    await expect(b.session.client.request("GET", "/meta")).rejects.toBeInstanceOf(NotSignedInError);

    const next = daemon.newSession();
    b.fireStorage(SESSION_KEY, next);
    await until(b, { kind: "signedIn", proved: true });
  });

  test("ignores the storage events of other keys", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    t.fireStorage(THEME_KEY, "linen");
    expect(t.session.getState()).toEqual({ kind: "signedIn", proved: true });
  });

  test("signs out on the daemon, then removes its one key and keeps the preferences", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    window.localStorage.setItem(THEME_KEY, "cast-iron");
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    const clear = vi.spyOn(Storage.prototype, "clear");
    const remove = vi.spyOn(Storage.prototype, "removeItem");
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });

    await t.session.signOut();
    expect(withToken()).toEqual(["POST /api/v1/auth/logout"]);
    expect(daemon.sessions.has(token)).toBe(false);
    expect(remove).toHaveBeenCalledWith(SESSION_KEY);
    expect(clear).not.toHaveBeenCalled();
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(window.localStorage.getItem(THEME_KEY)).toBe("cast-iron");
    expect(window.localStorage.getItem(PLAIN_SPEECH_KEY)).toBe("1");
    expect(t.session.getState()).toEqual({ kind: "signedOut", reason: "byUser" });
  });

  test("ends on a 401: the daemon no longer knows the session", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    daemon.sessions.delete(token);
    await expect(t.session.client.request("GET", "/meta")).rejects.toMatchObject({ status: 401 });
    expect(t.session.getState()).toEqual({ kind: "signedOut", reason: "ended" });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
  });
});

describe("a browser without random numbers", () => {
  test("is told so, and the code still leaves the address", () => {
    const daemon = new FakeDaemon();
    window.history.replaceState(null, "", `/#code=${daemon.newCode()}`);
    const t = make(daemon, { fillRandom: undefined });
    t.session.start();
    expect(t.session.getState()).toEqual({ kind: "unsupported" });
    expect(window.location.hash).toBe("");
    expect(fetchCalls()).toHaveLength(0);
  });
});

describe("a page without Web Crypto", () => {
  test("on plain HTTP says so, keeps no session, and removes an old token", () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    const t = make(daemon, { subtle: undefined, secure: false });
    t.session.start();
    expect(t.session.getState()).toEqual({ kind: "httpsRequired" });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(fetchCalls()).toHaveLength(0);
  });

  test("on a secure page says it is unsupported, and sends nothing", () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    const t = make(daemon, { subtle: undefined, secure: true });
    t.session.start();
    expect(t.session.getState()).toEqual({ kind: "unsupported" });
    expect(fetchCalls()).toHaveLength(0);
  });
});

describe("what another page at the address can copy", () => {
  test("holds neither the token nor the credential in any value, and the key store holds the ID and two keys", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });

    // Every stored value is text, and none of it is the token or a credential.
    const copies = storedValues();
    for (const value of copies) {
      expect(typeof value).toBe("string");
      expect(value).not.toContain(token);
      expect(value).not.toContain(daemon.credentialOf(token));
    }
    expect(window.localStorage.getItem(SESSION_KEY)).toBe(idOf(token));

    // The record of the key store is the ID and two keys that cannot be exported.
    const records = storedRecords();
    expect(records).toHaveLength(1);
    const [record] = records;
    expect(Object.keys(record ?? {}).sort()).toEqual(["access", "check", "id"]);
    expect(record?.id).toBe(idOf(token));
    expect(record?.check.extractable).toBe(false);
    expect(record?.access.extractable).toBe(false);
  });

  test("gives a credential that the daemon refuses after a restart, and the page is signed in again without a sign-in", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    const before = daemon.credentialOf(token);

    daemon.restart();
    await expect(t.session.client.request("GET", "/meta")).rejects.toMatchObject({ status: 401 });
    await until(t, { kind: "signedIn", proved: true });
    expect(await t.session.client.request("GET", "/meta")).toBeDefined();
    expect(daemon.credentialOf(token)).not.toBe(before);
    expect(daemon.sessionOf(before)).toBeNull();
  });

  test("a late refusal of a credential that is no longer the page's changes nothing", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    const old = `Bearer ${daemon.credentialOf(token)}`;
    daemon.restart();
    await expect(t.session.client.request("GET", "/meta")).rejects.toMatchObject({ status: 401 });
    await until(t, { kind: "signedIn", proved: true });

    t.session.refused(old);
    expect(t.session.getState()).toEqual({ kind: "signedIn", proved: true });
  });

  test("a session ended by the daemon forgets its keys in the browser", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    daemon.sessions.delete(token);
    await expect(t.session.client.request("GET", "/meta")).rejects.toMatchObject({ status: 401 });
    await until(t, { kind: "signedOut", reason: "ended" });
    await settle();
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(keyStoreSize()).toBe(0);
  });

  test("a sign-out removes the keys from this browser", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    expect(keyStoreSize()).toBe(1);

    await t.session.signOut();
    await settle();
    expect(keyStoreSize()).toBe(0);
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
  });
});

describe("a stored session of an earlier version", () => {
  test("an old token changes over to the ID, and the token leaves the storage", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    expect(window.localStorage.getItem(SESSION_KEY)).toBe(idOf(token));
    expect(storedValues().join("\n")).not.toContain(token);
  });

  test("a failing key store keeps the session in this tab only", async () => {
    const failing: KeyStore = {
      load: async () => null,
      save: async () => {
        throw new Error("The key store is full.");
      },
      remove: async () => undefined,
    };
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon, { keys: failing });
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(storedValues().join("\n")).not.toContain(token);
  });

  test("an ID whose keys the browser does not have ends the session, with no loop", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, idOf(token));
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedOut", reason: "ended" });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(withToken()).toEqual([]);
  });
});

/**
 * A key store whose saves wait for the test: each save is queued, and runs
 * when the test calls it. The other operations are those of the memory store.
 */
function heldStore(): { store: KeyStore; pending: (() => Promise<void>)[] } {
  const memory = memoryKeyStore();
  const pending: (() => Promise<void>)[] = [];
  const store: KeyStore = {
    load: (id) => memory.load(id),
    remove: (id) => memory.remove(id),
    save: (keys) =>
      new Promise<void>((resolve, reject) => {
        pending.push(async () => {
          try {
            await memory.save(keys);
            resolve();
          } catch (error) {
            reject(error);
          }
        });
      }),
  };
  return { store, pending };
}

describe("the keys of more than one tab and more than one sign-in", () => {
  test.each([
    ["the first tab saves first", 0],
    ["the second tab saves first", 1],
  ])("two tabs that change over one token keep the keys both need: %s", async (_name, first) => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const { store, pending } = heldStore();
    const a = make(daemon, { keys: store });
    const b = make(daemon, { keys: store });
    a.session.start();
    b.session.start();
    await vi.waitFor(() => expect(pending).toHaveLength(2), { timeout: 2000 });

    // The first save writes the ID. The other tab hears of it while its own
    // save is still pending.
    const second = 1 - first;
    await pending[first]?.();
    a.fireStorage(SESSION_KEY, idOf(token));
    b.fireStorage(SESSION_KEY, idOf(token));
    await pending[second]?.();
    await settle(40);

    expect(window.localStorage.getItem(SESSION_KEY)).toBe(idOf(token));
    expect(storedRecords()).toHaveLength(1);
    await until(a, { kind: "signedIn", proved: true });
    await until(b, { kind: "signedIn", proved: true });

    // A reload of either tab finds the keys, and is signed in without a sign-in.
    for (const reload of [make(daemon, { keys: store }), make(daemon, { keys: store })]) {
      reload.session.start();
      await until(reload, { kind: "signedIn", proved: true });
    }
  });

  test("a second sign-in removes the keys of the session that it replaces, and a sign-out removes the last", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    const first = make(daemon);
    first.session.start();
    await until(first, { kind: "signedIn", proved: true });
    expect(keyStoreSize()).toBe(1);
    const firstId = window.localStorage.getItem(SESSION_KEY);

    window.history.replaceState(null, "", `/#code=${daemon.newCode()}`);
    const second = make(daemon);
    second.session.start();
    await until(second, { kind: "signedIn", proved: true });
    await settle();
    expect(keyStoreSize()).toBe(1);
    expect(window.localStorage.getItem(SESSION_KEY)).not.toBe(firstId);

    await second.session.signOut();
    await settle();
    expect(keyStoreSize()).toBe(0);
  });

  test("a refusal from the run that refused before ends the session, with one more ping", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon, {
      // The route refuses the session, while the ping still knows it: the
      // same run has refused it.
      fetch: async (input, init) => {
        if (new URL(input, "http://workbench.invalid").pathname === "/api/v1/meta") {
          return new Response(
            JSON.stringify({ error: { code: "unauthorized", message: "This request has no valid sign-in.", detail: {} } }),
            { status: 401, headers: { "Content-Type": "application/json" } },
          );
        }
        return daemon.fetch(input, init);
      },
    });
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });
    const pings = () => fetchCalls().filter((call) => call.url.includes("/api/v1/ping")).length;
    const before = pings();

    await expect(t.session.client.request("GET", "/meta")).rejects.toMatchObject({ status: 401 });
    await until(t, { kind: "signedOut", reason: "ended" });
    await settle();
    // One ping after the refusal, which ends the session. No loop.
    expect(pings() - before).toBe(1);
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(keyStoreSize()).toBe(0);
  });

  test("a sign-out after a restart the page has not noticed still ends the session on the daemon", async () => {
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "signedIn", proved: true });

    daemon.restart();
    await t.session.signOut();
    expect(daemon.sessions.size).toBe(0);
    expect(t.session.getState()).toEqual({ kind: "signedOut", reason: "byUser" });
    expect(keyStoreSize()).toBe(0);
  });

  test("when the keys cannot be made, the old token still leaves the storage", async () => {
    const real = globalThis.crypto.subtle;
    const broken = {
      importKey: () => Promise.reject(new Error("The browser refused the key.")),
      sign: real.sign.bind(real),
      verify: real.verify.bind(real),
    } as unknown as SubtleCrypto;
    const daemon = new FakeDaemon();
    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    const t = make(daemon, { subtle: broken });
    t.session.start();
    await until(t, { kind: "notSpork" });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
    expect(storedValues().join("\n")).not.toContain(token);
  });
});

describe("the sign-in with the password", () => {
  const password = "an invented test password";

  test("signs in with the password, and the password goes nowhere but the body", async () => {
    markSecret(password);
    const daemon = new FakeDaemon();
    daemon.password = password;
    const t = make(daemon);
    t.session.start();
    expect(await t.session.signInWithPassword(password)).toEqual({ kind: "signedIn" });
    await until(t, { kind: "signedIn", proved: true });

    expect(window.localStorage.getItem(SESSION_KEY)).not.toBeNull();
    expect(daemon.passwordTries).toEqual([password]);
    expect(fetchCalls().some((call) => call.url.includes(password))).toBe(false);
  });

  test("a wrong password gives no session and keeps the page signed out", async () => {
    const daemon = new FakeDaemon();
    daemon.password = password;
    const t = make(daemon);
    t.session.start();
    expect(await t.session.signInWithPassword("a wrong invented password")).toEqual({ kind: "refused" });
    expect(t.session.getState()).toEqual({ kind: "signedOut", reason: "none" });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
  });

  test("no password set is refused the same way", async () => {
    const daemon = new FakeDaemon();
    const t = make(daemon);
    t.session.start();
    expect(await t.session.signInWithPassword(password)).toEqual({ kind: "refused" });
  });

  test("too many tries tell how long to wait", async () => {
    const daemon = new FakeDaemon();
    daemon.password = password;
    daemon.tooManyTries = true;
    const t = make(daemon);
    t.session.start();
    expect(await t.session.signInWithPassword(password)).toEqual({ kind: "tooMany", retryAfterSeconds: 42 });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
  });

  test("a busy daemon is told as busy, not as a wrong password", async () => {
    const daemon = new FakeDaemon();
    daemon.password = password;
    daemon.passwordBusy = true;
    const t = make(daemon);
    t.session.start();
    expect(await t.session.signInWithPassword(password)).toEqual({ kind: "busy" });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
  });

  test.each([
    { retryAfter: 1e9, seconds: 3600 },
    { retryAfter: 0.2, seconds: 1 },
    { retryAfter: "abc", seconds: 60 },
    { retryAfter: undefined, seconds: 60 },
  ])("keeps the wait of too many tries in 1 to 3600 seconds: $retryAfter", async ({ retryAfter, seconds }) => {
    const daemon = new FakeDaemon();
    daemon.password = password;
    daemon.tooManyTries = true;
    daemon.retryAfter = retryAfter;
    const t = make(daemon);
    t.session.start();
    expect(await t.session.signInWithPassword(password)).toEqual({ kind: "tooMany", retryAfterSeconds: seconds });
  });

  test("no answer is told as no answer", async () => {
    const daemon = new FakeDaemon();
    daemon.password = password;
    daemon.mode = "down";
    const t = make(daemon);
    t.session.start();
    expect(await t.session.signInWithPassword(password)).toEqual({ kind: "noAnswer" });
    expect(t.session.getState()).toEqual({ kind: "signedOut", reason: "none" });
  });
});

describe("a page over plain HTTP from another machine", () => {
  test("shows httpsRequired, not 'not Spork', when the proof check is refused with https_required", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    daemon.mode = "plainHttp";
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "httpsRequired" });
    expect(window.localStorage.getItem(SESSION_KEY)).not.toBeNull();
  });

  test("shows httpsRequired when the login code is refused with https_required", async () => {
    const daemon = new FakeDaemon();
    const code = daemon.newCode();
    daemon.mode = "plainHttp";
    window.history.replaceState(null, "", `/#code=${code}`);
    const t = make(daemon);
    t.session.start();
    await until(t, { kind: "httpsRequired" });
    expect(window.localStorage.getItem(SESSION_KEY)).toBeNull();
  });

  test("answers the password sign-in with httpsRequired and shows the state", async () => {
    const daemon = new FakeDaemon();
    daemon.password = "an invented test password";
    daemon.mode = "plainHttp";
    const t = make(daemon);
    t.session.start();
    expect(await t.session.signInWithPassword("an invented test password")).toEqual({ kind: "httpsRequired" });
    expect(t.session.getState()).toEqual({ kind: "httpsRequired" });
  });
});
