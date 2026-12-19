// A stand-in for the daemon in tests: the routes that the workbench uses
// today, with sessions, login codes, the session proof and the event stream.
// It answers as internal/api does, and it can act as a daemon that is gone
// or as another program on the port.

import { base64url, fromBase64url, proofMessage, sessionDigest, sessionId, sessionKey } from "../api/proof";
import type { Meta } from "../api/types.gen";
import { markSecret } from "./fetchLog";

const subtle = globalThis.crypto.subtle;

/** The host that the fake daemon proves for, as the Host header of a build would be. */
export const FAKE_HOST = "127.0.0.1:7776";

/** The meta of the fake daemon. Invented values. */
export const fakeMeta: Meta = {
  version: "0.9.0",
  commit: "",
  demo: true,
  control_port: 7776,
  gateway_port: 7777,
  home: "/home/sample/.spork",
  features: ["daemon", "events"],
};

/** How the fake daemon behaves. A test changes it at any time. */
export type FakeMode =
  /** It answers as Spork. */
  | "spork"
  /** Nothing listens: every request fails without an answer. */
  | "down"
  /** Another program answers the ping with a proof that does not fit. */
  | "impostor"
  /** Another program answers with a page that is not JSON. */
  | "html";

function json(status: number, value: unknown): Response {
  return new Response(JSON.stringify(value), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function error(status: number, code: string, message: string): Response {
  const response = json(status, { error: { code, message, detail: {} } });
  if (status === 401) {
    response.headers.set("WWW-Authenticate", "Bearer");
  }
  return response;
}

function randomText(): string {
  return base64url(globalThis.crypto.getRandomValues(new Uint8Array(32)));
}

/** The fake daemon. Give its fetch to setFetchHandler or to createApi. */
export class FakeDaemon {
  mode: FakeMode = "spork";
  meta: Meta = fakeMeta;
  /** Set to answer the event stream with 503, as a daemon without the stream. */
  refuseStream = false;
  /** The host for which the daemon proves. */
  host = FAKE_HOST;
  /** The tokens of the sessions that the daemon knows. */
  readonly sessions = new Set<string>();
  readonly #codes = new Set<string>();
  readonly #streams = new Set<ReadableStreamDefaultController<Uint8Array>>();
  readonly #encoder = new TextEncoder();

  /** Makes a login code, as `spork open` would. */
  newCode(): string {
    const code = randomText();
    markSecret(code);
    this.#codes.add(code);
    return code;
  }

  /** Makes a session, as a sign-in in another browser would, and returns its token. */
  newSession(): string {
    const token = randomText();
    markSecret(token);
    this.sessions.add(token);
    return token;
  }

  /** Writes raw text to every open stream. */
  write(text: string): void {
    const bytes = this.#encoder.encode(text);
    for (const stream of this.#streams) {
      stream.enqueue(bytes);
    }
  }

  /** Sends one event to every open stream. */
  publish(topic: string, data: unknown): void {
    this.write(`event: ${topic}\ndata: ${JSON.stringify({ topic, time: "2026-01-01T00:00:00Z", data })}\n\n`);
  }

  /** Ends every open stream, as a daemon that stops. */
  closeStreams(): void {
    for (const stream of this.#streams) {
      stream.close();
    }
    this.#streams.clear();
  }

  /** The number of open streams. */
  get openStreams(): number {
    return this.#streams.size;
  }

  /** The fetch function of the fake daemon. */
  readonly fetch = async (input: string, init: RequestInit): Promise<Response> => {
    // An answer never comes in the same turn as the request.
    await Promise.resolve();
    if (init.signal?.aborted) {
      throw new DOMException("aborted", "AbortError");
    }
    if (this.mode === "down") {
      throw new TypeError("Failed to fetch");
    }
    if (this.mode === "html") {
      return new Response("<!doctype html><title>Another program</title>", {
        status: 200,
        headers: { "Content-Type": "text/html" },
      });
    }
    const url = new URL(input, "http://workbench.invalid");
    const route = `${init.method ?? "GET"} ${url.pathname}`;
    const headers = new Headers(init.headers);
    const bearer = /^Bearer (.+)$/.exec(headers.get("Authorization") ?? "")?.[1] ?? null;

    switch (route) {
      case "GET /api/v1/ping":
        return this.#ping(url.searchParams);
      case "POST /api/v1/auth/session": {
        const body = JSON.parse(typeof init.body === "string" ? init.body : "{}") as { code?: string };
        if (!body.code || !this.#codes.delete(body.code)) {
          return error(401, "invalid_login_code", "This login code does not work.");
        }
        const token = this.newSession();
        return json(200, { token, expires_at: "2026-04-01T00:00:00Z" });
      }
    }
    if (bearer === null || !this.sessions.has(bearer)) {
      return error(401, "unauthorized", "This request has no valid sign-in.");
    }
    switch (route) {
      case "POST /api/v1/auth/logout":
        this.sessions.delete(bearer);
        return new Response(null, { status: 204 });
      case "GET /api/v1/meta":
        return json(200, this.meta);
      case "GET /api/v1/events":
        if (this.refuseStream) {
          return error(503, "not_available", "This Spork runs without the service that this route needs: events.");
        }
        return this.#events(init.signal ?? undefined);
      default:
        return error(404, "not_found", "The admin API has no such route.");
    }
  };

  async #ping(query: URLSearchParams): Promise<Response> {
    const challenge = query.get("challenge");
    const answer: Record<string, string> = { app: "spork" };
    if (challenge !== null) {
      if (!fromBase64url(challenge, 32)) {
        return error(400, "invalid_request", "The challenge parameter must hold 32 random bytes.");
      }
      answer["proof"] = "not-checked-by-the-workbench";
      const id = query.get("session");
      for (const token of this.sessions) {
        const digest = await sessionDigest(subtle, token);
        if ((await sessionId(subtle, digest)) !== id) {
          continue;
        }
        const key = await sessionKey(subtle, digest);
        // Another program cannot make the proof. It sends one for another host.
        const host = this.mode === "impostor" ? "127.0.0.1:1" : this.host;
        answer["session_proof"] = base64url(
          new Uint8Array(await subtle.sign("HMAC", key, proofMessage(challenge, host))),
        );
      }
    }
    return json(200, answer);
  }

  #events(signal: AbortSignal | undefined): Response {
    let mine: ReadableStreamDefaultController<Uint8Array> | null = null;
    const body = new ReadableStream<Uint8Array>({
      start: (controller) => {
        mine = controller;
        this.#streams.add(controller);
        controller.enqueue(
          this.#encoder.encode(
            `event: hello\ndata: ${JSON.stringify({ topic: "hello", time: "2026-01-01T00:00:00Z", data: { version: this.meta.version } })}\n\n`,
          ),
        );
      },
      cancel: () => {
        if (mine) {
          this.#streams.delete(mine);
        }
      },
    });
    signal?.addEventListener("abort", () => {
      if (mine && this.#streams.delete(mine)) {
        mine.error(new DOMException("aborted", "AbortError"));
      }
    });
    return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
  }
}
