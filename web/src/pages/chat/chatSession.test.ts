import { afterEach, describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { SESSION_KEY } from "../../api/session";
import { testApi, type TestApi } from "../../test/api";
import { FakeChats } from "../../test/fakeChats";
import { chatEnd, chatEvent, ChatStream, FakeDaemon, progressChunk, textChunk } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { NO_SETTINGS } from "./chatSettings";
import { ChatSession, troubleOf, type ChatSessionState } from "./chatSession";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

// Runs a frame on the next microtask, so a test never waits for a real frame.
const microtaskFrame = (callback: () => void) => {
  queueMicrotask(callback);
  return () => undefined;
};

const target = { served_name: "demo-chat", model_name: "Demo Chat 1B", reports_prompt_progress: false, thinking_switch: false };

/** A started API that is signed in to the daemon, with the store of the conversations in front of it. */
async function signedIn(daemon: FakeDaemon, chats: FakeChats): Promise<TestApi> {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon, { fetch: chats.fetch });
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  current = made;
  return made;
}

/** A session on the client of the API, for the conversation of the ID or a new one. It keeps conversations, as the page does when the daemon does. */
function sessionOf(made: TestApi, id: string | null = null): ChatSession {
  const session = new ChatSession({
    client: made.api.client,
    now: () => 0,
    frame: microtaskFrame,
    id,
    untitled: "Untitled",
  });
  session.setKeep(true);
  return session;
}

/** Answers the next chat request with this text, and ends the reply. */
function reply(daemon: FakeDaemon, text: string): void {
  daemon.chatHandler = () =>
    new Response(chatEvent(textChunk(text)) + chatEnd(1), {
      status: 200,
      headers: { "Content-Type": "text/event-stream" },
    });
}

/** The messages of the bodies of the writes, in order, with the method and the revision. */
function written(chats: FakeChats) {
  return chats.writes().map((request) => {
    const body = request.body as {
      revision?: number;
      messages: { role: string; content: string; ended: string }[];
    };
    const messages = body.messages.map(({ role, content, ended }) => ({ role, content, ended }));
    return { method: request.method, revision: body.revision, messages };
  });
}

