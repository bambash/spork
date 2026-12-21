// The session of the workbench (docs/design.md 2.4).
//
// `spork open` opens the workbench at /#code=<login code>. The session takes
// the code out of the address before anything else runs, trades it for a
// session token, and keeps the token in local storage under one key.
//
// The token travels only after a proof: the daemon must show that it knows
// the session before the page sends the token to it. The session asks for
// the proof after a page load, after a request that got no answer, and when
// the event stream breaks. It is the gate of the client: the token leaves
// this class only as the Authorization header of a request, and only while
// the last proof holds.
//
// A device on the network signs in with the workbench password instead:
// signInWithPassword trades it for a session token, and the proof then runs
// as after a login code. The password is not kept: not in a field, not in
// storage, not in an error.
//
// No error that leaves this file holds the token or the code. The failure
// pages show the message of an error as it is.

import { pauseBefore } from "./backoff";
import { ApiClient, type Fetch, type Gate } from "./client";
import { abortError, ApiError, NoAnswerError, NotSignedInError, UnexpectedAnswerError } from "./errors";
import { checkProof, newChallenge, sessionDigest, sessionId, sessionKey, type SessionKey } from "./proof";
import {
  AppName,
  CodeBusy,
  CodeHTTPSRequired,
  CodePasswordRefused,
  CodeTooManyTries,
  LoginCodeParameter,
  PingChallengeParameter,
  PingSessionParameter,
  RetryAfterDetail,
  type Ping,
  type PasswordRequest,
  type SessionRequest,
  type SessionResponse,
} from "./types.gen";

/** The local storage key of the session token. Nothing else of the session is stored. */
export const SESSION_KEY = "spork.session";

/** The longest wait of a request for the proof, in milliseconds. */
export const PROOF_WAIT_MS = 10_000;
/** The longest wait for the answer of the ping or the exchange, in milliseconds. */
export const OPEN_ROUTE_TIMEOUT_MS = 5_000;
/** After this long without an answer the workbench gives way to the page "not reachable", in milliseconds. */
export const UNREACHABLE_AFTER_MS = 5_000;
/** The longest wait for the answer of a sign-in with the password, in milliseconds. The daemon hashes one password at a time, about a second each. */
export const PASSWORD_WAIT_MS = 30_000;

/** Why the browser holds no session. */
export type SignedOutReason =
  /** It never had one, or another tab of the workbench removed it. */
  | "none"
  /** The user signed out in this tab. */
  | "byUser"
  /** The daemon does not know the session any more. */
  | "ended"
  /** The login code of the address did not work. */
  | "codeRefused";

/** The state of the session. */
export type SessionState =
  | { readonly kind: "starting" }
  /** proved is false while the page asks the daemon for a new proof. */
  | { readonly kind: "signedIn"; readonly proved: boolean }
  | { readonly kind: "signedOut"; readonly reason: SignedOutReason }
  /** Nothing answers at the address of the workbench. The session keeps its token and tries again. */
  | { readonly kind: "unreachable" }
  /** A program answers, but it could not prove that it is this Spork. The token was not sent. */
  | { readonly kind: "notSpork" }
  /** Spork answers this address over HTTPS only. The page is plain HTTP from another machine. Nothing was sent to it. */
  | { readonly kind: "httpsRequired" }
  /** The browser gives the page no random numbers, so it cannot make a challenge for the proof. */
  | { readonly kind: "unsupported" };

/** The parts of the browser that the session uses. Tests give their own. */
export interface SessionEnv {
  readonly fetch: Fetch;
  /** Returns local storage. It may throw, and so may every method of the storage. */
  readonly storage: () => Pick<Storage, "getItem" | "setItem" | "removeItem">;
  /** The address of the page. */
  readonly location: Pick<Location, "hash" | "pathname" | "search">;
  readonly history: Pick<History, "replaceState" | "state">;
  /** Registers a listener for the storage event of other tabs, and returns its removal. */
  readonly onStorage: (listener: (event: Pick<StorageEvent, "key" | "newValue">) => void) => () => void;
  /**
   * Fills the bytes with random bytes: crypto.getRandomValues, which a page
   * has also on plain HTTP. Undefined in a browser without it: a challenge
   * must be random, so the session then does not start.
   */
  readonly fillRandom: ((bytes: Uint8Array<ArrayBuffer>) => Uint8Array<ArrayBuffer>) | undefined;
  /** The host that a proof names: location.host in a build, the daemon's host in the dev server. */
  readonly proofHost: string;
  readonly now: () => number;
  /** A number from 0 up to 1, for the jitter of the pauses. */
  readonly random: () => number;
}

