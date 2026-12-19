// The errors of the client. Every message is a fixed text of the workbench.
// The text of a foreign error (fetch, JSON, storage, crypto) is never copied
// into one, because it can quote an address or a body, and the failure pages
// show the message of an error as it is.

/** The daemon answered with the error shape (docs/design.md 2.4). */
export class ApiError extends Error {
  override readonly name = "ApiError";
  /** The HTTP status. */
  readonly status: number;
  /** The stable code, such as "not_available". */
  readonly code: string;
  /** Values that belong to the code. */
  readonly detail: Readonly<Record<string, unknown>>;

  constructor(status: number, code: string, message: string, detail: Readonly<Record<string, unknown>>) {
    // The message of the daemon is for people, and it holds no secret: the
    // daemon never puts a token into an answer of the error shape.
    super(message);
    this.status = status;
    this.code = code;
    this.detail = detail;
  }
}

/** The request got no answer: nothing listens, the connection broke, or the wait ran out. */
export class NoAnswerError extends Error {
  override readonly name = "NoAnswerError";
  constructor() {
    super("Spork did not answer.");
  }
}

/** An answer came, but it is not an answer of Spork: not JSON, or not the shape of the route. */
export class UnexpectedAnswerError extends Error {
  override readonly name = "UnexpectedAnswerError";
  /** The HTTP status of the answer. */
  readonly status: number;
  constructor(status: number) {
    super(`The answer to a request was not what Spork sends (HTTP ${status}).`);
    this.status = status;
  }
}

/** The request needs a session, and this browser has none that is proved. */
export class NotSignedInError extends Error {
  override readonly name = "NotSignedInError";
  constructor() {
    super("The workbench is not signed in.");
  }
}

/** The caller stopped the request with its AbortSignal. */
export function abortError(): DOMException {
  return new DOMException("The request was stopped.", "AbortError");
}

/** Reports whether an error is the end of a request that its caller stopped. */
export function isAbort(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}
