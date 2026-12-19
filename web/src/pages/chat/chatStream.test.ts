import { afterEach, describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { signedInApi, type TestApi } from "../../test/api";
import { chatEnd, chatEvent, ChatStream, FakeDaemon, textChunk } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { chatRequest, readChunk, speedOf, streamChat, type ChatOutcome } from "./chatStream";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

describe("readChunk", () => {
  test("reads a text chunk, a finish chunk and a usage chunk", () => {
    expect(readChunk(textChunk("Hi"))).toEqual({ content: "Hi", finishReason: null, completionTokens: null, fault: null });
    expect(readChunk({ choices: [{ index: 0, delta: {}, finish_reason: "length" }] })).toEqual({
      content: null,
      finishReason: "length",
      completionTokens: null,
      fault: null,
    });
    expect(readChunk({ choices: [], usage: { prompt_tokens: 5, completion_tokens: 9, total_tokens: 14 } })).toEqual({
      content: null,
      finishReason: null,
      completionTokens: 9,
      fault: null,
    });
  });

  test("reads an error of the engine, with an empty code when it has none", () => {
    expect(readChunk({ error: { message: "m", code: null } }).fault).toEqual({ message: "m", code: "" });
    expect(readChunk({ error: { message: "m", code: "bad" } }).fault).toEqual({ message: "m", code: "bad" });
  });

  test.each([null, [], { choices: "x" }, { usage: { completion_tokens: "9" } }, "text", 7])(
    "counts every field of the wrong type as missing: %j",
    (value) => {
      expect(readChunk(value)).toEqual({ content: null, finishReason: null, completionTokens: null, fault: null });
    },
  );
});

describe("speedOf", () => {
  test.each([
    [51, 0, 2000, 25],
    [1, 0, 10, null],
    [null, 0, 10, null],
    [10, 5, 5, null],
  ])("for %s tokens from %s to %s ms gives %s", (tokens, first, last, speed) => {
    expect(speedOf(tokens, first, last)).toBe(speed);
  });
});

describe("chatRequest", () => {
  test("asks for a stream with the usage", () => {
    expect(chatRequest("demo-chat", [{ role: "user", content: "Hello" }])).toEqual({
      model: "demo-chat",
      messages: [{ role: "user", content: "Hello" }],
      stream: true,
      stream_options: { include_usage: true },
    });
  });
});

describe("streamChat", () => {
  async function setup(daemon = new FakeDaemon()) {
    current = await signedInApi(daemon);
    return { daemon, client: current.api.client };
  }

  test("reads a streamed reply to its end, with its speed", async () => {
    const daemon = new FakeDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { client } = await setup(daemon);
    const texts: string[] = [];
    let clock = 0;
    const abort = new AbortController();
    const pending = streamChat({
      client,
      request: chatRequest("demo-chat", [{ role: "user", content: "Hi" }]),
      signal: abort.signal,
      onText: (text) => texts.push(text),
      now: () => clock,
    });

    await settleUntil(() => daemon.chats.length === 1);
    clock = 0;
    stream.send(chatEvent(textChunk("A")));
    await settleUntil(() => texts.length === 1);
    clock = 2000;
    stream.send(chatEvent(textChunk("B")));
    await settleUntil(() => texts.length === 2);
    stream.send(chatEnd(51));

    await expect(pending).resolves.toEqual({ kind: "done", finishReason: "stop", speed: 25 });
    expect(texts).toEqual(["A", "B"]);
  });

  test("takes a stream that ends without [DONE] as cut", async () => {
    const daemon = new FakeDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { client } = await setup(daemon);
    const pending = streamChat({
      client,
      request: chatRequest("demo-chat", []),
      signal: new AbortController().signal,
      onText: () => {},
      now: () => 0,
    });
    await settleUntil(() => daemon.chats.length === 1);
    stream.send(chatEvent(textChunk("A")));
    stream.end();
    await expect(pending).resolves.toEqual<ChatOutcome>({ kind: "cut" });
  });

  test("takes a broken connection as cut", async () => {
    const daemon = new FakeDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { client } = await setup(daemon);
    const pending = streamChat({
      client,
      request: chatRequest("demo-chat", []),
      signal: new AbortController().signal,
      onText: () => {},
      now: () => 0,
    });
    await settleUntil(() => daemon.chats.length === 1);
    stream.cut();
    await expect(pending).resolves.toEqual<ChatOutcome>({ kind: "cut" });
  });

  test("stops when the signal stops, and cancels the body", async () => {
    const daemon = new FakeDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { client } = await setup(daemon);
    const texts: string[] = [];
    const abort = new AbortController();
    const pending = streamChat({
      client,
      request: chatRequest("demo-chat", []),
      signal: abort.signal,
      onText: (text) => texts.push(text),
      now: () => 0,
    });
    await settleUntil(() => daemon.chats.length === 1);
    stream.send(chatEvent(textChunk("A")));
    await settleUntil(() => texts.length === 1);
    abort.abort();
    await expect(pending).resolves.toEqual<ChatOutcome>({ kind: "stopped" });
    expect(stream.cancelled).toBe(true);
  });

  test("returns an error event of the engine as failed", async () => {
    const daemon = new FakeDaemon();
    daemon.chatHandler = () =>
      new Response(chatEvent({ error: { message: "Engine fault.", type: "server_error", code: null } }), {
        status: 200,
        headers: { "Content-Type": "text/event-stream" },
      });
    const { client } = await setup(daemon);
    const outcome = await streamChat({
      client,
      request: chatRequest("demo-chat", []),
      signal: new AbortController().signal,
      onText: () => {},
      now: () => 0,
    });
    expect(outcome.kind).toBe("failed");
    if (outcome.kind === "failed") {
      expect(outcome.error).toBeInstanceOf(ApiError);
      expect((outcome.error as ApiError).message).toBe("Engine fault.");
    }
  });

  test("returns a refused request as failed", async () => {
    const daemon = new FakeDaemon();
    daemon.chatService = "off";
    const { client } = await setup(daemon);
    const outcome = await streamChat({
      client,
      request: chatRequest("demo-chat", []),
      signal: new AbortController().signal,
      onText: () => {},
      now: () => 0,
    });
    expect(outcome.kind).toBe("failed");
    if (outcome.kind === "failed") {
      expect(outcome.error).toMatchObject({ code: "not_available" });
    }
  });
});