interface Waiter {
  readonly resolve: () => void;
  readonly reject: (error: Error) => void;
}

/** One run of the exchange and the proof. Its generation follows a token that the exchange gives. */
interface Run {
  generation: number;
}

/** The parts of a token that the proof needs. They are made once for each token. */
interface Derived {
  readonly id: string;
  readonly key: SessionKey;
}

/** The outcome of a sign-in with the password. */
export type PasswordOutcome =
  /** The daemon gave a session. The page checks its proof next. */
  | { readonly kind: "signedIn" }
  /** The password is wrong, or no password is set. */
  | { readonly kind: "refused" }
  /** The wrong tries of the last minute are spent. */
  | { readonly kind: "tooMany"; readonly retryAfterSeconds: number }
  /** The daemon is checking another password now. Try again in a moment. */
  | { readonly kind: "busy" }
  /** No answer came in time, or the request failed on the way. */
  | { readonly kind: "noAnswer" }
  /** An answer came that Spork does not give. */
  | { readonly kind: "notSpork" }
  /** Spork answers over HTTPS only. The page shows the state that offers the https address. */
  | { readonly kind: "httpsRequired" };

function isPing(value: unknown): value is Ping {
  if (typeof value !== "object" || value === null) {
    return false;
  }
  const ping = value as Record<string, unknown>;
  return (
    ping["app"] === AppName &&
    (ping["proof"] === undefined || typeof ping["proof"] === "string") &&
    (ping["session_proof"] === undefined || typeof ping["session_proof"] === "string")
  );
}

function isSessionResponse(value: unknown): value is SessionResponse {
  return (
    typeof value === "object" &&
    value !== null &&
    typeof (value as Record<string, unknown>)["token"] === "string" &&
    ((value as Record<string, unknown>)["token"] as string) !== ""
  );
}

/** The session of this browser tab, and the gate of its client. */
export class Session implements Gate {
  /** The client of the control API. Every request of the workbench goes through it. */
  readonly client: ApiClient;

  readonly #env: SessionEnv;
  #state: SessionState = { kind: "starting" };
  readonly #listeners = new Set<() => void>();

  #token: string | null = null;
  #derived: Derived | null = null;
  /** A login code that waits to be traded. It is kept in memory only, for a second try. */
  #code: string | null = null;
  #proved = false;
  /** Set when the login code of the address did not work, so the page can say so. */
  #codeRefused = false;

  /** Counts the changes of the token. A check that started under another token is dropped. */
  #generation = 0;
  /** The run that is under way, or null. */
  #running: Run | null = null;
  #timer: ReturnType<typeof setTimeout> | undefined;
  #attempt = 0;
  /** When the daemon stopped answering, or null while it answers. */
  #downSince: number | null = null;
  #waiters = new Set<Waiter>();
  #stopListening: (() => void) | null = null;

  constructor(env: SessionEnv) {
    this.#env = env;
    this.client = new ApiClient(this, env.fetch);
  }

  /**
   * Starts the session. It takes a login code out of the address before it
   * returns, so the code is gone before any request leaves and before any
   * other code of the page reads the address.
   */
  start(): void {
    const code = this.#takeCode();
    if (!this.#env.fillRandom) {
      this.#set({ kind: "unsupported" });
      return;
    }
    this.#token = this.#read();
    this.#stopListening = this.#env.onStorage((event) => this.#onStorage(event));
    if (code !== null) {
      this.#code = code;
    }
    if (this.#code === null && this.#token === null) {
      this.#set({ kind: "signedOut", reason: "none" });
      return;
    }
    this.#run();
  }