describe("ChatSession saves", () => {
  test("makes the conversation at the first send, and saves it at the end of the reply", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "Hello");
    const session = sessionOf(made);

    await session.send("Hi", target);
    await session.close();

    expect(written(chats)).toEqual([
      { method: "POST", revision: undefined, messages: [{ role: "user", content: "Hi", ended: "" }] },
      {
        method: "PUT",
        revision: 1,
        messages: [
          { role: "user", content: "Hi", ended: "" },
          { role: "assistant", content: "Hello", ended: "done" },
        ],
      },
    ]);
    expect(session.getState()).toMatchObject({ id: expect.stringMatching(/^c-/), title: "Hi", streaming: false });
  });

  test("a reply stopped before its first word is saved as its prompt alone", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "Unused");
    const session = sessionOf(made);
    const pending = session.send("Hi", target);
    session.stop();
    await pending;
    await session.close();
    expect(written(chats).at(-1)?.messages).toEqual([{ role: "user", content: "Hi", ended: "" }]);
  });

  test.each<[string, (session: ChatSession) => Promise<void>]>([
    [
      "cut",
      (session) => {
        return session.send("Hi", target);
      },
    ],
    [
      "failed",
      (session) => {
        return session.send("Hi", target);
      },
    ],
  ])("saves a %s reply with its ending", async (ended, send) => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    if (ended === "cut") {
      daemon.chatHandler = () =>
        new Response(chatEvent(textChunk("Part")), { status: 200, headers: { "Content-Type": "text/event-stream" } });
    } else if (ended === "failed") {
      daemon.chatHandler = () =>
        new Response(JSON.stringify({ error: { message: "The engine broke.", code: "boom" } }), {
          status: 500,
          headers: { "Content-Type": "application/json" },
        });
    }
    const session = sessionOf(made);
    await send(session);
    await session.close();
    const last = written(chats).at(-1);
    expect(last?.messages.at(-1)?.ended).toBe(ended);
  });

  test("a reply that ends while the POST waits gets no second POST, and the PUT follows it", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "Hello");
    let release = (): void => undefined;
    chats.writeHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const session = sessionOf(made);

    await session.send("Hi", target);
    release();
    await session.close();

    expect(chats.writes().map((request) => request.method)).toEqual(["POST", "PUT"]);
  });

  test("a refused POST is tried again at the end of the reply, with both messages", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "Hello");
    let release = (): void => undefined;
    chats.writeHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    chats.refuseWrite = { status: 409, code: "chat_store_full", message: "The store is full." };
    chats.refuseWriteTimes = 1;
    const session = sessionOf(made);

    await session.send("Hi", target);
    release();
    await session.close();

    expect(chats.writes().map((request) => request.method)).toEqual(["POST", "POST"]);
    expect(written(chats).at(-1)?.messages).toHaveLength(2);
    expect(session.getState().trouble).toBeNull();
    expect(session.getState().id).not.toBeNull();
  });

  test.each([
    ["chat_revision_stale", 409, "changed"],
    ["chat_not_found", 404, "deleted"],
    ["chat_store_full", 409, "full"],
    ["chat_too_large", 413, "tooLarge"],
    ["body_too_large", 413, "tooLarge"],
    ["chat_history_off", 409, "off"],
    ["busy", 503, "failed"],
  ])("a refused save of %s gives the %s trouble and keeps the exchanges", async (code, status, kind) => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "Hello");
    chats.refuseWrite = { status, code, message: "Refused." };
    const session = sessionOf(made);

    await session.send("Hi", target);
    await session.close();

    const state: ChatSessionState = session.getState();
    expect(state.trouble?.kind).toBe(kind);
    expect(state.exchanges).toHaveLength(1);
    expect(state.exchanges[0]?.text).toBe("Hello");
  });

  test("after a stale save, a further reply sends no write, and loading again gives the next save its revision", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();
    const id = session.getState().id ?? "";
    chats.changeElsewhere(id, { title: "Changed elsewhere" });

    reply(daemon, "Two");
    await session.send("Second", target);
    await session.close();
    expect(session.getState().trouble?.kind).toBe("changed");
    const before = chats.writes().length;

    reply(daemon, "Three");
    await session.send("Third", target);
    await session.close();
    expect(chats.writes()).toHaveLength(before);

    await session.load();
    expect(session.getState().title).toBe("Changed elsewhere");
    expect(session.getState().trouble).toBeNull();
    const current = chats.conversations.get(id)?.revision;
    reply(daemon, "Four");
    await session.send("Fourth", target);
    await session.close();
    expect(chats.writes().at(-1)?.body).toMatchObject({ revision: current });
  });

  test("a message sent while the conversation loads again is not taken, and the reload replaces the page", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const stored = chats.add({ title: "Shared", messages: [{ role: "user", content: "Old", thinking: "", ended: "" }] });
    const session = sessionOf(made, stored.id);
    await session.load();
    chats.changeElsewhere(stored.id, { title: "Other" });
    reply(daemon, "Two");
    await session.send("First", target);
    await session.close();
    expect(session.getState().trouble?.kind).toBe("changed");

    let release = (): void => undefined;
    chats.readHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const reloading = session.load();
    expect(session.getState().reloading).toBe(true);
    const before = chats.writes().length;
    await session.send("Lost", target);
    expect(session.getState().exchanges.map((exchange) => exchange.prompt)).not.toContain("Lost");

    release();
    await reloading;
    expect(session.getState()).toMatchObject({ reloading: false, title: "Other", trouble: null });
    expect(session.getState().exchanges.map((exchange) => exchange.prompt)).toEqual(["Old"]);
    expect(chats.writes()).toHaveLength(before);
  });

  test("after a delete elsewhere, no write is sent, and keeping it as a new conversation sends a POST", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();
    chats.conversations.delete(session.getState().id ?? "");

    reply(daemon, "Two");
    await session.send("Second", target);
    await session.close();
    expect(session.getState().trouble?.kind).toBe("deleted");
    const before = chats.writes().length;

    session.keepAsNew();
    await session.close();
    expect(chats.writes().length).toBe(before + 1);
    expect(chats.writes().at(-1)?.method).toBe("POST");
    expect(session.getState().trouble).toBeNull();
  });

  test("a notice of a higher revision gives the changed trouble, and an equal one gives nothing", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();

    // After the first reply the session holds revision 2: the save of the POST and the save at its end.
    session.noticeRevision(2);
    expect(session.getState().trouble).toBeNull();
    session.noticeRevision(3);
    expect(session.getState().trouble?.kind).toBe("changed");
  });

  test("a notice during a write gives nothing", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();

    let release = (): void => undefined;
    chats.writeHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    reply(daemon, "Two");
    await session.send("Second", target);
    session.noticeRevision(9);
    expect(session.getState().trouble).toBeNull();
    release();
    await session.close();
  });

  test("with keep off, no request reaches the store", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    chats.keep = false;
    const made = await signedIn(daemon, chats);
    reply(daemon, "Hello");
    const session = new ChatSession({
      client: made.api.client,
      now: () => 0,
      frame: microtaskFrame,
      id: null,
      untitled: "Untitled",
    });
    session.setKeep(false);
    await session.send("Hi", target);
    await session.close();
    expect(chats.writes()).toEqual([]);
    expect(session.getState().exchanges).toHaveLength(1);
  });

  test("closing during a reply stops it, and the PUT has the stopped reply before close resolves", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    daemon.chatHandler = () => {
      const encoder = new TextEncoder();
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(encoder.encode(chatEvent(textChunk("Part"))));
        },
      });
      return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
    };
    const session = sessionOf(made);
    const sent = session.send("Hi", target);
    await settleUntil(() => session.getState().exchanges[0]?.text === "Part");

    await session.close();
    await sent;
    const last = written(chats).at(-1);
    expect(last?.method).toBe("PUT");
    expect(last?.messages.at(-1)).toMatchObject({ content: "Part", ended: "stopped" });
  });

  test("after discard, no write is sent", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();
    const before = chats.writes().length;

    session.discard();
    reply(daemon, "Two");
    await session.send("Second", target);
    await session.close();
    expect(chats.writes()).toHaveLength(before);
  });

  test("an ID of another form is not found, and nothing is requested", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made, "not-an-id");
    expect(session.getState().load.kind).toBe("notFound");
    await session.load();
    expect(chats.requests).toEqual([]);
  });

  test("a kept conversation loads with its messages and its model on the last reply", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const stored = chats.add({
      title: "Stored",
      model: "Demo Chat 1B",
      messages: [
        { role: "user", content: "Hi", thinking: "", ended: "" },
        { role: "assistant", content: "Hello", thinking: "Thought", ended: "done" },
      ],
    });
    const session = sessionOf(made, stored.id);
    expect(session.getState().load.kind).toBe("loading");
    await session.load();
    const state = session.getState();
    expect(state).toMatchObject({ id: stored.id, title: "Stored", load: { kind: "ready" } });
    expect(state.exchanges).toMatchObject([{ prompt: "Hi", text: "Hello", thinking: "Thought", modelName: "Demo Chat 1B" }]);
  });

  test("an unknown conversation gives notFound from the store", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made, "c-0000000000000099");
    await session.load();
    expect(session.getState().load.kind).toBe("notFound");
  });
});

