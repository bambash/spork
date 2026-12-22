import { afterEach, describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { signedInApi, type TestApi } from "../../test/api";
import { chatEnd, chatEvent, ChatStream, FakeDaemon, progressChunk, textChunk } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { chatRequest, progressOf, readChunk, speedOf, splitThinking, streamChat, type ChatOutcome } from "./chatStream";
import { NO_SETTINGS } from "./chatSettings";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Returns a chunk with new thinking, in the field that the engine uses. */
function thinkingChunk(text: string, field: "reasoning_content" | "reasoning" = "reasoning_content") {
  return { id: "chat-1", model: "demo-chat", choices: [{ index: 0, delta: { [field]: text }, finish_reason: null }], usage: null };
}

describe("readChunk", () => {
  test("reads a text chunk, a finish chunk and a usage chunk", () => {
    expect(readChunk(textChunk("Hi"))).toEqual({
      content: "Hi",
      reasoning: null,
      finishReason: null,
      completionTokens: null,
      fault: null,
      progress: null,
    });
    expect(readChunk({ choices: [{ index: 0, delta: {}, finish_reason: "length" }] })).toEqual({
      content: null,
      reasoning: null,
      finishReason: "length",
      completionTokens: null,
      fault: null,
      progress: null,
    });
    expect(readChunk({ choices: [], usage: { prompt_tokens: 5, completion_tokens: 9, total_tokens: 14 } })).toEqual({
      content: null,
      reasoning: null,
      finishReason: null,
      completionTokens: 9,
      fault: null,
      progress: null,
    });
  });

  test("reads the thinking from reasoning_content, or else from reasoning", () => {
    expect(readChunk(thinkingChunk("a", "reasoning_content")).reasoning).toBe("a");
    expect(readChunk(thinkingChunk("b", "reasoning")).reasoning).toBe("b");
    expect(readChunk({ choices: [{ delta: { reasoning_content: "a", reasoning: "a" } }] }).reasoning).toBe("a");
    expect(readChunk({ choices: [{ delta: { reasoning_content: "", reasoning: "b" } }] }).reasoning).toBe("b");
    expect(readChunk({ choices: [{ delta: { reasoning: 7 } }] }).reasoning).toBeNull();
  });

  test("reads an error of the engine, with an empty code when it has none", () => {
    expect(readChunk({ error: { message: "m", code: null } }).fault).toEqual({ message: "m", code: "" });
    expect(readChunk({ error: { message: "m", code: "bad" } }).fault).toEqual({ message: "m", code: "bad" });
  });

  test.each([null, [], { choices: "x" }, { usage: { completion_tokens: "9" } }, "text", 7])(
    "counts every field of the wrong type as missing: %j",
    (value) => {
      expect(readChunk(value)).toEqual({
        content: null,
        reasoning: null,
        finishReason: null,
        completionTokens: null,
        fault: null,
        progress: null,
      });
    },
  );
});

describe("progressOf", () => {
  test("reads a report of the prompt", () => {
    expect(readChunk(progressChunk(3, 10, 1)).progress).toEqual({ total: 10, cache: 1, processed: 3, time_ms: 0 });
    expect(progressOf({ total: 4, cache: 0, processed: 4, time_ms: 25 })).toEqual({
      total: 4,
      cache: 0,
      processed: 4,
      time_ms: 25,
    });
  });

  test.each([
    ["a total of 0", { total: 0, cache: 0, processed: 0, time_ms: 0 }],
    ["a count above the total", { total: 10, cache: 0, processed: 11, time_ms: 0 }],
    ["a cache above the total", { total: 10, cache: 11, processed: 11, time_ms: 0 }],
    ["a negative count", { total: 10, cache: 0, processed: -1, time_ms: 0 }],
    ["an infinite count", { total: Infinity, cache: 0, processed: 0, time_ms: 0 }],
    ["a missing field", { total: 10, cache: 0, processed: 3 }],
    ["a text in place of a count", { total: 10, cache: 0, processed: "3", time_ms: 0 }],
    ["no object", 7],
  ])("ignores a report with %s", (_, value) => {
    expect(progressOf(value)).toBeNull();
    expect(readChunk({ choices: [], prompt_progress: value }).progress).toBeNull();
  });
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
  test("leaves out a setting that has no value, and sends a temperature of 0", () => {
    const none = chatRequest("demo-chat", [], NO_SETTINGS);
    expect(none).not.toHaveProperty("temperature");
    expect(none).not.toHaveProperty("max_tokens");
    expect(chatRequest("demo-chat", [], { instructions: "", temperature: 0, max_tokens: 64, thinking_off: false })).toMatchObject({
      temperature: 0,
      max_tokens: 64,
    });
  });

  test("sends the effort none only when thinking is off and the model takes it", () => {
    const off = { ...NO_SETTINGS, thinking_off: true };
    expect(chatRequest("demo-chat", [], off, false, true)).toMatchObject({ reasoning_effort: "none" });
    // With thinking on, or with a model that cannot turn it off, the body has no thinking field at all.
    for (const [settings, takes] of [
      [NO_SETTINGS, true],
      [NO_SETTINGS, false],
      [off, false],
    ] as const) {
      expect(chatRequest("demo-chat", [], settings, false, takes)).not.toHaveProperty("reasoning_effort");
    }
  });

  test("asks for the reports of the prompt only when the instance takes them", () => {
    expect(chatRequest("demo-chat", [], NO_SETTINGS, true)).toMatchObject({ return_progress: true });
    expect(chatRequest("demo-chat", [], NO_SETTINGS)).not.toHaveProperty("return_progress");
    expect(chatRequest("demo-chat", [], NO_SETTINGS, false)).not.toHaveProperty("return_progress");
  });

  test("asks for a stream with the usage", () => {
    expect(chatRequest("demo-chat", [{ role: "user", content: "Hello" }], NO_SETTINGS)).toEqual({
      model: "demo-chat",
      messages: [{ role: "user", content: "Hello" }],
      stream: true,
      stream_options: { include_usage: true },
    });
  });
});

describe("splitThinking", () => {
  test.each([
    ["Hi there.", "", "Hi there."],
    ["<think>Plan.</think>Hi.", "Plan.", "Hi."],
    ["\n<think>\nPlan.\n</think>\n\nHi.", "Plan.", "Hi."],
    ["<think>Still planning", "Still planning", ""],
    ["<thi", "", ""],
    ["", "", ""],
    ["Hi <think>x</think>", "", "Hi <think>x</think>"],
  ])("splits %j", (text, thinking, reply) => {
    expect(splitThinking(text)).toEqual({ thinking, reply });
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
      request: chatRequest("demo-chat", [{ role: "user", content: "Hi" }], NO_SETTINGS),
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

  test("passes the thinking of both field names to onThinking, and counts it in the speed", async () => {
    const daemon = new FakeDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { client } = await setup(daemon);
    const thinking: string[] = [];
    const texts: string[] = [];
    let clock = 0;
    const pending = streamChat({
      client,
      request: chatRequest("demo-chat", [{ role: "user", content: "Hi" }], NO_SETTINGS),
      signal: new AbortController().signal,
      onText: (text) => texts.push(text),
      onThinking: (text) => thinking.push(text),
      now: () => clock,
    });

    await settleUntil(() => daemon.chats.length === 1);
    stream.send(chatEvent(thinkingChunk("A", "reasoning_content")));
    await settleUntil(() => thinking.length === 1);
    stream.send(chatEvent(thinkingChunk("B", "reasoning")));
    await settleUntil(() => thinking.length === 2);
    clock = 2000;
    stream.send(chatEvent(textChunk("C")));
    await settleUntil(() => texts.length === 1);
    stream.send(chatEnd(51));

    await expect(pending).resolves.toEqual({ kind: "done", finishReason: "stop", speed: 25 });
    expect(thinking).toEqual(["A", "B"]);
    expect(texts).toEqual(["C"]);
  });

  test("passes the reports of the prompt in order, and none after the first word", async () => {
    const daemon = new FakeDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { client } = await setup(daemon);
    const reports: number[] = [];
    const texts: string[] = [];
    const pending = streamChat({
      client,
      request: chatRequest("demo-chat", [{ role: "user", content: "Hi" }], NO_SETTINGS, true),
      signal: new AbortController().signal,
      onText: (text) => texts.push(text),
      onProgress: (progress) => reports.push(progress.processed),
      now: () => 0,
    });

    await settleUntil(() => daemon.chats.length === 1);
    stream.send(chatEvent(progressChunk(0, 100)));
    await settleUntil(() => reports.length === 1);
    stream.send(chatEvent(progressChunk(40, 100)));
    await settleUntil(() => reports.length === 2);
    stream.send(chatEvent(textChunk("A")));
    await settleUntil(() => texts.length === 1);
    stream.send(chatEvent(progressChunk(100, 100)));
    stream.send(chatEnd(3));

    await expect(pending).resolves.toMatchObject({ kind: "done" });
    expect(reports).toEqual([0, 40]);
    expect(texts).toEqual(["A"]);
  });

  test("takes a stream that ends without [DONE] as cut", async () => {
    const daemon = new FakeDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { client } = await setup(daemon);
    const pending = streamChat({
      client,
      request: chatRequest("demo-chat", [], NO_SETTINGS),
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
      request: chatRequest("demo-chat", [], NO_SETTINGS),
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
      request: chatRequest("demo-chat", [], NO_SETTINGS),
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
      request: chatRequest("demo-chat", [], NO_SETTINGS),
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
      request: chatRequest("demo-chat", [], NO_SETTINGS),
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
