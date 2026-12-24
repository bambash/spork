// The event stream of the daemon (docs/design.md 2.4): one connection for the
// whole workbench, read with fetch so the session credential travels in a header.
//
// While the page is shown, the stream stays open: it is how the page sees the
// daemon end. A page that the browser puts away, or a tab hidden for a while,
// pauses the stream (pageLife.ts), because a browser allows six connections
// to one origin for all its tabs together. The stream is not a use of the
// session, so it does not keep a session alive; a reconnect that the daemon
// refuses with 401 makes the session prove itself again, through the client.

import { pauseBefore } from "./backoff";
import type { ApiClient } from "./client";
import { ApiError, isAbort, NotSignedInError } from "./errors";
import type { SessionState } from "./session";
import { SseParser, type ServerEvent } from "./sse";
import { TopicHello, TopicLagged, type EventEnvelope } from "./types.gen";

/** The heartbeat of the daemon is 15 s. Silence for this long is a break, in milliseconds. */
export const SILENCE_MS = 35_000;

/** The state of the stream, for the masthead. */
export type StreamStatus =
  /** No session, so no stream. */
  | "off"
  /** The first connection of this session is under way. */
  | "connecting"
  /** The stream is open and its hello came. */
  | "open"
  /** The stream broke, and the page tries again. Events can be missed meanwhile. */
  | "down";

/** The part of the session that the stream uses. */
export interface StreamSession {
  readonly client: ApiClient;
  getState(): SessionState;
  subscribe(listener: () => void): () => void;
  /** The stream broke: the proof must be asked for again. */
  lost(): void;
  /** Asks the daemon for the proof again at once. */
  retry(): void;
}

/** Called for each event of a topic. */
export type TopicListener = (event: EventEnvelope) => void;

function isEnvelope(value: unknown): value is EventEnvelope {
  return (
    typeof value === "object" &&
    value !== null &&
    typeof (value as Record<string, unknown>)["topic"] === "string" &&
    typeof (value as Record<string, unknown>)["time"] === "string" &&
    "data" in value
  );
}

/** The one event stream of the workbench. */
export class EventStream {
  readonly #session: StreamSession;
  readonly #random: () => number;
  readonly #silenceMs: number;

  #status: StreamStatus = "off";
  readonly #statusListeners = new Set<() => void>();
  readonly #topics = new Map<string, Set<TopicListener>>();
  readonly #missedListeners = new Set<() => void>();

  #controller: AbortController | null = null;
  #retryTimer: ReturnType<typeof setTimeout> | undefined;
  #silenceTimer: ReturnType<typeof setTimeout> | undefined;
  #attempt = 0;
  /** A hello came under this session, so the next one follows a break. */
  #helloSeen = false;
  #stopSession: (() => void) | null = null;
  /** The page is put away or hidden: the stream stays closed until resume. */
  #paused = false;

  constructor(session: StreamSession, options: { random?: () => number; silenceMs?: number } = {}) {
    this.#session = session;
    this.#random = options.random ?? Math.random;
    this.#silenceMs = options.silenceMs ?? SILENCE_MS;
  }

  /** Follows the session: the stream opens once the session is proved, and ends with it. */
  start(): void {
    if (this.#stopSession) {
      return;
    }
    this.#stopSession = this.#session.subscribe(() => this.#follow());
    this.#follow();
  }

  /** Closes the stream and stops following the session. */
  stop(): void {
    this.#stopSession?.();
    this.#stopSession = null;
    this.#paused = false;
    this.#close();
    this.#setStatus("off");
  }

  /**
   * Closes the stream while the page is put away or hidden, and frees its
   * connection. The stream keeps following the session. Events of the pause
   * are missed, so the hello after resume tells the onMissed listeners.
   */
  pause(): void {
    if (this.#paused) {
      return;
    }
    this.#paused = true;
    if (this.#status !== "off") {
      this.#helloSeen = true;
    }
    this.#close();
    this.#attempt = 0;
    this.#setStatus("off");
  }

  /**
   * Opens the stream again after a pause. The daemon may have changed
   * meanwhile, so the session proves it again before the token travels.
   */
  resume(): void {
    if (!this.#paused) {
      return;
    }
    this.#paused = false;
    if (this.#stopSession === null) {
      return;
    }
    if (this.#session.getState().kind === "signedIn") {
      this.#session.lost();
      this.#session.retry();
    }
    this.#follow();
  }

  /** Returns the state of the stream. */
  status(): StreamStatus {
    return this.#status;
  }