  /** Stops the timers and the storage listener. For tests and for a page that goes away. */
  stop(): void {
    clearTimeout(this.#timer);
    this.#stopListening?.();
    this.#stopListening = null;
    this.#generation++;
  }

  /** Returns the current state. The object stays the same until the state changes. */
  getState(): SessionState {
    return this.#state;
  }

  /** Calls the listener after each change of the state. Returns the removal. */
  subscribe(listener: () => void): () => void {
    this.#listeners.add(listener);
    return () => this.#listeners.delete(listener);
  }

  // The gate.

  whenProved(signal?: AbortSignal): Promise<void> {
    if (this.#proved) {
      return Promise.resolve();
    }
    const blocked = this.#blocked();
    if (blocked) {
      return Promise.reject(blocked);
    }
    return new Promise<void>((resolve, reject) => {
      const done = (): void => {
        clearTimeout(timer);
        signal?.removeEventListener("abort", onAbort);
        this.#waiters.delete(waiter);
      };
      const waiter: Waiter = {
        resolve: () => {
          done();
          resolve();
        },
        reject: (error) => {
          done();
          reject(error);
        },
      };
      const onAbort = (): void => waiter.reject(abortError());
      const timer = setTimeout(() => waiter.reject(new NoAnswerError()), PROOF_WAIT_MS);
      signal?.addEventListener("abort", onAbort);
      this.#waiters.add(waiter);
    });
  }

  authorize(headers: Headers): boolean {
    if (!this.#proved || this.#token === null) {
      return false;
    }
    headers.set("Authorization", `Bearer ${this.#token}`);
    return true;
  }

  mentions(text: string): boolean {
    return (
      (this.#token !== null && text.includes(this.#token)) || (this.#code !== null && text.includes(this.#code))
    );
  }

  lost(): void {
    if (!this.#proved) {
      return;
    }
    this.#proved = false;
    this.#downSince ??= this.#env.now();
    this.#set({ kind: "signedIn", proved: false });
    this.#later();
  }

  refused(): void {
    this.#forget(this.#codeRefused ? "codeRefused" : "ended");
  }

  // The controls of the pages.

  /**
   * Asks again at once: the page "not reachable" and the page "not Spork"
   * offer it. A login code that waits is tried again too.
   */
  retry(): void {
    const { kind } = this.#state;
    if (kind !== "unreachable" && kind !== "notSpork" && !(kind === "signedIn" && !this.#proved)) {
      return;
    }
    clearTimeout(this.#timer);
    this.#attempt = 0;
    this.#run();
  }

  /**
   * Ends the session on the daemon, then removes the token from this
   * browser. The token goes away also when the daemon cannot be told: the
   * user asked for it.
   */
  async signOut(): Promise<void> {
    if (this.#token !== null && this.#state.kind === "signedIn") {
      try {
        await this.client.request("POST", "/auth/logout");
      } catch {
        // The daemon ends a session that nothing uses after 30 days.
      }
    }
    this.#forget("byUser");
  }

  /**
   * Trades the workbench password for a session. On success the session
   * adopts the token and checks its proof, as after a login code. The
   * password goes into the body of one request and nowhere else.
   */
  async signInWithPassword(password: string): Promise<PasswordOutcome> {
    const body: PasswordRequest = { password };
    let answer: unknown;
    try {
      answer = await this.client.request("POST", "/auth/password", {
        auth: false,
        body,
        timeoutMs: PASSWORD_WAIT_MS,
      });
    } catch (error) {
      if (error instanceof ApiError) {
        if (error.code === CodeHTTPSRequired) {
          this.#set({ kind: "httpsRequired" });
          return { kind: "httpsRequired" };
        }
        if (error.code === CodePasswordRefused) {
          return { kind: "refused" };
        }
        if (error.status === 429 || error.code === CodeTooManyTries) {
          const seconds = Number(error.detail[RetryAfterDetail]);
          const wanted = Number.isFinite(seconds) && seconds > 0 ? seconds : 60;
          return { kind: "tooMany", retryAfterSeconds: Math.min(Math.max(Math.ceil(wanted), 1), 3600) };
        }
        if (error.code === CodeBusy) {
          return { kind: "busy" };
        }
        return { kind: "noAnswer" };
      }
      if (error instanceof UnexpectedAnswerError) {
        return { kind: "notSpork" };
      }
      return { kind: "noAnswer" };
    }
    if (!isSessionResponse(answer)) {
      return { kind: "notSpork" };
    }
    clearTimeout(this.#timer);
    this.#codeRefused = false;
    this.#attempt = 0;
    this.#adopt(answer.token);
    this.#write(answer.token);
    this.#set({ kind: "starting" });
    this.#run();
    return { kind: "signedIn" };
  }

  // The steps.

  /** Takes the login code out of the address, and returns it. */
  #takeCode(): string | null {
    const { hash, pathname, search } = this.#env.location;
    if (!hash || hash === "#") {
      return null;
    }
    const params = new URLSearchParams(hash.slice(1));
    if (!params.has(LoginCodeParameter)) {
      return null;
    }
    // The whole fragment goes: it was made by `spork open` for this one step.
    this.#env.history.replaceState(this.#env.history.state, "", `${pathname}${search}`);
    const code = params.get(LoginCodeParameter) ?? "";
    return code === "" ? null : code;
  }

  /** Runs the exchange and the proof, once at a time. */
  #run(): void {
    // One run at a time for each token. A run of an older token finds out
    // after its next await and stops.
    if (this.#running?.generation === this.#generation) {
      return;
    }
    const run: Run = { generation: this.#generation };
    this.#running = run;
    this.#establish(run)
      .catch(() => {
        // Every expected failure sets a state. Anything else, such as a
        // failure of the crypto, must not leave the token in a state that
        // sends it, so the proof is off.
        if (run.generation === this.#generation) {
          this.#proved = false;
          this.#set({ kind: "notSpork" });
        }
      })
      .finally(() => {
        if (this.#running === run) {
          this.#running = null;
        }
      });
  }

  async #establish(run: Run): Promise<void> {
    if (this.#code !== null) {
      const next = await this.#exchange(this.#code, run.generation);
      if (next === null) {
        return;
      }
      // A new token is a new generation, and this run goes on under it.
      run.generation = next;
    }
    if (this.#token === null) {
      this.#set({ kind: "signedOut", reason: this.#codeRefused ? "codeRefused" : "none" });
      return;
    }
    await this.#check(run.generation);
  }

  /**
   * Trades the login code for a session token. Returns the generation under
   * which the run goes on, or null when the run ends here.
   */
  async #exchange(code: string, generation: number): Promise<number | null> {
    const body: SessionRequest = { code };
    let answer: unknown;
    try {
      answer = await this.client.request("POST", "/auth/session", {
        auth: false,
        body,
        timeoutMs: OPEN_ROUTE_TIMEOUT_MS,
      });
    } catch (error) {
      if (generation !== this.#generation) {
        return null;
      }
      if (error instanceof NoAnswerError) {
        // The code is kept for the next try. It works for 60 seconds.
        this.#unanswered();
        return null;
      }
      this.#code = null;
      if (error instanceof ApiError && error.code === CodeHTTPSRequired) {
        this.#set({ kind: "httpsRequired" });
        return null;
      }
      if (error instanceof ApiError) {
        // A wrong, used or late code. A token that this browser holds
        // already may still work.
        this.#codeRefused = true;
        return generation;
      }
      this.#set({ kind: "notSpork" });
      return null;
    }
    if (generation !== this.#generation) {
      return null;
    }
    this.#code = null;
    if (!isSessionResponse(answer)) {
      this.#set({ kind: "notSpork" });
      return null;
    }
    this.#codeRefused = false;
    this.#adopt(answer.token);
    this.#write(answer.token);
    return this.#generation;
  }

  /** Asks the daemon for the proof under this session, and checks it. */
  async #check(generation: number): Promise<void> {
    const fill = this.#env.fillRandom;
    const token = this.#token;
    if (!fill || token === null) {
      return;
    }
    // A failure here goes to the catch of #run, which turns the proof off.
    const derived = this.#derived ?? this.#derive(token);
    this.#derived = derived;
    const { id, key } = derived;
    const challenge = newChallenge(fill);
    let answer: unknown;
    try {
      answer = await this.client.request("GET", "/ping", {
        auth: false,
        query: { [PingChallengeParameter]: challenge, [PingSessionParameter]: id },
        timeoutMs: OPEN_ROUTE_TIMEOUT_MS,
      });
    } catch (error) {
      if (generation !== this.#generation) {
        return;
      }
      if (error instanceof NoAnswerError) {
        this.#unanswered();
      } else if (error instanceof ApiError && error.code === CodeHTTPSRequired) {
        this.#set({ kind: "httpsRequired" });
      } else {
        this.#set({ kind: "notSpork" });
      }
      return;
    }
    if (generation !== this.#generation) {
      return;
    }
    if (!isPing(answer)) {
      this.#set({ kind: "notSpork" });
      return;
    }
    if (answer.session_proof === undefined) {
      // A daemon that answers well and knows no such session: it ended.
      this.#forget(this.#codeRefused ? "codeRefused" : "ended");
      return;
    }
    const right = checkProof(key, challenge, this.#env.proofHost, answer.session_proof);
    if (generation !== this.#generation) {
      return;
    }
    if (!right) {
      // Another program answers at this address. The token stays, and it
      // was not sent.
      this.#set({ kind: "notSpork" });
      return;
    }
    this.#proved = true;
    this.#codeRefused = false;
    this.#attempt = 0;
    this.#downSince = null;
    this.#set({ kind: "signedIn", proved: true });
  }

  #derive(token: string): Derived {
    const digest = sessionDigest(token);
    return { id: sessionId(digest), key: sessionKey(digest) };
  }

  /** The ping or the exchange got no answer. */
  #unanswered(): void {
    const now = this.#env.now();
    this.#downSince ??= now;
    // A page that never reached the daemon has nothing to keep on screen.
    // A workbench that is open stays for a short break, such as a restart.
    if (this.#state.kind !== "signedIn" || now - this.#downSince >= UNREACHABLE_AFTER_MS) {
      this.#set({ kind: "unreachable" });
    } else {
      this.#set({ kind: "signedIn", proved: false });
    }
    this.#later();
  }

