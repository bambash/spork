import { afterEach, describe, expect, test, vi } from "vitest";

import { fetchCalls, markSecret, recordingFetch, setFetchHandler } from "../test/fetchLog";
import { addressOf, ApiClient, type Fetch, type Gate } from "./client";
import { ApiError, NoAnswerError, NotSignedInError, UnexpectedAnswerError } from "./errors";

const TOKEN = "fixture-session-token-of-the-client-tests";

/** A gate that the test opens and closes by hand. */
class FakeGate implements Gate {
  proved = false;
  lost = vi.fn();
  refused = vi.fn();
  #waiting: (() => void)[] = [];

  whenProved(): Promise<void> {
    if (this.proved) {
      return Promise.resolve();
    }
    return new Promise((resolve) => this.#waiting.push(resolve));
  }

  prove(): void {
    this.proved = true;
    for (const resolve of this.#waiting.splice(0)) {
      resolve();
    }
  }

  authorize(headers: Headers): boolean {
    if (!this.proved) {
      return false;
    }
    headers.set("Authorization", `Bearer ${TOKEN}`);
    return true;
  }

  mentions(text: string): boolean {
    return text.includes(TOKEN);
  }
}

function setup(handler: Fetch, proved = true) {
  markSecret(TOKEN);
  setFetchHandler(handler);
  const gate = new FakeGate();
  gate.proved = proved;
  return { gate, client: new ApiClient(gate, recordingFetch) };
}

function json(status: number, value: unknown): Response {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}

afterEach(() => {
  vi.useRealTimers();
});

describe("ApiClient.request", () => {
  test("sends JSON under /api/v1 with the token in the header, and reads JSON", async () => {
    const { client } = setup(async () => json(200, { version: "0.9.0" }));
    await expect(client.request("POST", "/thing", { body: { a: 1 }, query: { q: "x" } })).resolves.toEqual({
      version: "0.9.0",
    });
    const [call] = fetchCalls();
    expect(call?.url).toBe("/api/v1/thing?q=x");
    expect(call?.method).toBe("POST");
    expect(call?.headers.get("Authorization")).toBe(`Bearer ${TOKEN}`);
    expect(call?.headers.get("Content-Type")).toBe("application/json");
    expect(call?.body).toBe('{"a":1}');
  });

  test("returns undefined for an answer without a body", async () => {
    const { client } = setup(async () => new Response(null, { status: 204 }));
    await expect(client.request("POST", "/auth/logout")).resolves.toBeUndefined();
  });

  test("turns the error shape into an ApiError", async () => {
    const { client, gate } = setup(async () =>
      json(503, { error: { code: "not_available", message: "No such service.", detail: { feature: "fleet" } } }),
    );
    const error = await client.request("GET", "/fleet").catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 503, code: "not_available", message: "No such service.", detail: { feature: "fleet" } });
    expect(gate.lost).not.toHaveBeenCalled();
    expect(gate.refused).not.toHaveBeenCalled();
  });

  test("reads an answer that is not JSON as an answer of another program", async () => {
    const { client, gate } = setup(async () => new Response("<html>", { status: 200 }));
    await expect(client.request("GET", "/meta")).rejects.toBeInstanceOf(UnexpectedAnswerError);
    expect(gate.lost).toHaveBeenCalledTimes(1);
  });

  test("reads an error without the error shape as an answer of another program", async () => {
    const { client, gate } = setup(async () => json(500, { message: "no" }));
    await expect(client.request("GET", "/meta")).rejects.toBeInstanceOf(UnexpectedAnswerError);
    expect(gate.lost).toHaveBeenCalledTimes(1);
  });

  test("reports no answer with its own error, without the text of the browser", async () => {
    const { client, gate } = setup(() => Promise.reject(new TypeError(`Failed to fetch /api/v1/x?t=${TOKEN}`)));
    const error = await client.request("GET", "/meta").catch((e: unknown) => e);
    expect(error).toBeInstanceOf(NoAnswerError);
    expect(String((error as Error).message)).not.toContain(TOKEN);
    expect((error as Error).cause).toBeUndefined();
    expect(gate.lost).toHaveBeenCalledTimes(1);
  });

  test("ends the session in this browser on a 401", async () => {
    const { client, gate } = setup(async () => json(401, { error: { code: "unauthorized", message: "No.", detail: {} } }));
    await expect(client.request("GET", "/meta")).rejects.toMatchObject({ status: 401, code: "unauthorized" });
    expect(gate.refused).toHaveBeenCalledTimes(1);
  });

