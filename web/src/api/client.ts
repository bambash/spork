// The client of the control API: one typed function for every request under
// /api/v1. It is the only code of the workbench that calls fetch.
//
// A request with the session credential passes one gate (the Gate below,
// which the session implements). The gate lets the credential out only while
// the session is proved, and the client calls fetch in the same turn as the
// gate, so no state can change between the check and the request. The client
// remembers the header that each answer was sent with, so the gate can tell
// a refusal of its own credential from a late refusal of an older one.

import { CodeUnauthorized, type ErrorBody } from "./types.gen";
import { routes, type Operations } from "./routes.gen";
import { abortError, ApiError, isAbort, NoAnswerError, NotSignedInError, UnexpectedAnswerError } from "./errors";

/** The prefix of every route of the control API. */
export const API_PREFIX = "/api/v1";

/** The part of the session that the client needs. The session implements it. */
export interface Gate {
  /**
   * Resolves when the session is proved. Rejects with NotSignedInError when
   * there is no session, and with NoAnswerError when the proof does not
   * come in time.
   */
  whenProved(signal?: AbortSignal): Promise<void>;
  /**
   * Writes the Authorization header and returns true, but only while the
   * session is proved. It writes nothing else.
   */
  authorize(headers: Headers): boolean;
  /** Reports whether the text holds a secret of the session: the token or a login code. */
  mentions(text: string): boolean;
  /** A request with the token got no answer, or an answer that Spork does not send. */
  lost(): void;
  /**
   * A route refused the credential that the request sent, with the header
   * value `sent`. The session decides whether that credential is still its
   * own, and what the refusal means.
   */
  refused(sent: string): void;
}

/** The fetch function. Tests give their own. */
export type Fetch = (input: string, init: RequestInit) => Promise<Response>;

/** Options of one request. */
export interface RequestOptions {
  /** The body, sent as JSON. */
  readonly body?: unknown;
  /** Query parameters. Never a secret: the client refuses an address that holds one. */
  readonly query?: Readonly<Record<string, string>>;
  readonly signal?: AbortSignal | undefined;
  /**
   * False for the two open routes, the ping and the exchange of a login
   * code: they go out without the token and without the gate.
   */
  readonly auth?: boolean;
  /** Ends the wait for the answer after this many milliseconds, with NoAnswerError. */
  readonly timeoutMs?: number;
}

/** The method of a request. */
export type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

/** The parts of a request that the description names. */
type Part = "params" | "query" | "body" | "auth";

/** The operation ID of a route that answers with a stream. */
export type StreamId = {
  [K in keyof Operations]: Operations[K] extends { stream: true } ? K : never;
}[keyof Operations];

/** The operation ID of a route that answers with JSON or with no body. */
export type CallId = Exclude<keyof Operations, StreamId>;

/** The members of a union of types, as one intersection. */
type UnionToIntersection<U> = (U extends unknown ? (value: U) => void : never) extends (value: infer I) => void
  ? I
  : never;

/** What a call of one route takes. A part that the route does not have is refused. */
type OneCallOptions<K extends CallId> = Readonly<Pick<Operations[K], Extract<keyof Operations[K], Part>>> & {
  readonly [P in Exclude<Part, keyof Operations[K]>]?: never;
} & Pick<RequestOptions, "signal" | "timeoutMs">;

/**
 * What a call takes. For a union of IDs, the call needs what every member
 * needs, so that a union that holds a route with a required part is refused
 * without that part.
 */
export type CallOptions<K extends CallId> = UnionToIntersection<K extends CallId ? OneCallOptions<K> : never>;

/** The options can be left out only when the route needs none. */
type CallArguments<K extends CallId> =
  Record<never, never> extends CallOptions<K> ? [options?: CallOptions<K>] : [options: CallOptions<K>];

/** The parts of a stream that the description names. */
type StreamPart = "params" | "query" | "body";