describe("troubleOf", () => {
  test("keeps an error that is not from the store as a failure", () => {
    expect(troubleOf(new Error("x"))).toEqual({ kind: "failed", error: expect.any(Error) });
    expect(troubleOf(new ApiError(409, "chat_history_off", "Off.", {}))).toEqual({ kind: "off" });
  });
});

describe("ChatSession renames", () => {
  test("renames the open conversation during a reply, and the reply's save takes the new revision", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    let finish: () => void = () => undefined;
    daemon.chatHandler = () => {
      const encoder = new TextEncoder();
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(encoder.encode(chatEvent(textChunk("Part"))));
          finish = () => {
            controller.enqueue(encoder.encode(chatEvent(textChunk(" two")) + chatEnd(1)));
            controller.close();
          };
        },
      });
      return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
    };
    const session = sessionOf(made);
    const pending = session.send("Hi", target);
    await settleUntil(() => session.getState().exchanges.some((exchange) => exchange.text === "Part"));

    await session.rename("Renamed");
    expect(session.getState()).toMatchObject({ title: "Renamed", streaming: true, trouble: null });

    finish();
    await pending;
    await session.close();
    const puts = chats.writes().filter((request) => request.method === "PUT");
    expect(puts.map((request) => request.body)).toMatchObject([
      { revision: 1, title: "Renamed" },
      { revision: 2, title: "Renamed", messages: [{ content: "Hi" }, { content: "Part two", ended: "done" }] },
    ]);
    expect(session.getState().trouble).toBeNull();
    expect([...chats.conversations.values()][0]).toMatchObject({ title: "Renamed", revision: 3 });
  });

  test("a refused rename rejects and keeps the old title", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();
    chats.changeElsewhere(session.getState().id ?? "", {});

    await expect(session.rename("Mine")).rejects.toMatchObject({ code: "chat_revision_stale" });
    expect(session.getState().title).toBe("First");
  });

  test("a rename of a conversation that ends in a prompt stores no empty reply", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const messages = [
      { role: "user", content: "One", thinking: "", ended: "" },
      { role: "assistant", content: "A", thinking: "", ended: "done" },
      { role: "user", content: "Two", thinking: "", ended: "" },
    ];
    const stored = chats.add({ title: "Stored", model: "Demo Chat 1B", messages });
    const session = sessionOf(made, stored.id);
    await session.load();

    await session.rename("Mine");
    const put = chats.writes().find((request) => request.method === "PUT");
    expect(put?.body).toMatchObject({ title: "Mine", model: "Demo Chat 1B", messages });
  });

  test("a rename of a conversation that is not loaded sends nothing", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made);

    await expect(session.rename("Mine")).rejects.toThrow();
    expect(chats.writes()).toEqual([]);
  });

  test("a changed conversation is kept as a new one with a POST, after a save that was refused", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();
    chats.changeElsewhere(session.getState().id ?? "", {});
    reply(daemon, "Two");
    await session.send("Second", target);
    await session.close();
    expect(session.getState().trouble?.kind).toBe("changed");

    session.keepAsNew();
    await session.close();

    expect(chats.writes().at(-1)?.method).toBe("POST");
    expect(session.getState().trouble).toBeNull();
    expect(chats.conversations.size).toBe(2);
  });

  test("a refused rename rejects, and a close that waits for it still resolves", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();
    let release = (): void => undefined;
    chats.writeHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    chats.refuseWrite = { status: 409, code: "chat_revision_stale", message: "The conversation changed. Load it again." };

    const renaming = session.rename("Mine");
    const closing = session.close();
    release();

    await expect(closing).resolves.toBeUndefined();
    await expect(renaming).rejects.toMatchObject({ code: "chat_revision_stale" });
    expect(session.getState().title).toBe("First");
  });

  test("a rename waits for the save in flight, then sends the revision that the save left", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();
    let release = (): void => undefined;
    chats.writeHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    reply(daemon, "Two");
    await session.send("Second", target);
    // The end-of-reply save is held, so the rename must wait for it.
    const renaming = session.rename("Mine");
    release();
    await renaming;
    await session.close();

    const puts = chats.writes().filter((request) => request.method === "PUT");
    expect(puts.map((request) => (request.body as { revision: number }).revision)).toEqual([1, 2, 3]);
    expect(puts.at(-1)?.body).toMatchObject({ title: "Mine" });
    expect([...chats.conversations.values()][0]).toMatchObject({ title: "Mine", revision: 4 });
  });

  test("keeping as a new conversation does nothing while the conversation loads again", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "One");
    const session = sessionOf(made);
    await session.send("First", target);
    await session.close();
    chats.changeElsewhere(session.getState().id ?? "", {});
    reply(daemon, "Two");
    await session.send("Second", target);
    await session.close();
    expect(session.getState().trouble?.kind).toBe("changed");
    const id = session.getState().id;

    let release = (): void => undefined;
    chats.readHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const loading = session.load();
    expect(session.getState().reloading).toBe(true);
    session.keepAsNew();
    release();
    await loading;
    await session.close();

    expect(session.getState()).toMatchObject({ id, trouble: null, reloading: false });
    expect(chats.writes().filter((request) => request.method === "POST")).toHaveLength(1);
  });
});