  /** Runs the next check after a pause that grows with each attempt. */
  #later(): void {
    clearTimeout(this.#timer);
    const pause = pauseBefore(this.#attempt, this.#env.random());
    this.#attempt++;
    this.#timer = setTimeout(() => this.#run(), pause);
  }

  /** Takes a new token: the proof of the old one does not hold for it. */
  #adopt(token: string): void {
    this.#generation++;
    this.#token = token;
    this.#derived = null;
    this.#proved = false;
  }

  /** Drops the token in this browser. */
  #forget(reason: SignedOutReason): void {
    this.#generation++;
    clearTimeout(this.#timer);
    this.#token = null;
    this.#derived = null;
    this.#proved = false;
    this.#downSince = null;
    this.#attempt = 0;
    this.#remove();
    this.#set({ kind: "signedOut", reason });
  }

  /** Follows another tab of the workbench that signed in or out. */
  #onStorage(event: Pick<StorageEvent, "key" | "newValue">): void {
    if (event.key !== null && event.key !== SESSION_KEY) {
      return;
    }
    const value = event.key === null ? null : event.newValue;
    if (value === this.#token) {
      return;
    }
    if (value === null || value === "") {
      this.#generation++;
      clearTimeout(this.#timer);
      this.#token = null;
      this.#derived = null;
      this.#proved = false;
      this.#set({ kind: "signedOut", reason: "none" });
      return;
    }
    clearTimeout(this.#timer);
    this.#adopt(value);
    this.#codeRefused = false;
    this.#attempt = 0;
    if (this.#state.kind !== "signedIn") {
      this.#set({ kind: "starting" });
    } else {
      this.#set({ kind: "signedIn", proved: false });
    }
    this.#run();
  }

  /** Returns the reason why a request cannot wait for the proof, or null when it can wait. */
  #blocked(): Error | null {
    switch (this.#state.kind) {
      case "starting":
      case "signedIn":
        return null;
      case "unreachable":
        return new NoAnswerError();
      default:
        return new NotSignedInError();
    }
  }