/** What a stream of one route takes. A part that the route does not have is refused. */
type OneStreamOptions<K extends StreamId> = Readonly<Pick<Operations[K], Extract<keyof Operations[K], StreamPart>>> & {
  readonly [P in Exclude<StreamPart, keyof Operations[K]>]?: never;
} & { readonly signal: AbortSignal };

/** What a stream takes, with the same rule for a union of IDs as CallOptions. */
export type StreamOptions<K extends StreamId> = UnionToIntersection<K extends StreamId ? OneStreamOptions<K> : never>;

type QueryValues = Readonly<Record<string, string | number | boolean | undefined>>;

/** The options of any call, without the types of its route. */
interface AnyOptions extends Omit<RequestOptions, "query"> {
  readonly params?: Readonly<Record<string, string>>;
  readonly query?: QueryValues;
}

/** The options of any stream, without the types of its route. */
interface AnyStreamOptions {
  readonly params?: Readonly<Record<string, string>>;
  readonly query?: QueryValues;
  readonly body?: unknown;
  readonly signal: AbortSignal;
}

/** Returns the method and the path of a route, with its parameters escaped. */
function routeOf(id: keyof Operations, params: Readonly<Record<string, string>> = {}): readonly [Method, string] {
  const [method, template] = routes[id].split(" ") as [Method, string];
  const path = template.replace(/\{(\w+)\}/g, (_, name: string) => {
    const value = params[name];
    if (value === undefined) {
      throw new Error(`The route ${id} needs the parameter ${name}.`);
    }
    return encodeURIComponent(value);
  });
  return [method, path];
}

/** Returns the query as text. A value that is undefined is left out. */
function textOf(query: QueryValues): Record<string, string> {
  return Object.fromEntries(
    Object.entries(query)
      .filter(([, value]) => value !== undefined)
      .map(([name, value]) => [name, String(value)]),
  );
}

function isErrorBody(value: unknown): value is ErrorBody {
  if (typeof value !== "object" || value === null || !("error" in value)) {
    return false;
  }
  const info: unknown = value.error;
  return (
    typeof info === "object" &&
    info !== null &&
    "code" in info &&
    typeof info.code === "string" &&
    "message" in info &&
    typeof info.message === "string"
  );
}

/** Returns the message of an error in the shape of the OpenAI API, or null. */
function relayedMessage(value: unknown): string | null {
  if (typeof value !== "object" || value === null || !("error" in value)) {
    return null;
  }
  const info: unknown = value.error;
  return typeof info === "object" && info !== null && "message" in info && typeof info.message === "string"
    ? info.message
    : null;
}

function detailOf(body: ErrorBody): Readonly<Record<string, unknown>> {
  const { detail } = body.error;
  return typeof detail === "object" && detail !== null ? detail : {};
}

/** The client of the control API. */
export class ApiClient {
  readonly #gate: Gate;
  readonly #fetch: Fetch;
  /** The Authorization header that each answer was sent with, for the answers that carried one. */
  readonly #sent = new WeakMap<Response, string>();

  constructor(gate: Gate, fetchFn: Fetch) {
    this.#gate = gate;
    this.#fetch = fetchFn;
  }

