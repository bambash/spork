// The edit of the last message on the chat page: the question before a reply is replaced, the
// store, a reload, the focus, and the ends of an edit.

import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import type { Fetch } from "../../api/client";
import { ApiProvider } from "../../api/provider";
import { SESSION_KEY } from "../../api/session";
import { PrefsProvider } from "../../app/prefs";
import { testApi, type TestApi } from "../../test/api";
import { FakeChats } from "../../test/fakeChats";
import { chatEnd, chatEvent, ChatStream, FakeDaemon, fakeInstance, textChunk } from "../../test/fakeDaemon";
import { consoleLines } from "../../test/fetchLog";
import { settleUntil } from "../../test/sessionEnv";
import { Chat } from "./Chat";
import { LIST_QUERY } from "./useWide";

let apis: TestApi[] = [];

afterEach(() => {
  for (const made of apis) {
    made.api.stop();
  }
  apis = [];
  vi.unstubAllGlobals();
  window.localStorage.clear();
  window.sessionStorage.clear();
});

// Runs a frame on the next microtask, so a test never waits for a real frame.
const microtaskFrame = (callback: () => void) => {
  queueMicrotask(callback);
  return () => undefined;
};

/** A daemon with one ready model, and the store of the conversations in front of it. */
function readyStore(): { daemon: FakeDaemon; chats: FakeChats } {
  const daemon = new FakeDaemon();
  daemon.instances = [fakeInstance({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 })];
  return { daemon, chats: new FakeChats(daemon) };
}

/** A started API that is signed in to the daemon, through the store. */
async function signedIn(daemon: FakeDaemon, chats: FakeChats, fetch: Fetch = chats.fetch): Promise<TestApi> {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon, { fetch });
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  apis.push(made);
  return made;
}

