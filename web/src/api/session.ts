// The session of the workbench (docs/design.md 2.4).
//
// `spork open` opens the workbench at /#code=<login code>. The session takes
// the code out of the address before anything else runs, trades it for a
// session token, and turns the token into two keys that the browser keeps
// without export (keyStore.ts). The token is dropped. Local storage holds only
// the public ID of the session, under one key.
//
// The daemon gives each run a challenge of its own. The page signs that
// challenge with the access key, and the daemon accepts the result for that
// run only. So a copy of the storage holds nothing that works on another run,
// and nothing that a script can copy as text.
//
// The credential travels only after a proof: the daemon must show that it
// knows the session before the page sends the credential to it. The session
// asks for the proof after a page load, after a request that got no answer,
// and when the event stream breaks. It is the gate of the client: the
// credential leaves this class only as the Authorization header of a request,
// and only while the last proof holds.
//
// A device on the network signs in with the workbench password instead:
// signInWithPassword trades it for a session token, and the proof then runs
// as after a login code. The password is not kept: not in a field, not in
// storage, not in an error.
//
// No error that leaves this file holds the token, the code or a key. The
// failure pages show the message of an error as it is.

import { pauseBefore } from "./backoff";
import { ApiClient, type Fetch, type Gate } from "./client";
import { abortError, ApiError, NoAnswerError, NotSignedInError, UnexpectedAnswerError } from "./errors";
import { checkSessionProof, importSessionKeys, sessionCredential, type KeyStore, type SessionKeys } from "./keyStore";
import { CHALLENGE_BYTES, fromBase64url, newChallenge, SESSION_ID_BYTES } from "./proof";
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

/** The local storage key of the session. Its value is the public ID of the session, never a token. */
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
  /** Nothing answers at the address of the workbench. The session keeps its keys and tries again. */
  | { readonly kind: "unreachable" }
  /** A program answers, but it could not prove that it is this Spork. The credential was not sent. */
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
  /**
   * Web Crypto. Undefined on plain HTTP at an address of the network, which
   * is no secure context: the session then keeps no keys and does not start.
   */
  readonly subtle: SubtleCrypto | undefined;
  /** Keeps the keys of the sessions. */
  readonly keys: KeyStore;
  /** True when the page is a secure context, which the keys need. */
  readonly secure: boolean;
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
    (ping["session_proof"] === undefined || typeof ping["session_proof"] === "string") &&
    (ping["run"] === undefined || typeof ping["run"] === "string")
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

/** Reports whether the text is the public ID of a session: 16 bytes in strict base64url. */
function isSessionId(text: string): boolean {
  return fromBase64url(text, SESSION_ID_BYTES) !== null;
}

/** The session of this browser tab, and the gate of its client. */
export class Session implements Gate {
  /** The client of the control API. Every request of the workbench goes through it. */
  readonly client: ApiClient;

  readonly #env: SessionEnv;
  #state: SessionState = { kind: "starting" };
  readonly #listeners = new Set<() => void>();

  /** A session token that is not yet keys. It is kept in memory only, until the keys are made. */
  #fresh: string | null = null;
  /** The public ID of the session, or null. */
  #id: string | null = null;
  /** The keys of the session, or null while they are not loaded. */
  #keys: SessionKeys | null = null;
  /** The credential of the proved session, for the run of #credentialRun. */
  #credential: string | null = null;
  #credentialRun: string | null = null;
  /** The run that refused the credential last. The same run again means that the session has ended. */
  #refusedRun: string | null = null;
  /** A login code that waits to be traded. It is kept in memory only, for a second try. */
  #code: string | null = null;
  #proved = false;
  /** Set when the login code of the address did not work, so the page can say so. */
  #codeRefused = false;

  /** Counts the changes of the session. A check that started under another session is dropped. */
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
    const stored = this.#read();
    if (!this.#env.fillRandom) {
      this.#set({ kind: "unsupported" });
      return;
    }
    if (!this.#env.subtle) {
      // A token of an earlier version stays in no storage: the page cannot
      // change it over without keys.
      if (stored !== null && !isSessionId(stored)) {
        this.#remove();
      }
      this.#set({ kind: this.#env.secure ? "unsupported" : "httpsRequired" });
      return;
    }
    if (stored !== null) {
      if (isSessionId(stored)) {
        this.#id = stored;
      } else {
        // A token of an earlier version. The keys are made from it, and the
        // ID then takes its place in the storage.
        this.#fresh = stored;
      }
    }
    this.#stopListening = this.#env.onStorage((event) => this.#onStorage(event));
    if (code !== null) {
      this.#code = code;
    }
    if (this.#code === null && this.#id === null && this.#fresh === null) {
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
    if (!this.#proved || this.#credential === null) {
      return false;
    }
    headers.set("Authorization", `Bearer ${this.#credential}`);
    return true;
  }