  test("keeps the session on a 401 of an open route: the exchange of a wrong code", async () => {
    const { client, gate } = setup(async () =>
      json(401, { error: { code: "invalid_login_code", message: "No.", detail: {} } }),
    );
    await expect(client.request("POST", "/auth/session", { auth: false, body: { code: "x" } })).rejects.toMatchObject({
      code: "invalid_login_code",
    });
    expect(gate.refused).not.toHaveBeenCalled();
    expect(fetchCalls()[0]?.headers.has("Authorization")).toBe(false);
  });

  test("stops at the signal of the caller, and the proof still holds", async () => {
    const { client, gate } = setup(
      (_input, init) =>
        new Promise((_resolve, reject) => {
          init.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
        }),
    );
    const controller = new AbortController();
    const pending = client.request("GET", "/meta", { signal: controller.signal });
    await vi.waitFor(() => expect(fetchCalls()).toHaveLength(1));
    controller.abort();
    await expect(pending).rejects.toMatchObject({ name: "AbortError" });
    expect(gate.lost).not.toHaveBeenCalled();
  });

  test("does not send at all for a signal that has stopped already", async () => {
    const { client } = setup(async () => json(200, {}));
    await expect(client.request("GET", "/meta", { signal: AbortSignal.abort() })).rejects.toMatchObject({
      name: "AbortError",
    });
    expect(fetchCalls()).toHaveLength(0);
  });

  test("gives up after its timeout with no answer", async () => {
    vi.useFakeTimers();
    const { client } = setup(
      (_input, init) =>
        new Promise((_resolve, reject) => {
          init.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
        }),
    );
    const pending = client.request("GET", "/ping", { auth: false, timeoutMs: 5000 }).catch((e: unknown) => e);
    await vi.advanceTimersByTimeAsync(5000);
    expect(await pending).toBeInstanceOf(NoAnswerError);
  });

  test("refuses an address that holds the token", async () => {
    const { client } = setup(async () => json(200, {}));
    await expect(client.request("GET", "/meta", { query: { t: TOKEN } })).rejects.toThrow(/secret/);
    await expect(client.request("GET", `/x${TOKEN}`, { auth: false })).rejects.toThrow(/secret/);
    expect(fetchCalls()).toHaveLength(0);
  });

  test("never sends a request twice", async () => {
    const { client } = setup(() => Promise.reject(new TypeError("Failed to fetch")));
    await expect(client.request("POST", "/auth/logout")).rejects.toBeInstanceOf(NoAnswerError);
    expect(fetchCalls()).toHaveLength(1);
  });
});

describe("the gate", () => {
  test("holds a request until the session is proved, and no call carries the token before", async () => {
    const { client, gate } = setup(async () => json(200, { ok: true }), false);
    const pending = client.request("GET", "/meta");
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(fetchCalls()).toHaveLength(0);

    gate.prove();
    await expect(pending).resolves.toEqual({ ok: true });
    expect(fetchCalls()).toHaveLength(1);
    expect(fetchCalls()[0]?.headers.get("Authorization")).toBe(`Bearer ${TOKEN}`);
  });

  test("fails a request when the gate opens and closes again before it leaves", async () => {
    const { client, gate } = setup(async () => json(200, {}), false);
    const pending = client.request("GET", "/meta");
    gate.prove();
    gate.proved = false;
    await expect(pending).rejects.toBeInstanceOf(NotSignedInError);
    expect(fetchCalls()).toHaveLength(0);
  });

  test("lets the open routes pass without the token", async () => {
    const { client } = setup(async () => json(200, { app: "spork" }), false);
    await expect(client.request("GET", "/ping", { auth: false })).resolves.toEqual({ app: "spork" });
    expect(fetchCalls()[0]?.headers.has("Authorization")).toBe(false);
  });
});