  /** Calls the listener after each change of the state. Returns the removal. */
  onStatus(listener: () => void): () => void {
    this.#statusListeners.add(listener);
    return () => this.#statusListeners.delete(listener);
  }

  /** Calls the listener for each event of the topic. Returns the removal. */
  subscribe(topic: string, listener: TopicListener): () => void {
    let set = this.#topics.get(topic);
    if (!set) {
      set = new Set();
      this.#topics.set(topic, set);
    }
    set.add(listener);
    return () => {
      set.delete(listener);
    };
  }

  /**
   * Calls the listener when events may have been missed: the daemon said
   * "lagged", or the stream opened again after a break. What the page holds
   * must then be read again.
   */
  onMissed(listener: () => void): () => void {
    this.#missedListeners.add(listener);
    return () => this.#missedListeners.delete(listener);
  }

  #follow(): void {
    const state = this.#session.getState();
    if (state.kind !== "signedIn") {
      // The stream ends with its session.
      this.#close();
      this.#attempt = 0;
      // A daemon that comes back after a pause gets a hello that marks the
      // events missed meanwhile. A new session starts clean.
      if (state.kind === "signedOut") {
        this.#helloSeen = false;
      }
      this.#setStatus("off");
      return;
    }
    if (state.proved && this.#status === "off" && !this.#paused) {
      this.#setStatus("connecting");
      void this.#connect();
    }
  }

  #close(): void {
    clearTimeout(this.#retryTimer);
    clearTimeout(this.#silenceTimer);
    const controller = this.#controller;
    this.#controller = null;
    controller?.abort();
  }

  async #connect(): Promise<void> {
    const controller = new AbortController();
    this.#controller = controller;
    let silent = false;
    const arm = (): void => {
      clearTimeout(this.#silenceTimer);
      this.#silenceTimer = setTimeout(() => {
        silent = true;
        controller.abort();
      }, this.#silenceMs);
    };
    let refused = false;
    try {
      const response = await this.#session.client.stream("events", { signal: controller.signal });
      const body = response.body;
      if (!body) {
        throw new Error("The event stream has no body.");
      }
      const reader = body.getReader();
      controller.signal.addEventListener("abort", () => {
        void reader.cancel().catch(() => {});
      });
      const parser = new SseParser((event) => this.#event(event));
      arm();
      for (;;) {
        const { done, value } = await reader.read();
        if (done) {
          break;
        }
        arm();
        parser.push(value);
      }
    } catch (error) {
      if (this.#controller !== controller) {
        // The stream was closed on purpose.
        return;
      }
      if (isAbort(error) && !silent) {
        return;
      }
      // An answer of the error shape came from a proved daemon: the proof
      // holds. A 401 has made the session prove itself again already.
      refused = error instanceof ApiError || error instanceof NotSignedInError;
    } finally {
      clearTimeout(this.#silenceTimer);
    }
    if (this.#controller !== controller) {
      return;
    }
    this.#controller = null;
    this.#broken(refused);
  }

  /** The stream ended or broke. The session checks the daemon again, and the stream comes back after a pause. */
  #broken(refused: boolean): void {
    if (this.#session.getState().kind !== "signedIn") {
      this.#follow();
      return;
    }
    this.#setStatus("down");
    if (!refused) {
      this.#session.lost();
    }
    const pause = pauseBefore(this.#attempt, this.#random());
    this.#attempt++;
    clearTimeout(this.#retryTimer);
    this.#retryTimer = setTimeout(() => {
      if (this.#session.getState().kind === "signedIn" && this.#controller === null && !this.#paused) {
        void this.#connect();
      }
    }, pause);
  }

  #event(event: ServerEvent): void {
    let envelope: unknown;
    try {
      envelope = JSON.parse(event.data);
    } catch {
      return;
    }
    if (!isEnvelope(envelope) || envelope.topic !== event.type) {
      return;
    }
    if (envelope.topic === TopicHello) {
      this.#attempt = 0;
      const afterBreak = this.#helloSeen;
      this.#helloSeen = true;
      this.#setStatus("open");
      if (afterBreak) {
        this.#missed();
      }
    } else if (envelope.topic === TopicLagged) {
      this.#missed();
    }
    for (const listener of [...(this.#topics.get(envelope.topic) ?? [])]) {
      listener(envelope);
    }
  }

  #missed(): void {
    for (const listener of [...this.#missedListeners]) {
      listener();
    }
  }

  #setStatus(status: StreamStatus): void {
    if (this.#status === status) {
      return;
    }
    this.#status = status;
    for (const listener of [...this.#statusListeners]) {
      listener();
    }
  }
}