  mentions(text: string): boolean {
    return (
      (this.#fresh !== null && text.includes(this.#fresh)) ||
      (this.#code !== null && text.includes(this.#code)) ||
      (this.#credential !== null && text.includes(this.#credential))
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

  /**
   * A route refused the credential that the request sent. The daemon may be
   * a new run, so the page asks for the proof of the run again. When the same
   * run refuses it, the session has ended, and the check then says so.
   */
  refused(sent: string): void {
    if (this.#credential === null || sent !== `Bearer ${this.#credential}`) {
      return;
    }
    this.#refusedRun = this.#credentialRun;
    this.#proved = false;
    this.#set({ kind: "signedIn", proved: false });
    this.#run();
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
   * Ends the session on the daemon, then removes the keys from this
   * browser. The keys go away also when the daemon cannot be told: the user
   * asked for it.
   */
  async signOut(): Promise<void> {
    if (this.#credential !== null && this.#state.kind === "signedIn") {
      try {
        await this.client.request("POST", "/auth/logout");
      } catch (error) {
        // The daemon restarted, and the page has not noticed yet: the logout
        // of the old run gets 401. The client waits for the proof of the new
        // run before it sends the logout again, once.
        if (error instanceof ApiError && error.status === 401) {
          try {
            await this.client.request("POST", "/auth/logout");
          } catch {
            // The daemon ends a session that nothing uses after 30 days.
          }
        }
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
    this.#adoptFresh(answer.token);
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
    // One run at a time for each session. A run of an older session finds
    // out after its next await and stops.
    if (this.#running?.generation === this.#generation) {
      return;
    }
    const run: Run = { generation: this.#generation };
    this.#running = run;
    this.#establish(run)
      .catch(() => {
        // Every expected failure sets a state. Anything else, such as a
        // failure of the crypto, must not leave the session in a state that
        // sends its credential, so the proof is off.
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
    if (this.#fresh !== null) {
      const next = await this.#keep(this.#fresh, run.generation);
      if (next === null) {
        return;
      }
      run.generation = next;
    }
    if (this.#keys === null) {
      if (this.#id === null) {
        this.#set({ kind: "signedOut", reason: this.#codeRefused ? "codeRefused" : "none" });
        return;
      }
      const keys = await this.#load(this.#id);
      if (run.generation !== this.#generation) {
        return;
      }
      if (keys === null) {
        this.#forget("ended");
        return;
      }
      this.#keys = keys;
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
        // A wrong, used or late code. A session that this browser holds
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
    this.#adoptFresh(answer.token);
    return this.#generation;
  }

  /**
   * Makes the keys of a token that the page holds in memory, and keeps them.
   * The ID then replaces the token in the storage, and the token is dropped.
   * When the browser cannot keep the keys, the session lives in this tab only.
   * Returns the generation under which the run goes on, or null when the run
   * ends here.
   */
  async #keep(token: string, generation: number): Promise<number | null> {
    const subtle = this.#env.subtle;
    if (!subtle) {
      return null;
    }
    let keys: SessionKeys;
    try {
      keys = await importSessionKeys(subtle, token);
    } catch (error) {
      // The old token leaves the storage even when its keys cannot be made.
      if (generation === this.#generation) {
        this.#fresh = null;
        this.#remove();
      }
      throw error;
    }
    if (generation !== this.#generation) {
      return null;
    }
    let kept = true;
    try {
      await this.#env.keys.save(keys);
    } catch {
      kept = false;
    }
    if (generation !== this.#generation) {
      // The session ended while the keys were kept. Another tab may have
      // stored the same ID meanwhile, and then its keys must stay.
      if (kept && this.#read() !== keys.id) {
        this.#removeKeys(keys.id);
      }
      return null;
    }
    if (kept) {
      // The keys of an earlier session are no longer named by the storage,
      // so they go.
      const previous = this.#read();
      if (previous !== null && previous !== keys.id && isSessionId(previous)) {
        this.#removeKeys(previous);
      }
      this.#write(keys.id);
    } else {
      this.#remove();
    }
    this.#fresh = null;
    this.#keys = keys;
    this.#id = keys.id;
    this.#generation++;
    this.#credential = null;
    this.#proved = false;
    return this.#generation;
  }

  /** Loads the keys of a session. A key store that fails gives null. */
  async #load(id: string): Promise<SessionKeys | null> {
    try {
      return await this.#env.keys.load(id);
    } catch {
      return null;
    }
  }

  /** Asks the daemon for the proof under this session, and checks it. */
  async #check(generation: number): Promise<void> {
    const fill = this.#env.fillRandom;
    const keys = this.#keys;
    const subtle = this.#env.subtle;
    if (!fill || !keys || !subtle) {
      return;
    }
    const challenge = newChallenge(fill);
    let answer: unknown;
    try {
      answer = await this.client.request("GET", "/ping", {
        auth: false,
        query: { [PingChallengeParameter]: challenge, [PingSessionParameter]: keys.id },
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
    const right = await checkSessionProof(subtle, keys, challenge, this.#env.proofHost, answer.session_proof);
    if (generation !== this.#generation) {
      return;
    }
    if (!right) {
      // Another program answers at this address. The credential was not
      // sent.
      this.#set({ kind: "notSpork" });
      return;
    }
    const run = answer.run;
    if (run === undefined || fromBase64url(run, CHALLENGE_BYTES) === null) {
      this.#set({ kind: "notSpork" });
      return;
    }
    if (run === this.#refusedRun) {
      // The same run refused this session already: it has ended.
      this.#forget(this.#codeRefused ? "codeRefused" : "ended");
      return;
    }
    const credential = await sessionCredential(subtle, keys, run, this.#env.proofHost);
    if (generation !== this.#generation) {
      return;
    }
    this.#credential = credential;
    this.#credentialRun = run;
    this.#proved = true;
    this.#codeRefused = false;
    this.#attempt = 0;
    this.#downSince = null;
    this.#set({ kind: "signedIn", proved: true });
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

  /**
   * Takes a new token: the proof of the old session does not hold for it.
   * The token becomes keys in the next step.
   */
  #adoptFresh(token: string): void {
    this.#generation++;
    this.#fresh = token;
    this.#keys = null;
    this.#id = null;
    this.#credential = null;
    this.#proved = false;
  }

  /** Drops the keys in this browser. */
  #forget(reason: SignedOutReason): void {
    this.#generation++;
    clearTimeout(this.#timer);
    const id = this.#keys?.id ?? this.#id;
    this.#fresh = null;
    this.#keys = null;
    this.#id = null;
    this.#credential = null;
    this.#credentialRun = null;
    this.#refusedRun = null;
    this.#proved = false;
    this.#downSince = null;
    this.#attempt = 0;
    this.#remove();
    if (id !== null) {
      this.#removeKeys(id);
    }
    this.#set({ kind: "signedOut", reason });
  }

  /** Follows another tab of the workbench that signed in or out. */
  #onStorage(event: Pick<StorageEvent, "key" | "newValue">): void {
    if (event.key !== null && event.key !== SESSION_KEY) {
      return;
    }
    const value = event.key === null ? null : event.newValue;
    if (value === this.#id) {
      return;
    }
    clearTimeout(this.#timer);
    if (value === null || value === "") {
      this.#generation++;
      this.#fresh = null;
      this.#keys = null;
      this.#id = null;
      this.#credential = null;
      this.#proved = false;
      this.#set({ kind: "signedOut", reason: "none" });
      return;
    }
    if (isSessionId(value)) {
      this.#generation++;
      this.#fresh = null;
      this.#keys = null;
      this.#id = value;
      this.#credential = null;
      this.#proved = false;
    } else {
      this.#adoptFresh(value);
    }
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

  /** Removes the keys of a session from the key store. A failure changes nothing: the session is over here. */
  #removeKeys(id: string): void {
    void Promise.resolve()
      .then(() => this.#env.keys.remove(id))
      .catch(() => undefined);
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

  #write(id: string): void {
    try {
      this.#env.storage().setItem(SESSION_KEY, id);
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