  /**
   * Sends one request and returns the JSON of the answer, or undefined for
   * an answer without a body. It never sends a request twice.
   *
   * @param path The path under /api/v1, such as "/meta".
   * @throws ApiError for an answer with the error shape. A 401 on a route
   *   with the token also ends the session in this browser.
   * @throws NoAnswerError when no answer came.
   * @throws UnexpectedAnswerError when the answer is not one of Spork.
   * @throws NotSignedInError when the route needs a session and there is none.
   * @throws DOMException with the name AbortError when the signal stopped it.
   */
  async request<T>(method: Method, path: string, options: RequestOptions = {}): Promise<T> {
    const response = await this.#send(method, path, options, "application/json");
    return (await this.#read(response, options.auth ?? true)) as T;
  }

  /**
   * Calls a route by its operation ID. The types of its parameters, its body
   * and its answer come from the Go routes. It fails as request does.
   */
  call<K extends CallId>(id: K, ...[options]: CallArguments<K>): Promise<Operations[K]["answer"]> {
    const { params, query, ...rest }: AnyOptions = options ?? {};
    // Not async: the request starts in this turn, as it does when request is
    // called directly. A missing parameter is a rejection, not a throw.
    try {
      const [method, path] = routeOf(id, params);
      return this.request<Operations[K]["answer"]>(
        method,
        path,
        query === undefined ? rest : { ...rest, query: textOf(query) },
      );
    } catch (error) {
      return Promise.reject(error);
    }
  }

  /** Opens the stream of a route by its operation ID. It fails as openStream (GET) and postStream (POST) do. */
  stream<K extends StreamId>(id: K, options: StreamOptions<K>): Promise<Response> {
    const { params, query, body, signal } = options as AnyStreamOptions;
    try {
      const [method, path] = routeOf(id, params);
      const text = query === undefined ? undefined : textOf(query);
      return method === "GET"
        ? this.openStream(path, signal, text)
        : this.postStream(path, body, signal, text);
    } catch (error) {
      return Promise.reject(error);
    }
  }

  /**
   * Opens a stream with the token, for the event stream. It returns the
   * answer when its status is 200, and reads any other answer as request
   * does.
   */
  async openStream(path: string, signal: AbortSignal, query?: Readonly<Record<string, string>>): Promise<Response> {
    const response = await this.#send("GET", path, query === undefined ? { signal } : { signal, query }, "text/event-stream");
    const type = response.headers.get("Content-Type") ?? "";
    if (response.status === 200 && response.body && type.startsWith("text/event-stream")) {
      return response;
    }
    if (response.ok) {
      // A success without a stream is no answer of Spork.
      void response.body?.cancel().catch(() => {});
      throw this.#unexpected(response.status, true);
    }
    await this.#read(response, true);
    throw this.#unexpected(response.status, true);
  }

  /**
   * Sends a POST with the token and returns the answer as a stream of
   * server-sent events, for the chat route. The route passes on the answer
   * of an engine, so an error can come in the shape of the OpenAI API as
   * well as in the error shape of Spork.
   *
   * @throws ApiError for an error answer in either shape. Its code is empty
   *   when the answer names none.
   * @throws UnexpectedAnswerError for any other answer.
   * @throws NoAnswerError, NotSignedInError and the AbortError as request does.
   */
  async postStream(
    path: string,
    body: unknown,
    signal: AbortSignal,
    query?: Readonly<Record<string, string>>,
  ): Promise<Response> {
    const response = await this.#send(
      "POST",
      path,
      query === undefined ? { body, signal } : { body, signal, query },
      "text/event-stream",
    );
    const type = response.headers.get("Content-Type") ?? "";
    if (response.status === 200 && response.body && type.startsWith("text/event-stream")) {
      return response;
    }
    throw await this.#readRelayed(response);
  }

  async #send(method: Method, path: string, options: RequestOptions, accept: string): Promise<Response> {
    const auth = options.auth ?? true;
    const { signal } = options;
    const address = addressOf(path, options.query);
    const headers = new Headers({ Accept: accept });
    let body: string | null = null;
    if (options.body !== undefined) {
      headers.set("Content-Type", "application/json");
      body = JSON.stringify(options.body);
    }
    if (signal?.aborted) {
      throw abortError();
    }
    if (auth) {
      await this.#gate.whenProved(signal);
      if (signal?.aborted) {
        throw abortError();
      }
    }
    // The token travels in the header and nowhere else. An address that
    // holds a secret is a mistake of the caller, and it never leaves.
    if (this.#gate.mentions(address)) {
      throw new Error("The workbench refused to send a request: its address holds a secret.");
    }
    if (auth && !this.#gate.authorize(headers)) {
      throw new NotSignedInError();
    }

