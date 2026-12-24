import { afterEach, describe, expect, test, vi } from "vitest";

import { fetchCalls, markSecret, recordingFetch, setFetchHandler } from "../test/fetchLog";
import { ApiClient, type Fetch, type Gate } from "./client";
import { routes } from "./routes.gen";

const TOKEN = "fixture-session-token-of-the-call-tests";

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

describe("ApiClient.call", () => {
  test("fills and escapes the path, and sends the body", async () => {
    const { client } = setup(async () => json(200, { options: { context: 4096 } }));
    await client.call("modelRecipePut", { params: { id: "a/b c", name: "long" }, body: { options: { context: 4096 } } });
    const [call] = fetchCalls();
    expect(call?.method).toBe("PUT");
    expect(call?.url).toBe("/api/v1/models/a%2Fb%20c/recipes/long");
    expect(call?.body).toBe('{"options":{"context":4096}}');
  });

  test("sends a boolean and a number as text", async () => {
    const { client } = setup(async () => json(200, {}));
    await client.call("doctor", { query: { fresh: true } });
    await client.call("instanceLog", { params: { id: "i1" }, query: { lines: 200 } });
    expect(fetchCalls().map((call) => call.url)).toEqual([
      "/api/v1/doctor?fresh=true",
      "/api/v1/fleet/instances/i1/log?lines=200",
    ]);
  });

  test("leaves out an undefined query value", async () => {
    const { client } = setup(async () => json(200, []));
    await client.call("hubSearch", { query: { q: undefined } as never });
    expect(fetchCalls()[0]?.url).toBe("/api/v1/hub/search");
  });

  test("an open route sends no Authorization header", async () => {
    const { client, gate } = setup(async () => json(200, { app: "spork" }), false);
    await client.call("ping", { auth: false });
    const [call] = fetchCalls();
    expect(call?.url).toBe("/api/v1/ping");
    expect(call?.headers.get("Authorization")).toBeNull();
    expect(gate.lost).not.toHaveBeenCalled();
  });

  test("a 204 resolves to undefined", async () => {
    const { client } = setup(async () => new Response(null, { status: 204 }));
    await expect(client.call("logout")).resolves.toBeUndefined();
    expect(fetchCalls()[0]?.method).toBe("POST");
  });

  test("a missing parameter rejects before any request", async () => {
    const { client } = setup(async () => json(200, {}));
    await expect(client.call("benchGet", { params: {} as never })).rejects.toThrow("benchGet");
    expect(fetchCalls()).toHaveLength(0);
  });
});

describe("ApiClient.stream", () => {
  test("uses GET for events", async () => {
    const { client } = setup(async () => new Response("", { status: 200, headers: { "Content-Type": "text/event-stream" } }));
    const controller = new AbortController();
    const response = await client.stream("events", { signal: controller.signal });
    expect(response.status).toBe(200);
    const [call] = fetchCalls();
    expect(call?.method).toBe("GET");
    expect(call?.url).toBe("/api/v1/events");
    controller.abort();
  });

  test("sends the query of a stream as the request does", async () => {
    const { client } = setup(
      async () => new Response("", { status: 200, headers: { "Content-Type": "text/event-stream" } }),
    );
    const controller = new AbortController();
    await client.stream("events", { signal: controller.signal, query: { topics: "a,b" } });
    expect(fetchCalls()[0]?.url).toBe("/api/v1/events?topics=a%2Cb");
    controller.abort();
  });

  test("sends no question mark when a stream has no query", async () => {
    const { client } = setup(
      async () => new Response("", { status: 200, headers: { "Content-Type": "text/event-stream" } }),
    );
    const controller = new AbortController();
    await client.stream("events", { signal: controller.signal });
    expect(fetchCalls()[0]?.url).toBe("/api/v1/events");
    controller.abort();
  });

  test("uses POST with the body for chatCompletions", async () => {
    const { client } = setup(
      async () => new Response("", { status: 200, headers: { "Content-Type": "text/event-stream" } }),
    );
    const controller = new AbortController();
    const body = { model: "example-org/Example-27B-NVFP4", messages: [{ role: "user", content: "hi" }] };
    await client.stream("chatCompletions", { body, signal: controller.signal });
    const [call] = fetchCalls();
    expect(call?.method).toBe("POST");
    expect(call?.url).toBe("/api/v1/chat/completions");
    expect(call?.body).toBe(JSON.stringify(body));
    controller.abort();
  });
});

describe("routes", () => {
  test("every row has a method and a path under /api/v1 with no prefix", () => {
    const rows = Object.entries(routes);
    expect(rows.length).toBeGreaterThan(0);
    for (const [id, row] of rows) {
      expect(row, id).toMatch(/^(GET|POST|PUT|PATCH|DELETE) \/\S+$/);
      expect(row, id).not.toContain("/api/v1");
    }
  });
});