describe("ChatSession settings", () => {
  test("the first save holds the settings that were set before it, and setting them sends nothing", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "Hi");
    const session = sessionOf(made);

    session.setSettings({ instructions: "Be brief.", temperature: 0.5, max_tokens: 20, thinking_off: false });
    expect(chats.writes()).toEqual([]);

    await session.send("Hello", target);
    await session.close();
    expect(chats.writes()[0]?.body).toMatchObject({
      settings: { instructions: "Be brief.", temperature: 0.5, max_tokens: 20, thinking_off: false },
    });
  });

  test("a change of the settings of a stored conversation saves once, and the same values save nothing", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const stored = chats.add({ title: "Stored", revision: 1 });
    const session = sessionOf(made, stored.id);
    await session.load();

    const next = { instructions: "Two words.", temperature: 0, max_tokens: null, thinking_off: false };
    session.setSettings(next);
    await session.close();
    expect(chats.writes()).toHaveLength(1);
    expect(chats.conversations.get(stored.id)?.settings).toEqual(next);

    session.setSettings({ ...next });
    await session.close();
    expect(chats.writes()).toHaveLength(1);
  });

  test("a change of the switch is saved at once, and counts from the next message", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const stored = chats.add({ title: "Stored", revision: 1 });
    const session = sessionOf(made, stored.id);
    await session.load();

    session.setSettings({ ...NO_SETTINGS, thinking_off: true });
    await session.close();
    expect(chats.conversations.get(stored.id)?.settings).toMatchObject({ thinking_off: true });

    reply(daemon, "Hi");
    await session.send("Hello", { ...target, thinking_switch: true });
    expect(daemon.chats.at(-1)).toMatchObject({ reasoning_effort: "none" });

    // A model without the switch gets no field, and the stored choice stays.
    await session.send("Again", target);
    expect(daemon.chats.at(-1)).not.toHaveProperty("reasoning_effort");
    expect(session.getState().settings).toMatchObject({ thinking_off: true });
  });

  test("a rename keeps the settings", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const settings = { instructions: "Keep me.", temperature: 1, max_tokens: 9, thinking_off: false };
    const stored = chats.add({ title: "Stored", revision: 1, settings });
    const session = sessionOf(made, stored.id);
    await session.load();

    await session.rename("Renamed");
    expect(chats.conversations.get(stored.id)).toMatchObject({ title: "Renamed", settings });
  });

  test("a load brings the settings back into the next request", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const stored = chats.add({
      title: "Stored",
      revision: 1,
      settings: { instructions: "Stored.", temperature: 0.2, max_tokens: null, thinking_off: false },
    });
    reply(daemon, "Fine.");
    const session = sessionOf(made, stored.id);
    await session.load();

    await session.send("Next", target);
    await session.close();
    expect(daemon.chats.at(-1)).toMatchObject({
      temperature: 0.2,
      messages: [{ role: "system", content: "Stored." }, { role: "user", content: "Next" }],
    });
    expect(daemon.chats.at(-1)).not.toHaveProperty("max_tokens");
  });
});