    // The fetch runs on its own controller, so the timeout and the signal of
    // the caller can each end it, and the client knows which one did.
    const controller = new AbortController();
    const onAbort = (): void => controller.abort();
    signal?.addEventListener("abort", onAbort);
    let timedOut = false;
    const timer =
      options.timeoutMs === undefined
        ? undefined
        : setTimeout(() => {
            timedOut = true;
            controller.abort();
          }, options.timeoutMs);
    try {
      const response = await this.#fetch(address, {
        method,
        headers,
        body,
        signal: controller.signal,
        cache: "no-store",
        credentials: "omit",
        // A redirect could carry the header to another address.
        redirect: "error",
        referrerPolicy: "no-referrer",
      });
      const sent = headers.get("Authorization");
      if (sent !== null) {
        this.#sent.set(response, sent);
      }
      return response;
    } catch {
      // The text of the browser's error is not kept: it can name the address.
      if (signal?.aborted && !timedOut) {
        throw abortError();
      }
      if (auth) {
        this.#gate.lost();
      }
      throw new NoAnswerError();
    } finally {
      clearTimeout(timer);
      signal?.removeEventListener("abort", onAbort);
    }
  }

  async #read(response: Response, auth: boolean): Promise<unknown> {
    let text: string;
    try {
      text = await response.text();
    } catch (error) {
      if (isAbort(error)) {
        throw abortError();
      }
      if (auth) {
        this.#gate.lost();
      }
      throw new NoAnswerError();
    }
    if (response.ok && text === "") {
      return undefined;
    }
    let value: unknown;
    try {
      value = JSON.parse(text);
    } catch {
      throw this.#unexpected(response.status, auth);
    }
    if (response.ok) {
      return value;
    }
    if (!isErrorBody(value)) {
      throw this.#unexpected(response.status, auth);
    }
    if (response.status === 401 && auth) {
      this.#gate.refused(this.#sent.get(response) ?? "");
    }
    throw new ApiError(response.status, value.error.code, value.error.message, detailOf(value));
  }

  // Reads an answer that is not a stream from a route that passes on the
  // answers of an engine. Such an answer can be an engine's own, so an
  // answer that is not JSON says nothing about the program at this address,
  // and the proof is not asked for again.
  async #readRelayed(response: Response): Promise<Error> {
    let text: string;
    try {
      text = await response.text();
    } catch (error) {
      if (isAbort(error)) {
        return abortError();
      }
      this.#gate.lost();
      return new NoAnswerError();
    }
    let value: unknown;
    try {
      value = JSON.parse(text);
    } catch {
      return new UnexpectedAnswerError(response.status);
    }
    if (isErrorBody(value)) {
      if (response.status === 401 && value.error.code === CodeUnauthorized) {
        this.#gate.refused(this.#sent.get(response) ?? "");
      }
      return new ApiError(response.status, value.error.code, value.error.message, detailOf(value));
    }
    const message = relayedMessage(value);
    if (message !== null && !response.ok) {
      return new ApiError(response.status, "", message, {});
    }
    return new UnexpectedAnswerError(response.status);
  }

  #unexpected(status: number, auth: boolean): UnexpectedAnswerError {
    // Spork always answers in JSON. Another answer means that something
    // else answers at this address, so the proof must be asked for again.
    if (auth) {
      this.#gate.lost();
    }
    return new UnexpectedAnswerError(status);
  }
}

/** Returns the address of a route under /api/v1, with its query. */
export function addressOf(path: string, query?: Readonly<Record<string, string>>): string {
  if (!path.startsWith("/") || path.startsWith("//") || path.includes("?") || path.includes("#")) {
    throw new Error("A path of the control API starts with one slash and holds no query and no fragment.");
  }
  const search = query ? new URLSearchParams(query).toString() : "";
  return `${API_PREFIX}${path}${search ? `?${search}` : ""}`;
}