  #set(state: SessionState): void {
    const previous = this.#state;
    const same =
      previous.kind === state.kind &&
      (previous.kind !== "signedIn" || state.kind !== "signedIn" || previous.proved === state.proved) &&
      (previous.kind !== "signedOut" || state.kind !== "signedOut" || previous.reason === state.reason);
    if (!same) {
      this.#state = state;
    }
    // Waiters hear of every outcome, also one that repeats the state.
    if (this.#proved) {
      for (const waiter of [...this.#waiters]) {
        waiter.resolve();
      }
    } else {
      const blocked = this.#blocked();
      if (blocked) {
        for (const waiter of [...this.#waiters]) {
          waiter.reject(blocked);
        }
      }
    }
    if (!same) {
      for (const listener of [...this.#listeners]) {
        listener();
      }
    }
  }

  // Storage. Each step can throw, in a privacy mode or with a full disk. The
  // session then lives in this tab only.

  #read(): string | null {
    try {
      const value = this.#env.storage().getItem(SESSION_KEY);
      return value === "" ? null : value;
    } catch {
      return null;
    }
  }

  #write(token: string): void {
    try {
      this.#env.storage().setItem(SESSION_KEY, token);
    } catch {
      // The session holds for this tab.
    }
  }

  #remove(): void {
    try {
      // One key: the theme and plain speech live in the same storage.
      this.#env.storage().removeItem(SESSION_KEY);
    } catch {
      // Nothing more can be done.
    }
  }
}