describe("ChatSession settings during the first write", () => {
  test("a change made while the first POST is in flight is saved once that POST ends", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "Hi");
    const session = sessionOf(made);
    let release = (): void => undefined;
    chats.writeHold = new Promise<void>((resolve) => {
      release = resolve;
    });

    // The reply ends while the first POST waits, so the reply's own save is already counted.
    const sending = session.send("Hello", target);
    await sending;
    session.setSettings({ instructions: "Be brief.", temperature: null, max_tokens: null, thinking_off: false });
    release();
    await session.close();

    expect(chats.writes().map((request) => request.method)).toEqual(["POST", "PUT"]);
    expect(chats.writes().at(-1)?.body).toMatchObject({ settings: { instructions: "Be brief." } });
  });
});

describe("ChatSession replaces the last exchange", () => {
  test("a replaced last exchange leaves the new one in the store, and the earlier ones", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made);
    reply(daemon, "First answer");
    await session.send("First", target);
    reply(daemon, "Second answer");
    await session.send("Second", target);
    const lastId = session.getState().exchanges.at(-1)?.id;
    reply(daemon, "Edited answer");

    await session.send("Edited", target, lastId);
    await session.close();

    expect(session.getState().exchanges.map((exchange) => exchange.prompt)).toEqual(["First", "Edited"]);
    expect(written(chats).at(-1)?.messages.map((message) => message.content)).toEqual([
      "First",
      "First answer",
      "Edited",
      "Edited answer",
    ]);
    const id = session.getState().id ?? "";
    expect(chats.conversations.get(id)?.messages).toHaveLength(4);
  });

  test("the store keeps the old exchange until the new reply ends", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made);
    reply(daemon, "Old answer");
    await session.send("Old", target);
    await session.close();
    const oldId = session.getState().exchanges.at(-1)?.id;
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const before = chats.writes().length;

    const pending = session.send("New", target, oldId);
    await settleUntil(() => session.getState().streaming);
    stream.send(chatEvent(textChunk("New answer")));
    await settleUntil(() => session.getState().exchanges.some((exchange) => exchange.text === "New answer"));
    expect(chats.writes()).toHaveLength(before);

    stream.send(chatEnd(1));
    await pending;
    await session.close();
    expect(chats.writes()).toHaveLength(before + 1);
    expect(written(chats).at(-1)?.messages.map((message) => message.content)).toEqual(["New", "New answer"]);
  });

  test("an edit of the only message changes a title that the page made", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made);
    reply(daemon, "Hi");
    await session.send("Hello there", target);
    await session.close();
    const id = session.getState().exchanges[0]?.id;
    reply(daemon, "Hi again");

    await session.send("Goodbye", target, id);
    await session.close();

    expect(session.getState().title).toBe("Goodbye");
  });

  test("an edit of the only message keeps a title that the person gave", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made);
    reply(daemon, "Hi");
    await session.send("Hello there", target);
    await session.close();
    await session.rename("My chat");
    const id = session.getState().exchanges[0]?.id;
    reply(daemon, "Hi again");

    await session.send("Goodbye", target, id);
    await session.close();

    expect(session.getState().title).toBe("My chat");
  });

  test("an edit of a later message keeps the title", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made);
    // Both prompts have the same text, so the automatic title equals the text of the edited message.
    // Only the rule that counts the exchanges before it keeps the title here.
    reply(daemon, "One");
    await session.send("Same text", target);
    reply(daemon, "Two");
    await session.send("Same text", target);
    await session.close();
    expect(session.getState().title).toBe("Same text");
    const lastId = session.getState().exchanges.at(-1)?.id;
    reply(daemon, "Three");

    await session.send("Changed", target, lastId);
    await session.close();

    expect(session.getState().title).toBe("Same text");
  });
});