describe("ApiClient.openStream", () => {
  test("returns the answer of an event stream", async () => {
    const { client } = setup(
      async () => new Response("event: hello\n\n", { status: 200, headers: { "Content-Type": "text/event-stream" } }),
    );
    const response = await client.openStream("/events", new AbortController().signal);
    expect(response.status).toBe(200);
    expect(fetchCalls()[0]?.headers.get("Accept")).toBe("text/event-stream");
  });

  test("reads an answer that is no stream as an answer of another program", async () => {
    const { client, gate } = setup(async () => json(200, {}));
    await expect(client.openStream("/events", new AbortController().signal)).rejects.toBeInstanceOf(
      UnexpectedAnswerError,
    );
    expect(gate.lost).toHaveBeenCalled();
  });

  test("reads an error of the stream route as request does", async () => {
    const { client, gate } = setup(async () => json(401, { error: { code: "unauthorized", message: "No.", detail: {} } }));
    await expect(client.openStream("/events", new AbortController().signal)).rejects.toBeInstanceOf(ApiError);
    expect(gate.refused).toHaveBeenCalled();
  });
});

describe("ApiClient.postStream", () => {
  const stream = () =>
    new Response("data: [DONE]\n\n", { status: 200, headers: { "Content-Type": "text/event-stream" } });

  test("sends the body with the token through the gate and returns the stream", async () => {
    const { client } = setup(async () => stream());
    const response = await client.postStream("/chat/completions", { model: "m" }, new AbortController().signal);
    expect(response.status).toBe(200);
    const [call] = fetchCalls();
    expect(call?.method).toBe("POST");
    expect(call?.url).toBe("/api/v1/chat/completions");
    expect(call?.headers.get("Accept")).toBe("text/event-stream");
    expect(call?.headers.get("Content-Type")).toBe("application/json");
    expect(call?.headers.get("Authorization")).toBe(`Bearer ${TOKEN}`);
    expect(call?.body).toBe('{"model":"m"}');
  });

  test("waits for the proof and sends nothing before", async () => {
    const { client, gate } = setup(async () => stream(), false);
    const pending = client.postStream("/chat/completions", {}, new AbortController().signal);
    expect(fetchCalls()).toHaveLength(0);
    gate.prove();
    await expect(pending).resolves.toBeInstanceOf(Response);
  });

  test("reads the error shape of Spork as ApiError", async () => {
    const { client, gate } = setup(async () =>
      json(503, { error: { code: "not_available", message: "No chat.", detail: { feature: "chat" } } }),
    );
    const error = await client.postStream("/chat/completions", {}, new AbortController().signal).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 503, code: "not_available", message: "No chat.", detail: { feature: "chat" } });
    expect(gate.lost).not.toHaveBeenCalled();
  });

  test("ends the session on a 401 unauthorized", async () => {
    const { client, gate } = setup(async () => json(401, { error: { code: "unauthorized", message: "No.", detail: {} } }));
    await expect(client.postStream("/chat/completions", {}, new AbortController().signal)).rejects.toBeInstanceOf(ApiError);
    expect(gate.refused).toHaveBeenCalled();
  });

  test("reads an OpenAI error without a code as ApiError with an empty code, and keeps the session", async () => {
    const { client, gate } = setup(async () =>
      json(500, { error: { message: "Engine fault.", type: "server_error", code: null } }),
    );
    const error = await client.postStream("/chat/completions", {}, new AbortController().signal).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ code: "", message: "Engine fault.", status: 500 });
    expect(gate.lost).not.toHaveBeenCalled();
    expect(gate.refused).not.toHaveBeenCalled();
  });

  test("takes an answer that is not JSON as UnexpectedAnswerError without asking for the proof again", async () => {
    const { client, gate } = setup(async () => new Response("Bad gateway", { status: 502 }));
    await expect(client.postStream("/chat/completions", {}, new AbortController().signal)).rejects.toBeInstanceOf(
      UnexpectedAnswerError,
    );
    expect(gate.lost).not.toHaveBeenCalled();
  });

  test("takes a JSON success as UnexpectedAnswerError", async () => {
    const { client } = setup(async () => json(200, {}));
    await expect(client.postStream("/chat/completions", {}, new AbortController().signal)).rejects.toBeInstanceOf(
      UnexpectedAnswerError,
    );
  });
});

describe("addressOf", () => {
  test("puts the path under /api/v1 with its query", () => {
    expect(addressOf("/ping", { challenge: "a b" })).toBe("/api/v1/ping?challenge=a+b");
    expect(addressOf("/meta")).toBe("/api/v1/meta");
  });

  test.each(["meta", "//example.com/x", "/meta?x=1", "/meta#x"])("refuses the path %s", (path) => {
    expect(() => addressOf(path)).toThrow();
  });
});