/** Renders the page at an address, for one window of the browser. */
async function renderAt(daemon: FakeDaemon, chats: FakeChats, path: string) {
  const windowApi = await signedIn(daemon, chats);
  const location = memoryLocation({ path, record: true });
  const view = render(
    <Router hook={location.hook}>
      <PrefsProvider>
        <ApiProvider api={windowApi.api}>
          <Chat now={() => 0} frame={microtaskFrame} />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return { ...view, location, api: windowApi };
}

/** Writes a message and sends it with the Send button. */
async function say(text: string): Promise<void> {
  const user = userEvent.setup();
  const box = await screen.findByRole("textbox", { name: "Message" });
  await user.type(box, text);
  await user.click(screen.getByRole("button", { name: "Send" }));
}

/** Answers a chat request at once with a short reply. */
function quickReply(text: string): Response {
  return new Response(chatEvent(textChunk(text)) + chatEnd(1), {
    status: 200,
    headers: { "Content-Type": "text/event-stream" },
  });
}

/** The text of everything that the browser stores: its local and session storage. */
function storedText(): string {
  const parts: string[] = [];
  for (const storage of [window.localStorage, window.sessionStorage]) {
    for (let index = 0; index < storage.length; index += 1) {
      const key = storage.key(index) ?? "";
      parts.push(key, storage.getItem(key) ?? "");
    }
  }
  return parts.join("\n");
}

/** The messages of the last request to the model. */
function lastRequestMessages(daemon: FakeDaemon): string[] {
  const request = daemon.chats.at(-1) as { messages: { content: string }[] } | undefined;
  return request?.messages.map((message) => message.content) ?? [];
}

/** The button that edits the last message. */
function editButton(): HTMLElement {
  return screen.getByRole("button", { name: "Edit and send again" });
}

/** The box while an edit is open. */
function editBox(): HTMLTextAreaElement {
  return screen.getByRole("textbox", { name: "Edit your last message" }) as HTMLTextAreaElement;
}

const twoExchanges = [
  { role: "user", content: "First", thinking: "", ended: "" },
  { role: "assistant", content: "First answer", thinking: "", ended: "done" },
  { role: "user", content: "Second", thinking: "", ended: "" },
  { role: "assistant", content: "Second answer", thinking: "", ended: "done" },
];

describe("the edit of the last message", () => {
  // jsdom answers every query with no match, so the window counts as narrow.
  // These tests need room for the list beside the page, so they stub a wide window.
  beforeEach(() => {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: query === LIST_QUERY,
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
  });

  test("an edited message replaces the exchange after the question, and a reload shows the new exchange only", async () => {
    const { daemon, chats } = readyStore();
    daemon.chatHandler = () => quickReply("Edited answer");
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    const page = await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    await user.click(editButton());
    await user.clear(editBox());
    await user.type(editBox(), "Edited{Enter}");
    const dialog = await screen.findByRole("alertdialog", { name: "Replace the reply?" });
    await user.click(within(dialog).getByRole("button", { name: "Replace and send" }));

    await within(log).findByText("Edited answer");
    expect(within(log).getByText("Edited")).toBeInTheDocument();
    expect(within(log).queryByText("Second")).not.toBeInTheDocument();
    expect(within(log).queryByText("Second answer")).not.toBeInTheDocument();
    expect(lastRequestMessages(daemon)).toEqual(["First", "First answer", "Edited"]);
    await waitFor(() =>
      expect(chats.conversations.get(stored.id)?.messages.map((message) => message.content)).toEqual([
        "First",
        "First answer",
        "Edited",
        "Edited answer",
      ]),
    );

    page.unmount();
    const again = await renderAt(daemon, chats, `/chat/${stored.id}`);
    const reloaded = await screen.findByRole("log", { name: "Conversation" });
    await within(reloaded).findByText("Edited answer");
    expect(within(reloaded).queryByText("Second answer")).not.toBeInTheDocument();
    expect(within(reloaded).getByText("Edited")).toBeInTheDocument();
    again.unmount();
  });

  test("Keep the reply sends nothing, and the edit goes on with its text", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    await user.click(editButton());
    await user.clear(editBox());
    await user.type(editBox(), "Changed{Enter}");
    const dialog = await screen.findByRole("alertdialog", { name: "Replace the reply?" });
    await user.click(within(dialog).getByRole("button", { name: "Keep the reply" }));

    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(editBox()).toHaveValue("Changed");
    expect(within(log).getByText("Second answer")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
    expect(chats.writes()).toHaveLength(0);

    // Escape in the question does the same.
    await user.keyboard("{Enter}");
    await screen.findByRole("alertdialog", { name: "Replace the reply?" });
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(editBox()).toHaveValue("Changed");
    expect(within(log).getByText("Second answer")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
    expect(chats.writes()).toHaveLength(0);
  });

  test("Escape puts the message back as it was, and the draft returns", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");
    await user.type(await screen.findByRole("textbox", { name: "Message" }), "Draft only");

    await user.click(editButton());
    await user.type(editBox(), " changed");
    await user.keyboard("{Escape}");

    const message = await screen.findByRole("textbox", { name: "Message" });
    expect(message).toHaveValue("Draft only");
    expect(message).toHaveFocus();
    expect(within(log).getByText("Second")).toBeInTheDocument();
    expect(within(log).getByText("Second answer")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
    expect(chats.writes()).toHaveLength(0);
  });

  test("Cancel does the same, and the box has the focus", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    await user.click(editButton());
    await user.type(editBox(), " changed");
    await user.click(screen.getByRole("button", { name: "Cancel" }));

    const message = await screen.findByRole("textbox", { name: "Message" });
    expect(message).toHaveValue("");
    expect(message).toHaveFocus();
    expect(within(log).getByText("Second")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
  });

  test("a message without a reply is replaced without a question", async () => {
    const { daemon, chats } = readyStore();
    daemon.chatHandler = () => quickReply("Changed answer");
    const stored = chats.add({
      title: "Unanswered",
      model: "Demo Chat 1B",
      messages: [...twoExchanges.slice(0, 2), { role: "user", content: "Unanswered", thinking: "", ended: "" }],
    });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Unanswered");

    await user.click(editButton());
    await user.clear(editBox());
    await user.type(editBox(), "Changed{Enter}");

    await within(log).findByText("Changed answer");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(within(log).queryByText("Unanswered")).not.toBeInTheDocument();
    expect(daemon.chats).toHaveLength(1);
  });

  test("a reply with thinking only is replaced without a question", async () => {
    const { daemon, chats } = readyStore();
    daemon.chatHandler = () => quickReply("Changed answer");
    const stored = chats.add({
      title: "Thinking",
      model: "Demo Chat 1B",
      messages: [
        { role: "user", content: "First", thinking: "", ended: "" },
        { role: "assistant", content: "", thinking: "Only thinking.", ended: "done" },
      ],
    });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("First");

    await user.click(editButton());
    await user.clear(editBox());
    await user.type(editBox(), "Changed{Enter}");

    await within(log).findByText("Changed answer");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(daemon.chats).toHaveLength(1);
  });

  test("an empty text sends nothing and keeps the edit", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    await user.click(editButton());
    await user.clear(editBox());
    await user.keyboard("{Enter}");

    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(editBox()).toHaveValue("");
    expect(within(log).getByText("Second")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
  });

  test("Edit is on the last message only, and is off while a reply streams", async () => {
    const { daemon, chats } = readyStore();
    const stream = new ChatStream();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");
    expect(screen.getAllByRole("button", { name: "Edit and send again" })).toHaveLength(1);

    daemon.chatHandler = () => stream.response;
    await say("Hello");
    await within(log).findByText("Hello");
    expect(editButton()).toBeDisabled();

    stream.send(chatEvent(textChunk("Hi")));
    stream.send(chatEnd(1));
    await waitFor(() => expect(editButton()).toBeEnabled());
  });

  test("during an edit, Try again and Edit are off", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    await user.click(editButton());
    expect(screen.getByRole("button", { name: "Try again" })).toBeDisabled();
    expect(editButton()).toBeDisabled();
  });

  test("during an edit, Send again is off", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({
      title: "Unanswered",
      model: "Demo Chat 1B",
      messages: [...twoExchanges.slice(0, 2), { role: "user", content: "Unanswered", thinking: "", ended: "" }],
    });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Unanswered");

    await user.click(editButton());
    expect(screen.getByRole("button", { name: "Send again" })).toBeDisabled();
  });

  test("a last reply without a message has no Edit", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({
      title: "Orphan",
      model: "Demo Chat 1B",
      messages: [{ role: "assistant", content: "Orphan reply", thinking: "", ended: "done" }],
    });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Orphan reply");

    expect(screen.queryByRole("button", { name: "Edit and send again" })).not.toBeInTheDocument();
  });

  test("an edit works with the keyboard alone", async () => {
    const { daemon, chats } = readyStore();
    daemon.chatHandler = () => quickReply("Keyed answer");
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    editButton().focus();
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("textbox", { name: "Edit your last message" })).toHaveFocus();

    await user.keyboard(" again");
    await user.keyboard("{Enter}");
    const dialog = await screen.findByRole("alertdialog", { name: "Replace the reply?" });
    expect(within(dialog).getByRole("button", { name: "Keep the reply" })).toHaveFocus();
    await user.keyboard("{Tab}");
    expect(within(dialog).getByRole("button", { name: "Replace and send" })).toHaveFocus();
    await user.keyboard("{Enter}");

    await within(log).findByText("Keyed answer");
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveFocus();
  });

  test("the edit starts with the caret after the text", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    await user.click(editButton());
    const box = editBox();
    expect(box).toHaveFocus();
    expect(box.selectionStart).toBe("Second".length);
    expect(box.selectionEnd).toBe("Second".length);
  });

  test("another conversation ends the edit, and the box holds the draft", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    // Both conversations end in an exchange with the same ID, so only the key of the conversation tells them apart.
    chats.add({
      title: "Other",
      model: "Demo Chat 1B",
      messages: [
        { role: "user", content: "Other first", thinking: "", ended: "" },
        { role: "assistant", content: "Other first answer", thinking: "", ended: "done" },
        { role: "user", content: "Other second", thinking: "", ended: "" },
        { role: "assistant", content: "Other reply", thinking: "", ended: "done" },
      ],
    });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");
    await user.type(await screen.findByRole("textbox", { name: "Message" }), "Draft");
    await user.click(editButton());
    expect(editBox()).toBeInTheDocument();

    const list = await screen.findByRole("navigation", { name: "Conversations" });
    await user.click(within(list).getByRole("link", { name: "Other" }));

    const other = await screen.findByRole("log", { name: "Conversation" });
    await within(other).findByText("Other reply");
    expect(within(other).getByText("Other second")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("Draft");
    expect(screen.queryByRole("textbox", { name: "Edit your last message" })).not.toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
  });

  test("loading the conversation again ends the edit", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    await user.click(editButton());
    act(() => {
      chats.changeElsewhere(stored.id, {
        messages: [...twoExchanges.slice(0, 2), { role: "user", content: "Changed elsewhere", thinking: "", ended: "" }],
      });
    });
    await screen.findByText("This conversation changed in another window.");
    expect(editBox()).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Load the conversation again" }));
    await within(log).findByText("Changed elsewhere");
    expect(screen.queryByRole("textbox", { name: "Edit your last message" })).not.toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("");
  });

  test("when the model unloads during an edit, the edit stays and Send is off", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    await user.click(editButton());
    act(() => {
      daemon.updateInstance("i-test0001", { state: "stopped" });
    });
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeDisabled());
    expect(editBox()).toHaveValue("Second");
  });

  test("the text of an edit is not in browser storage, the log or the console", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Edit me", model: "Demo Chat 1B", messages: twoExchanges });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Second answer");

    await user.click(editButton());
    await user.clear(editBox());
    await user.type(editBox(), "Secret edit words");

    for (const text of [storedText(), consoleLines().join("\n")]) {
      expect(text).not.toContain("Secret edit words");
    }
  });
});