/** The model of each write, in order. */
function modelsWritten(chats: FakeChats): (string | undefined)[] {
  return chats.writes().map((request) => (request.body as { model?: string }).model);
}

describe("ChatSession model", () => {
  test("a first reply stopped before its first word keeps the model", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    reply(daemon, "Unused");
    const session = sessionOf(made);
    const pending = session.send("Hi", target);
    session.stop();
    await pending;
    await session.close();

    const models = modelsWritten(chats);
    expect(models).not.toHaveLength(0);
    expect(models.every((model) => model === "Demo Chat 1B")).toBe(true);
    expect(session.getState().model).toBe("Demo Chat 1B");
  });

  test("Try again stopped before its first word keeps the model", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const stored = chats.add({
      title: "Stored",
      model: "Demo Chat 1B",
      messages: [
        { role: "user", content: "One", thinking: "", ended: "" },
        { role: "assistant", content: "A", thinking: "", ended: "done" },
        { role: "user", content: "Two", thinking: "", ended: "" },
        { role: "assistant", content: "B", thinking: "", ended: "done" },
      ],
    });
    const session = sessionOf(made, stored.id);
    await session.load();
    const lastId = session.getState().exchanges.at(-1)?.id;

    const pending = session.send("Two", target, lastId);
    session.stop();
    await pending;
    await session.close();

    expect(modelsWritten(chats).at(-1)).toBe("Demo Chat 1B");
  });

  test("a message to another model that is stopped before its first word stores that model", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const stored = chats.add({
      title: "Stored",
      model: "Demo Chat 1B",
      messages: [
        { role: "user", content: "Hi", thinking: "", ended: "" },
        { role: "assistant", content: "Hello", thinking: "", ended: "done" },
      ],
    });
    const session = sessionOf(made, stored.id);
    await session.load();

    const other = { served_name: "other-model", model_name: "Other Model", reports_prompt_progress: false, thinking_switch: false };
    const pending = session.send("Second", other);
    session.stop();
    await pending;
    await session.close();

    expect(modelsWritten(chats).at(-1)).toBe("Other Model");
  });

  test("a rename keeps the model of a conversation that ends in a prompt", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const stored = chats.add({
      title: "Stored",
      model: "Demo Chat 1B",
      messages: [{ role: "user", content: "Hi", thinking: "", ended: "" }],
    });
    const session = sessionOf(made, stored.id);
    await session.load();

    await session.rename("Renamed");

    expect(modelsWritten(chats)).toEqual(["Demo Chat 1B"]);
  });
});

describe("ChatSession reading", () => {
  const reading = { served_name: "demo-chat", model_name: "Demo Chat 1B", reports_prompt_progress: true, thinking_switch: false };

  test("shows the reports of the prompt until the first word, and no write holds them", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made);
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;

    const pending = session.send("Hi", reading);
    await settleUntil(() => session.getState().streaming);
    expect(session.getState().reading).toBeNull();
    stream.send(chatEvent(progressChunk(25, 100)));
    await settleUntil(() => session.getState().reading?.processed === 25);
    stream.send(chatEvent(progressChunk(75, 100)));
    await settleUntil(() => session.getState().reading?.processed === 75);
    stream.send(chatEvent(textChunk("Hello")));
    await settleUntil(() => session.getState().reading === null);
    expect(session.getState().exchanges.at(-1)?.text).toBe("Hello");

    stream.send(chatEvent(progressChunk(100, 100)));
    stream.send(chatEnd(1));
    await pending;
    await session.close();
    expect(session.getState().reading).toBeNull();
    expect(JSON.stringify(chats.writes())).not.toContain("processed");
  });

  test("a stop during the reading clears it, and the reply is stopped", async () => {
    const daemon = new FakeDaemon();
    const chats = new FakeChats(daemon);
    const made = await signedIn(daemon, chats);
    const session = sessionOf(made);
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;

    const pending = session.send("Hi", reading);
    await settleUntil(() => session.getState().streaming);
    stream.send(chatEvent(progressChunk(25, 100)));
    await settleUntil(() => session.getState().reading?.processed === 25);
    session.stop();
    await pending;
    await session.close();

    expect(session.getState()).toMatchObject({ reading: null, streaming: false });
    expect(session.getState().exchanges.at(-1)?.outcome).toEqual({ kind: "stopped" });
  });
});
