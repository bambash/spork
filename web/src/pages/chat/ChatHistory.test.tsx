// The chat page with the daemon's store of the conversations. A reload, a second
// window, a stale save, the setting off, and the drawer of a narrow window.

import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import type { Fetch } from "../../api/client";
import { ApiProvider } from "../../api/provider";
import { SESSION_KEY } from "../../api/session";
import { PrefsProvider } from "../../app/prefs";
import { Page } from "../../shell/Page";
import { testApi, type TestApi } from "../../test/api";
import { FakeChats } from "../../test/fakeChats";
import { chatEnd, chatEvent, FakeDaemon, fakeInstance, textChunk } from "../../test/fakeDaemon";
import { fetchCalls } from "../../test/fetchLog";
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
async function renderAt(daemon: FakeDaemon, chats: FakeChats, path: string, made?: TestApi) {
  const windowApi = made ?? (await signedIn(daemon, chats));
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

/** The one conversation of the store, or the one with the title. */
function idOf(chats: FakeChats, title: string): string {
  const found = [...chats.conversations.values()].find((conversation) => conversation.title === title);
  if (found === undefined) {
    throw new Error(`no conversation titled ${title}`);
  }
  return found.id;
}

describe("the chat page with the store", () => {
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

  test("a reload shows the same conversation, with its thinking and its end", async () => {
    const { daemon, chats } = readyStore();
    daemon.chatHandler = () =>
      new Response(
        chatEvent({ id: "c", model: "demo-chat", choices: [{ index: 0, delta: { reasoning_content: "Pondering." }, finish_reason: null }], usage: null }) +
          chatEvent(textChunk("Hello there.")) +
          chatEnd(2),
        { status: 200, headers: { "Content-Type": "text/event-stream" } },
      );
    const first = await renderAt(daemon, chats, "/chat");
    await say("Hi");
    await screen.findByText("Hello there.");
    await settleUntil(() => chats.writes().length === 2);
    first.unmount();

    const id = idOf(chats, "Hi");
    await renderAt(daemon, chats, `/chat/${id}`);
    expect(await screen.findByText("Hi")).toBeInTheDocument();
    expect(await screen.findByText("Hello there.")).toBeInTheDocument();
    expect(screen.getByText("Thinking before the reply")).toBeInTheDocument();
  });

  test("a reply stopped in an earlier window says so after a reload", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({
      title: "Stopped",
      model: "Demo Chat 1B",
      messages: [
        { role: "user", content: "Count", thinking: "", ended: "" },
        { role: "assistant", content: "One, two", thinking: "", ended: "stopped" },
      ],
    });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    expect(await screen.findByText("One, two")).toBeInTheDocument();
    expect(screen.getByText("Stopped. The text above is what the model wrote before the stop.")).toBeInTheDocument();
  });

  test("the switch survives a reload of the conversation, and a model without it gets no field", async () => {
    const { daemon, chats } = readyStore();
    daemon.instances = [fakeInstance({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3, thinking_switch: true })];
    const stored = chats.add({
      title: "Quiet",
      model: "Demo Chat 1B",
      settings: { instructions: "", temperature: null, max_tokens: null, thinking_off: true },
    });
    daemon.chatHandler = () => new Response(chatEvent(textChunk("Ok")) + chatEnd(1), { status: 200, headers: { "Content-Type": "text/event-stream" } });
    await renderAt(daemon, chats, `/chat/${stored.id}`);

    expect(await screen.findByRole("switch", { name: "Thinking" })).not.toBeChecked();
    await say("Hello");
    await waitFor(() => expect(daemon.chats.at(-1)).toMatchObject({ reasoning_effort: "none" }));

    // The model loses the switch: no field is sent, and the stored choice stays.
    act(() => {
      daemon.instances = [fakeInstance({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3, thinking_switch: false })];
      daemon.publish("fleet.instance", daemon.instances[0]);
    });
    await waitFor(() => expect(screen.queryByRole("switch", { name: "Thinking" })).not.toBeInTheDocument());
    await say("Again");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats.at(-1)).not.toHaveProperty("reasoning_effort");
    expect(chats.conversations.get(stored.id)?.settings).toMatchObject({ thinking_off: true });
  });

  test("a reload of a conversation puts the focus in the message box", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({
      title: "Reloaded",
      model: "Demo Chat 1B",
      messages: [{ role: "user", content: "Hi", thinking: "", ended: "" }],
    });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Message" })).toHaveFocus());
  });

  test("a load does not take the focus from the filter", async () => {
    const { daemon, chats } = readyStore();
    for (let index = 1; index <= 7; index += 1) {
      chats.add({ title: `Trip ${index}` });
    }
    const kept = chats.add({
      title: "Trip 8",
      model: "Demo Chat 1B",
      messages: [{ role: "user", content: "Kept text", thinking: "", ended: "" }],
    });
    let release = (): void => undefined;
    chats.readHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    await renderAt(daemon, chats, `/chat/${kept.id}`);
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });
    const filter = within(list).getByRole("searchbox", { name: "Filter by title" });
    await user.click(filter);

    release();
    expect(await screen.findByText("Kept text")).toBeInTheDocument();
    expect(filter).toHaveFocus();
  });

  test("a new conversation by address leaves the focus alone", async () => {
    const { daemon, chats } = readyStore();
    await renderAt(daemon, chats, "/chat");
    await screen.findByRole("textbox", { name: "Message" });
    expect(document.body).toHaveFocus();
  });

  test("the address holds the ID, and no prompt, reply or title is stored in the browser", async () => {
    const { daemon, chats } = readyStore();
    const page = await renderAt(daemon, chats, "/chat");
    await say("My secret question");
    await screen.findByText(/Hello there/);
    await settleUntil(() => chats.writes().length === 2);

    const id = idOf(chats, "My secret question");
    expect(page.location.history.at(-1)).toBe(`/chat/${id}`);
    expect(page.location.history.join(" ")).not.toContain("secret");
    expect(storedText()).not.toContain("secret");
    expect(fetchCalls().some((call) => call.url.includes("secret"))).toBe(false);
  });

  test("a conversation made in one window is in the list of a second one without a reload", async () => {
    const { daemon, chats } = readyStore();
    const first = await renderAt(daemon, chats, "/chat");
    const second = await renderAt(daemon, chats, "/chat");
    const list = await within(second.container).findByRole("navigation", { name: "Conversations" });
    expect(within(list).queryByRole("link", { name: "Hi" })).not.toBeInTheDocument();

    const user = userEvent.setup();
    await user.type(within(first.container).getByRole("textbox", { name: "Message" }), "Hi");
    await user.click(within(first.container).getByRole("button", { name: "Send" }));

    await waitFor(() => expect(within(list).getByRole("link", { name: "Hi" })).toBeInTheDocument());
    expect(second.location.history).toEqual(["/chat"]);
  });

  test("a row opens its conversation, and marks it as the page", async () => {
    const { daemon, chats } = readyStore();
    chats.add({ title: "Soup recipe", messages: [{ role: "user", content: "Soup?", thinking: "", ended: "" }] });
    chats.add({ title: "Bread", messages: [] });
    const page = await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();

    const list = await screen.findByRole("navigation", { name: "Conversations" });
    await user.click(within(list).getByRole("link", { name: "Soup recipe" }));

    expect(page.location.history.at(-1)).toBe(`/chat/${idOf(chats, "Soup recipe")}`);
    expect(await screen.findByText("Soup?")).toBeInTheDocument();
    expect(within(list).getByRole("link", { name: "Soup recipe" })).toHaveAttribute("aria-current", "page");
    expect(within(list).getByRole("link", { name: "Bread" })).not.toHaveAttribute("aria-current");
  });

  test("a click on a row leaves the focus on the row, also when the browser does not focus a clicked link", async () => {
    const { daemon, chats } = readyStore();
    chats.add({ title: "Soup recipe", messages: [{ role: "user", content: "Soup?", thinking: "", ended: "" }] });
    await renderAt(daemon, chats, "/chat");
    const list = await screen.findByRole("navigation", { name: "Conversations" });
    const row = within(list).getByRole("link", { name: "Soup recipe" });

    // fireEvent.click moves no focus, as a browser that does not focus a clicked link.
    fireEvent.click(row);

    expect(await screen.findByText("Soup?")).toBeInTheDocument();
    expect(row).toHaveFocus();
    expect(screen.getByRole("textbox", { name: "Message" })).not.toHaveFocus();
  });

  test("a chosen model survives a reload when its only reply was stopped before its first word", async () => {
    const { daemon, chats } = readyStore();
    daemon.instances = [...daemon.instances, fakeInstance({ id: "i-two", state: "ready", progress: 1, model: "other-model", served_name: "other-model", model_name: "Other Model" })];
    // The reply opens and sends nothing, so Stop ends it before its first word.
    daemon.chatHandler = () =>
      new Response(new ReadableStream<Uint8Array>({ start() {} }), {
        status: 200,
        headers: { "Content-Type": "text/event-stream" },
      });
    const first = await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));
    await user.click(within(screen.getByRole("menu", { name: "Model" })).getByRole("menuitemradio", { name: "Other Model" }));
    await say("Hi");
    await user.click(await screen.findByRole("button", { name: "Stop" }));
    await screen.findByRole("button", { name: "Send" });
    await settleUntil(() => chats.writes().length === 2);
    first.unmount();

    await renderAt(daemon, chats, `/chat/${idOf(chats, "Hi")}`);
    expect(await screen.findByRole("button", { name: "Model: Other Model" })).toBeInTheDocument();
  });

  test("a chosen model is kept when another conversation is opened and the first one is opened again", async () => {
    const { daemon, chats } = readyStore();
    daemon.instances = [...daemon.instances, fakeInstance({ id: "i-two", state: "ready", progress: 1, model: "other-model", served_name: "other-model", model_name: "Other Model" })];
    daemon.chatHandler = () =>
      new Response(new ReadableStream<Uint8Array>({ start() {} }), {
        status: 200,
        headers: { "Content-Type": "text/event-stream" },
      });
    chats.add({
      title: "Bravo",
      model: "Demo Chat 1B",
      messages: [
        { role: "user", content: "Bravo question", thinking: "", ended: "" },
        { role: "assistant", content: "Bravo answer", thinking: "", ended: "done" },
      ],
    });
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));
    await user.click(within(screen.getByRole("menu", { name: "Model" })).getByRole("menuitemradio", { name: "Other Model" }));
    await say("Hi");
    await user.click(await screen.findByRole("button", { name: "Stop" }));
    await screen.findByRole("button", { name: "Send" });
    await settleUntil(() => chats.writes().length === 2);

    const list = await screen.findByRole("navigation", { name: "Conversations" });
    await user.click(within(list).getByRole("link", { name: "Bravo" }));
    expect(await screen.findByText("Bravo answer")).toBeInTheDocument();
    await user.click(within(list).getByRole("link", { name: "Hi" }));

    expect(await screen.findByRole("button", { name: "Model: Other Model" })).toBeInTheDocument();
  });

  test("another conversation shows its own model while it is open, not the model chosen for a new one", async () => {
    const { daemon, chats } = readyStore();
    daemon.instances = [...daemon.instances, fakeInstance({ id: "i-two", state: "ready", progress: 1, model: "other-model", served_name: "other-model", model_name: "Other Model" })];
    chats.add({
      title: "Bravo",
      model: "Demo Chat 1B",
      messages: [
        { role: "user", content: "Bravo question", thinking: "", ended: "" },
        { role: "assistant", content: "Bravo answer", thinking: "", ended: "done" },
      ],
    });
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));
    await user.click(within(screen.getByRole("menu", { name: "Model" })).getByRole("menuitemradio", { name: "Other Model" }));
    await screen.findByRole("button", { name: "Model: Other Model" });
    const list = await screen.findByRole("navigation", { name: "Conversations" });

    await user.click(within(list).getByRole("link", { name: "Bravo" }));
    expect(await screen.findByText("Bravo answer")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Model: Demo Chat 1B" })).toBeInTheDocument();
  });

  test("Delete asks first, and removes the row and the file of another conversation", async () => {
    const { daemon, chats } = readyStore();
    chats.add({ title: "Keep me" });
    chats.add({ title: "Remove me" });
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });

    await user.click(within(list).getByRole("button", { name: "Actions for Remove me" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    const question = await screen.findByRole("alertdialog", { name: "Delete this conversation?" });
    await user.click(within(question).getByRole("button", { name: "Delete" }));

    await waitFor(() => expect(within(list).queryByRole("link", { name: "Remove me" })).not.toBeInTheDocument());
    expect(within(list).getByRole("link", { name: "Keep me" })).toBeInTheDocument();
    expect([...chats.conversations.values()].map((conversation) => conversation.title)).toEqual(["Keep me"]);
  });

  test("Delete of the open conversation opens a new one, with the box in focus", async () => {
    const { daemon, chats } = readyStore();
    const open = chats.add({ title: "Open one", messages: [{ role: "user", content: "Hello?", thinking: "", ended: "" }] });
    const page = await renderAt(daemon, chats, `/chat/${open.id}`);
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });

    await user.click(within(list).getByRole("button", { name: "Actions for Open one" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    await user.click(within(await screen.findByRole("alertdialog", { name: "Delete this conversation?" })).getByRole("button", { name: "Delete" }));

    await waitFor(() => expect(page.location.history.at(-1)).toBe("/chat"));
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveFocus();
    expect(chats.conversations.size).toBe(0);
  });

  test("a stale save overwrites nothing, shows the notice, and loading again shows the other copy", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({ title: "Shared", messages: [{ role: "user", content: "Old", thinking: "", ended: "" }] });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    expect(await screen.findByText("Old")).toBeInTheDocument();
    const writesBefore = chats.writes().length;

    act(() => {
      chats.changeElsewhere(stored.id, { title: "Changed elsewhere" });
    });
    expect(await screen.findByText("This conversation changed in another window.")).toBeInTheDocument();
    await say("New words");
    expect(await screen.findByText("Hello there.")).toBeInTheDocument();
    // The reply has ended when Send is back in place of Stop.
    await screen.findByRole("button", { name: "Send" });
    expect(chats.writes()).toHaveLength(writesBefore);

    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Load the conversation again" }));
    await waitFor(() => expect(screen.queryByText("New words")).not.toBeInTheDocument());
    expect(screen.getByText("Old")).toBeInTheDocument();
  });

  test("a refused save shows the notice, and the messages stay on the page", async () => {
    const { daemon, chats } = readyStore();
    chats.refuseWrite = { status: 409, code: "chat_store_full", message: "The store is full." };
    await renderAt(daemon, chats, "/chat");
    await say("Keep this");

    expect(await screen.findByText("This conversation is not saved.")).toBeInTheDocument();
    expect(screen.getByText("Keep this")).toBeInTheDocument();
    expect(screen.getByText("Hello there.")).toBeInTheDocument();
  });

  test("an ID that the store does not know shows not found, with a link to a new conversation", async () => {
    const { daemon, chats } = readyStore();
    await renderAt(daemon, chats, "/chat/c-0000000000000099");
    expect(await screen.findByText("Spork has no conversation at this address.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "New conversation" })).toHaveAttribute("href", "/chat");
  });

  test("with keep off: no list, the page works as before, and no write is sent", async () => {
    const { daemon, chats } = readyStore();
    chats.keep = false;
    await renderAt(daemon, chats, "/chat");
    await say("Only here");
    expect(await screen.findByText("Hello there.")).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Conversations" })).not.toBeInTheDocument();
    expect(chats.writes()).toEqual([]);
  });

  test("with keep off and an ID in the address: the off state, with links to Settings and to a new conversation", async () => {
    const { daemon, chats } = readyStore();
    chats.keep = false;
    const stored = chats.add({ title: "Hidden" });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    expect(await screen.findByText("Spork does not keep conversations now.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Settings" })).toHaveAttribute("href", "/settings");
    expect(screen.getByRole("link", { name: "New conversation" })).toHaveAttribute("href", "/chat");
  });

  test("a model swap keeps the conversation, and the next message goes to the new model", async () => {
    const { daemon, chats } = readyStore();
    await renderAt(daemon, chats, "/chat");
    await say("First");
    await screen.findByText("Hello there.");
    await settleUntil(() => chats.writes().length === 2);

    act(() => {
      daemon.instances = [fakeInstance({ id: "i-other", state: "ready", progress: 1, model: "other-model", served_name: "other-model", model_name: "Other Model" })];
      daemon.publish("fleet.instance", daemon.instances[0]);
    });
    await screen.findByText("Other Model");
    await say("Second");

    await waitFor(() => expect(daemon.chats.length).toBe(2));
    expect(daemon.chats[1]).toMatchObject({ model: "other-model" });
    // The title of the conversation is in the list too, so the message is one of several.
    expect(screen.getAllByText("First").length).toBeGreaterThan(0);
  });

  test("with no model, a kept conversation shows, and Send is off", async () => {
    const { daemon, chats } = readyStore();
    daemon.instances = [];
    daemon.models = [];
    const stored = chats.add({ title: "Waiting", messages: [{ role: "user", content: "Still here", thinking: "", ended: "" }] });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    expect(await screen.findByText("Still here")).toBeInTheDocument();
    expect(await screen.findByText(/No model is on this machine\./)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  });

  test("a narrow window opens the list as a drawer by its button, and Escape gives the focus back", async () => {
    // No window is wide enough for the list beside the page.
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: false,
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    const { daemon, chats } = readyStore();
    chats.add({ title: "Narrow" });
    const user = userEvent.setup();
    render(
      <Router hook={memoryLocation({ path: "/chat" }).hook}>
        <PrefsProvider>
          <ApiProvider api={(await signedIn(daemon, chats)).api}>
            <Page title="Chat" strapline="Talk">
              <Chat now={() => 0} frame={microtaskFrame} />
            </Page>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    const button = await screen.findByRole("button", { name: "Conversations" });
    await user.click(button);
    const drawer = await screen.findByRole("dialog", { name: "Conversations" });
    expect(within(drawer).getByRole("link", { name: "Narrow" })).toBeInTheDocument();

    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Conversations" })).not.toBeInTheDocument());
    expect(button).toHaveFocus();
  });

  test("New conversation in the drawer closes it, and the box has the focus", async () => {
    vi.stubGlobal("matchMedia", () => ({
      matches: false,
      media: "",
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    const { daemon, chats } = readyStore();
    const open = chats.add({ title: "Opened" });
    // The button of the drawer sits in the page title, so the page is drawn inside one.
    const location = memoryLocation({ path: `/chat/${open.id}`, record: true });
    const windowApi = await signedIn(daemon, chats);
    render(
      <Router hook={location.hook}>
        <PrefsProvider>
          <ApiProvider api={windowApi.api}>
            <Page title="Chat" strapline="Talk">
              <Chat now={() => 0} frame={microtaskFrame} />
            </Page>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Conversations" }));
    const drawer = await screen.findByRole("dialog", { name: "Conversations" });

    await user.click(within(drawer).getByRole("button", { name: "New conversation" }));

    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Conversations" })).not.toBeInTheDocument());
    expect(location.history.at(-1)).toBe("/chat");
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveFocus();
  });

  test("a failed read of the list at a narrow width says so above the box, with Try again", async () => {
    vi.stubGlobal("matchMedia", () => ({
      matches: false,
      media: "",
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    const { daemon, chats } = readyStore();
    const fetch: Fetch = (input, init) =>
      (init.method ?? "GET") === "GET" && pathOf(input) === "/api/v1/chats"
        ? Promise.resolve(errorResponse(503, "busy", "Spork is busy."))
        : chats.fetch(input, init);
    const made = await signedIn(daemon, chats, fetch);
    await renderAt(daemon, chats, "/chat", made);

    expect(await screen.findByText("Spork could not read the conversations. New messages are not saved.")).toBeVisible();
    expect(screen.getByRole("button", { name: "Try again" })).toBeVisible();
    expect(screen.queryByRole("dialog", { name: "Conversations" })).not.toBeInTheDocument();
  });

  test("the setting turned off elsewhere says so above the open conversation, and keeps saying it", async () => {
    const { daemon, chats } = readyStore();
    await renderAt(daemon, chats, "/chat");
    await say("Kept");
    await screen.findByText("Hello there.");
    await settleUntil(() => chats.writes().length === 2);
    const id = idOf(chats, "Kept");

    act(() => {
      chats.setKeep(false);
    });
    expect(await screen.findByText("Keep conversations is off in Settings.")).toBeInTheDocument();
    // The list is read again after the change. The notice stays.
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.getByText("Keep conversations is off in Settings.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Settings" })).toHaveAttribute("href", "/settings");
    expect(id).toMatch(/^c-/);
  });

  test("deleting the open conversation at a narrow width closes the drawer and gives the box the focus", async () => {
    vi.stubGlobal("matchMedia", () => ({
      matches: false,
      media: "",
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    const { daemon, chats } = readyStore();
    const open = chats.add({ title: "Opened", messages: [{ role: "user", content: "Open text", thinking: "", ended: "" }] });
    const location = memoryLocation({ path: `/chat/${open.id}`, record: true });
    const windowApi = await signedIn(daemon, chats);
    render(
      <Router hook={location.hook}>
        <PrefsProvider>
          <ApiProvider api={windowApi.api}>
            <Page title="Chat" strapline="Talk">
              <Chat now={() => 0} frame={microtaskFrame} />
            </Page>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Conversations" }));
    const drawer = await screen.findByRole("dialog", { name: "Conversations" });
    await user.click(within(drawer).getByRole("button", { name: "Actions for Opened" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    await user.click(within(await screen.findByRole("alertdialog", { name: "Delete this conversation?" })).getByRole("button", { name: "Delete" }));

    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Conversations" })).not.toBeInTheDocument());
    expect(location.history.at(-1)).toBe("/chat");
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Message" })).toHaveFocus());
  });

  test("opening another conversation while a reply streams stops it, and saves it to its own conversation", async () => {
    const { daemon, chats } = readyStore();
    const alpha = chats.add({ title: "Alpha", messages: [] });
    const bravo = chats.add({
      title: "Bravo",
      messages: [
        { role: "user", content: "Bravo question", thinking: "", ended: "" },
        { role: "assistant", content: "Bravo answer", thinking: "", ended: "done" },
      ],
    });
    const bravoBefore = JSON.stringify(chats.conversations.get(bravo.id)?.messages);
    daemon.chatHandler = () => {
      const encoder = new TextEncoder();
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(encoder.encode(chatEvent(textChunk("Part"))));
        },
      });
      return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
    };
    await renderAt(daemon, chats, `/chat/${alpha.id}`);
    await say("Question");
    await screen.findByText("Part");
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });

    await user.click(within(list).getByRole("link", { name: "Bravo" }));

    await waitFor(() => expect(writesTo(chats, alpha.id, "PUT")).toHaveLength(1));
    const save = writesTo(chats, alpha.id, "PUT")[0]?.body as { messages: { content: string; ended: string }[] };
    expect(save.messages.at(-1)).toMatchObject({ content: "Part", ended: "stopped" });
    expect(JSON.stringify(chats.conversations.get(bravo.id)?.messages)).toBe(bravoBefore);
    expect(await screen.findByText("Bravo answer")).toBeInTheDocument();
    expect(screen.queryByText("Part")).not.toBeInTheDocument();
    expect(screen.queryByText("Question")).not.toBeInTheDocument();
  });

  test("a conversation that is left while its save is due is read only after that save", async () => {
    const { daemon, chats } = readyStore();
    const alpha = chats.add({ title: "Alpha", messages: [] });
    chats.add({ title: "Bravo", messages: [] });
    await renderAt(daemon, chats, `/chat/${alpha.id}`);
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });

    // The save of the reply in Alpha waits for the store. Alpha is left and opened again before it lands.
    let release = (): void => undefined;
    chats.writeHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    await say("Fresh");
    await screen.findByText("Hello there.");
    await screen.findByRole("button", { name: "Send" });
    await user.click(within(list).getByRole("link", { name: "Bravo" }));
    await user.click(within(list).getByRole("link", { name: "Alpha" }));
    release();

    expect(await screen.findByText("Hello there.")).toBeInTheDocument();
    expect(screen.getByText("Fresh")).toBeInTheDocument();
  });

  test("Load the conversation again is busy while it runs, and says so when it fails", async () => {
    const { daemon, chats } = readyStore();
    const stored = chats.add({
      title: "Shared",
      messages: [{ role: "user", content: "Old", thinking: "", ended: "" }],
    });
    let failRead = false;
    // The next read of the conversation fails once.
    const fetch: Fetch = (input, init) => {
      if ((init.method ?? "GET") === "GET" && pathOf(input) === `/api/v1/chats/${stored.id}` && failRead) {
        failRead = false;
        return Promise.resolve(errorResponse(503, "busy", "Spork is busy."));
      }
      return chats.fetch(input, init);
    };
    const made = await signedIn(daemon, chats, fetch);
    await renderAt(daemon, chats, `/chat/${stored.id}`, made);
    expect(await screen.findByText("Old")).toBeInTheDocument();
    act(() => {
      chats.changeElsewhere(stored.id, { title: "Changed" });
    });
    await screen.findByText("This conversation changed in another window.");
    const user = userEvent.setup();

    failRead = true;
    await user.click(screen.getByRole("button", { name: "Load the conversation again" }));
    expect(await screen.findByText("Spork could not load the conversation. Try again.")).toBeInTheDocument();

    let release = (): void => undefined;
    chats.readHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    await user.click(screen.getByRole("button", { name: "Load the conversation again" }));
    await waitFor(() => expect(screen.getByRole("button", { name: /Load the conversation again/ })).toHaveAttribute("aria-busy", "true"));
    release();
    await waitFor(() => expect(screen.queryByText("This conversation changed in another window.")).not.toBeInTheDocument());
  });

  test("Rename of another conversation changes its title in the list and the store, and keeps its messages", async () => {
    const { daemon, chats } = readyStore();
    const other = chats.add({ title: "Old name", messages: [{ role: "user", content: "Kept", thinking: "", ended: "" }] });
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });

    await user.click(within(list).getByRole("button", { name: "Actions for Old name" }));
    await user.click(screen.getByRole("menuitem", { name: "Rename" }));
    const field = await screen.findByRole("textbox", { name: "Title" });
    await user.clear(field);
    await user.type(field, "New name{Enter}");

    await waitFor(() => expect(within(list).getByRole("link", { name: "New name" })).toBeInTheDocument());
    expect(chats.conversations.get(other.id)).toMatchObject({
      title: "New name",
      revision: 2,
      messages: [{ role: "user", content: "Kept" }],
    });
  });

  test("Rename of the open conversation during a reply keeps the reply, and its save is not stale", async () => {
    const { daemon, chats } = readyStore();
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
    await renderAt(daemon, chats, "/chat");
    await say("Question");
    await screen.findByText("Part");
    const id = idOf(chats, "Question");
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });

    await user.click(within(list).getByRole("button", { name: "Actions for Question" }));
    await user.click(screen.getByRole("menuitem", { name: "Rename" }));
    const field = await screen.findByRole("textbox", { name: "Title" });
    await user.clear(field);
    await user.type(field, "Renamed{Enter}");
    await waitFor(() => expect(within(list).getByRole("link", { name: "Renamed" })).toBeInTheDocument());

    finish();
    await screen.findByText("Part two");
    await waitFor(() => expect(chats.conversations.get(id)?.messages.at(-1)?.content).toBe("Part two"));
    expect(chats.conversations.get(id)).toMatchObject({ title: "Renamed", revision: 3 });
    expect(writesTo(chats, id, "PUT")).toHaveLength(2);
    expect(screen.queryByText("This conversation changed in another window.")).not.toBeInTheDocument();
  });

  test("the filter keeps the titles that hold its text, shows a line when none does, and is cleared by its button", async () => {
    const { daemon, chats } = readyStore();
    for (let index = 1; index <= 7; index += 1) {
      chats.add({ title: `Trip ${index}` });
    }
    chats.add({ title: "Soup stock", messages: [{ role: "user", content: "needle text", thinking: "", ended: "" }] });
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });
    const filter = within(list).getByRole("searchbox", { name: "Filter by title" });
    expect(within(list).getAllByRole("link")).toHaveLength(8);

    await user.type(filter, "TRIP 3");
    expect(within(list).getAllByRole("link")).toHaveLength(1);
    expect(within(list).getByRole("link", { name: "Trip 3" })).toBeInTheDocument();

    await user.clear(filter);
    await user.type(filter, "needle");
    expect(within(list).queryAllByRole("link")).toHaveLength(0);
    expect(within(list).getByText("No title matches.")).toBeInTheDocument();

    await user.click(within(list).getByRole("button", { name: "Clear the filter" }));
    expect(filter).toHaveValue("");
    expect(filter).toHaveFocus();
    expect(within(list).getAllByRole("link")).toHaveLength(8);
    expect(storedText()).not.toContain("TRIP");
    expect(chats.requests.some((request) => JSON.stringify(request).includes("TRIP"))).toBe(false);
  });

  test("a list of seven conversations has no filter", async () => {
    const { daemon, chats } = readyStore();
    for (let index = 1; index <= 7; index += 1) {
      chats.add({ title: `Trip ${index}` });
    }
    await renderAt(daemon, chats, "/chat");
    const list = await screen.findByRole("navigation", { name: "Conversations" });
    expect(within(list).getAllByRole("link")).toHaveLength(7);
    expect(within(list).queryByRole("searchbox")).not.toBeInTheDocument();
  });

  test("a conversation changed elsewhere can be kept as a new one, which holds the newest reply", async () => {
    const { daemon, chats } = readyStore();
    const replyWith = (text: string) => () =>
      new Response(chatEvent(textChunk(text)) + chatEnd(1), { status: 200, headers: { "Content-Type": "text/event-stream" } });
    daemon.chatHandler = replyWith("Fresh reply");
    await renderAt(daemon, chats, "/chat");
    await say("First");
    await screen.findByText("Fresh reply");
    await settleUntil(() => chats.writes().length === 2);
    const id = idOf(chats, "First");
    chats.changeElsewhere(id, { title: "Changed elsewhere" });

    daemon.chatHandler = replyWith("Newest reply");
    await say("Second");
    await screen.findByText("Newest reply");
    const user = userEvent.setup();
    const keep = await screen.findByRole("button", { name: "Keep as a new conversation" });
    await waitFor(() => expect(keep).toBeEnabled());
    await user.click(keep);

    await waitFor(() => expect(chats.conversations.size).toBe(2));
    const made = [...chats.conversations.values()].find((conversation) => conversation.id !== id);
    expect(made?.messages.at(-1)).toMatchObject({ role: "assistant", content: "Newest reply" });
    expect(chats.conversations.get(id)?.title).toBe("Changed elsewhere");
    expect(screen.queryByText("This conversation changed in another window.")).not.toBeInTheDocument();
  });

  test("after a rename moves the row to today, the focus goes to that row's menu button", async () => {
    const { daemon, chats } = readyStore();
    chats.add({ title: "Older one" });
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });

    await user.click(within(list).getByRole("button", { name: "Actions for Older one" }));
    await user.click(screen.getByRole("menuitem", { name: "Rename" }));
    const field = await screen.findByRole("textbox", { name: "Title" });
    await user.clear(field);
    await user.type(field, "Newer one{Enter}");

    await waitFor(() => expect(within(list).getByRole("button", { name: "Actions for Newer one" })).toHaveFocus());
  });

  test("a rename of a conversation that is not open, refused by the store, keeps the old title and says why", async () => {
    const { daemon, chats } = readyStore();
    const kept = chats.add({ title: "Kept title" });
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });
    chats.refuseWrite = { status: 409, code: "chat_revision_stale", message: "The conversation changed. Load it again." };

    await user.click(within(list).getByRole("button", { name: "Actions for Kept title" }));
    await user.click(screen.getByRole("menuitem", { name: "Rename" }));
    const field = await screen.findByRole("textbox", { name: "Title" });
    await user.type(field, " two{Enter}");

    expect(await screen.findByText("The conversation was not renamed.")).toBeInTheDocument();
    expect(screen.getByText("This conversation changed in another window.")).toBeInTheDocument();
    expect(chats.conversations.get(kept.id)?.title).toBe("Kept title");
    expect(within(list).getByRole("link", { name: "Kept title" })).toBeInTheDocument();
  });

  test("a rename closed while busy, then another conversation opened and the rename refused: the other conversation opens", async () => {
    const { daemon, chats } = readyStore();
    const open = chats.add({ title: "Old name", messages: [{ role: "user", content: "Kept", thinking: "", ended: "" }] });
    chats.add({
      title: "Bravo",
      messages: [
        { role: "user", content: "Bravo question", thinking: "", ended: "" },
        { role: "assistant", content: "Bravo answer", thinking: "", ended: "done" },
      ],
    });
    await renderAt(daemon, chats, `/chat/${open.id}`);
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });
    let release = (): void => undefined;
    chats.writeHold = new Promise<void>((resolve) => {
      release = resolve;
    });

    await user.click(within(list).getByRole("button", { name: "Actions for Old name" }));
    await user.click(screen.getByRole("menuitem", { name: "Rename" }));
    const field = await screen.findByRole("textbox", { name: "Title" });
    await user.clear(field);
    await user.type(field, "New name{Enter}");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Rename the conversation" })).not.toBeInTheDocument());

    await user.click(within(list).getByRole("link", { name: "Bravo" }));
    chats.refuseWrite = { status: 409, code: "chat_revision_stale", message: "The conversation changed. Load it again." };
    release();

    expect(await screen.findByText("Bravo answer")).toBeInTheDocument();
    expect(within(list).getByRole("link", { name: "Old name" })).toBeInTheDocument();
  });

  test("the model button is off while a reply streams", async () => {
    const { daemon, chats } = readyStore();
    daemon.instances = [...daemon.instances, fakeInstance({ id: "i-two", state: "ready", progress: 1, model: "other-model", served_name: "other-model", model_name: "Other Model" })];
    daemon.chatHandler = () => {
      const encoder = new TextEncoder();
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(encoder.encode(chatEvent(textChunk("Part"))));
        },
      });
      return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
    };
    await renderAt(daemon, chats, "/chat");
    expect(await screen.findByRole("button", { name: "Model: Demo Chat 1B" })).toBeEnabled();

    await say("Hello");
    await screen.findByText("Part");

    expect(screen.getByRole("button", { name: "Model: Demo Chat 1B" })).toBeDisabled();
  });

  test("another conversation starts without the chosen model", async () => {
    const { daemon, chats } = readyStore();
    daemon.instances = [...daemon.instances, fakeInstance({ id: "i-two", state: "ready", progress: 1, model: "other-model", served_name: "other-model", model_name: "Other Model" })];
    const stored = chats.add({ title: "Stored", messages: [{ role: "user", content: "Hi", thinking: "", ended: "" }] });
    await renderAt(daemon, chats, `/chat/${stored.id}`);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));
    await user.click(within(screen.getByRole("menu", { name: "Model" })).getByRole("menuitemradio", { name: "Other Model" }));
    await screen.findByRole("button", { name: "Model: Other Model" });
    const list = await screen.findByRole("navigation", { name: "Conversations" });

    await user.click(within(list).getByRole("button", { name: "New conversation" }));

    await waitFor(() => expect(screen.getByRole("button", { name: "Model: Demo Chat 1B" })).toBeInTheDocument());
  });

  test("a filter text stays while the list is short, and applies again at eight", async () => {
    const { daemon, chats } = readyStore();
    const ids: string[] = [];
    for (let index = 1; index <= 8; index += 1) {
      ids.push(chats.add({ title: `Trip ${index}` }).id);
    }
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    const list = await screen.findByRole("navigation", { name: "Conversations" });
    await user.type(within(list).getByRole("searchbox", { name: "Filter by title" }), "Trip 1");
    expect(within(list).getAllByRole("link")).toHaveLength(1);

    act(() => {
      chats.conversations.delete(ids[7] ?? "");
      daemon.publish("chats", { id: "" });
    });
    await waitFor(() => expect(within(list).queryByRole("searchbox")).not.toBeInTheDocument());
    expect(within(list).getAllByRole("link")).toHaveLength(7);

    act(() => {
      chats.add({ title: "Trip 9" });
      daemon.publish("chats", { id: "" });
    });
    const field = await within(list).findByRole("searchbox", { name: "Filter by title" });
    expect(field).toHaveValue("Trip 1");
    expect(within(list).getAllByRole("link")).toHaveLength(1);
  });

  test("at a narrow width the filter works in the drawer, and Escape from a rename gives the focus back to its row", async () => {
    const { daemon, chats } = readyStore();
    for (let index = 1; index <= 8; index += 1) {
      chats.add({ title: `Trip ${index}` });
    }
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: false,
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    const made = await signedIn(daemon, chats);
    render(
      <Router hook={memoryLocation({ path: "/chat" }).hook}>
        <PrefsProvider>
          <ApiProvider api={made.api}>
            <Page title="Chat" strapline="Talk">
              <Chat now={() => 0} frame={microtaskFrame} />
            </Page>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Conversations" }));
    const drawer = await screen.findByRole("dialog", { name: "Conversations" });

    await user.type(within(drawer).getByRole("searchbox", { name: "Filter by title" }), "Trip 2");
    expect(within(drawer).getAllByRole("link")).toHaveLength(1);
    await user.click(within(drawer).getByRole("button", { name: "Actions for Trip 2" }));
    await user.click(screen.getByRole("menuitem", { name: "Rename" }));
    await screen.findByRole("dialog", { name: "Rename the conversation" });
    await user.keyboard("{Escape}");

    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Rename the conversation" })).not.toBeInTheDocument());
    expect(within(drawer).getByRole("button", { name: "Actions for Trip 2" })).toHaveFocus();
    expect(screen.getByRole("dialog", { name: "Conversations" })).toBeInTheDocument();
  });

  test("with one ready model the button names it, and the list has one row", async () => {
    const { daemon, chats } = readyStore();
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));

    expect(within(screen.getByRole("menu", { name: "Model" })).getAllByRole("menuitemradio")).toHaveLength(1);
  });

  test("the model list changes the model of the next message, and the choice survives a change of the fleet", async () => {
    const { daemon, chats } = readyStore();
    const second = fakeInstance({ id: "i-two", state: "ready", progress: 1, model: "other-model", served_name: "other-model", model_name: "Other Model" });
    daemon.instances = [...daemon.instances, second];
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));
    await user.click(within(screen.getByRole("menu", { name: "Model" })).getByRole("menuitemradio", { name: "Other Model" }));
    expect(screen.queryByRole("menu", { name: "Model" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Model: Other Model" })).toHaveFocus();

    act(() => {
      daemon.instances = [...daemon.instances];
      daemon.publish("fleet.instance", daemon.instances[0]);
    });
    await waitFor(() => expect(screen.getByRole("button", { name: "Model: Other Model" })).toBeInTheDocument());
    await say("Hello");
    await waitFor(() => expect(daemon.chats.at(-1)).toMatchObject({ model: "other-model" }));
  });

  test("when the chosen model unloads, the button names the model that is left, and the next message goes to it", async () => {
    const { daemon, chats } = readyStore();
    const second = fakeInstance({ id: "i-two", state: "ready", progress: 1, model: "other-model", served_name: "other-model", model_name: "Other Model" });
    daemon.instances = [...daemon.instances, second];
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));
    await user.click(within(screen.getByRole("menu", { name: "Model" })).getByRole("menuitemradio", { name: "Other Model" }));

    act(() => {
      daemon.instances = daemon.instances.map((instance) => (instance.id === "i-two" ? { ...instance, state: "stopped" } : instance));
      daemon.publish("fleet.instance", daemon.instances[1]);
    });
    await waitFor(() => expect(screen.getByRole("button", { name: "Model: Demo Chat 1B" })).toBeInTheDocument());
    await say("Hello");
    await waitFor(() => expect(daemon.chats.at(-1)).toMatchObject({ model: "demo-chat" }));
  });

  test("at a narrow width New conversation stands beside Conversations once the conversation has a message", async () => {
    const { daemon, chats } = readyStore();
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: false,
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    const made = await signedIn(daemon, chats);
    render(
      <Router hook={memoryLocation({ path: "/chat" }).hook}>
        <PrefsProvider>
          <ApiProvider api={made.api}>
            <Page bare title="Chat" strapline="Talk">
              <Chat now={() => 0} frame={microtaskFrame} />
            </Page>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    expect(screen.queryByRole("button", { name: "New conversation" })).not.toBeInTheDocument();

    await say("Hello");
    await screen.findByText("Hello there.");

    const conversations = screen.getByRole("button", { name: "Conversations" });
    const fresh = screen.getByRole("button", { name: "New conversation" });
    expect(fresh.parentElement).toBe(conversations.parentElement);
  });

  test("instructions, temperature and the longest reply go with each request, and a reload keeps them", async () => {
    const user = userEvent.setup();
    const { daemon, chats } = readyStore();
    daemon.chatHandler = () =>
      new Response(chatEvent(textChunk("Short.")) + chatEnd(1), {
        status: 200,
        headers: { "Content-Type": "text/event-stream" },
      });
    const first = await renderAt(daemon, chats, "/chat");
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Instructions for this conversation" }), "Answer in two sentences.");
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "0,7");
    await user.type(screen.getByRole("textbox", { name: "Longest reply" }), "64");
    await user.click(await screen.findByRole("button", { name: "Settings" }));

    await say("Hi");
    await screen.findByText("Short.");
    await settleUntil(() => chats.writes().length === 2);
    expect(daemon.chats.at(-1)).toMatchObject({
      temperature: 0.7,
      max_tokens: 64,
      messages: [
        { role: "system", content: "Answer in two sentences." },
        { role: "user", content: "Hi" },
      ],
    });
    first.unmount();

    const id = idOf(chats, "Hi");
    await renderAt(daemon, chats, `/chat/${id}`);
    await screen.findByText("Hi");
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    expect(screen.getByRole("textbox", { name: "Instructions for this conversation" })).toHaveValue("Answer in two sentences.");
    expect(screen.getByRole("textbox", { name: "Temperature" })).toHaveValue("0.7");
    expect(screen.getByRole("textbox", { name: "Longest reply" })).toHaveValue("64");
  });

  test("a bad temperature shows its error, is not sent, and is marked on the button", async () => {
    const user = userEvent.setup();
    const { daemon, chats } = readyStore();
    await renderAt(daemon, chats, "/chat");
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "3");
    expect(screen.getByText("Use a number from 0 to 2.")).toBeInTheDocument();
    // The mark shows while the panel is open, so the button is found by the start of its name.
    await user.click(screen.getByRole("button", { name: /^Settings/ }));
    expect(screen.getByRole("button", { name: "Settings: a value is not used" })).toBeInTheDocument();

    await say("Hi");
    await settleUntil(() => chats.writes().length === 2);
    expect(daemon.chats.at(-1)).not.toHaveProperty("temperature");
    expect(idOf(chats, "Hi")).toMatch(/^c-/);
  });

  test("Enter in a settings field sends no message", async () => {
    const user = userEvent.setup();
    const { daemon, chats } = readyStore();
    await renderAt(daemon, chats, "/chat");
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Longest reply" }), "5{Enter}");
    expect(daemon.chats).toHaveLength(0);
    expect(chats.writes()).toHaveLength(0);
  });

  test("the instructions are not in browser storage", async () => {
    const user = userEvent.setup();
    const { daemon, chats } = readyStore();
    await renderAt(daemon, chats, "/chat");
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Instructions for this conversation" }), "Keep this text private.");
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await say("Hi");
    await settleUntil(() => chats.writes().length === 2);
    expect(storedText()).not.toContain("Keep this text private.");
  });

  test("Escape in the settings during a reply closes the panel and does not stop the reply; a second Escape stops it", async () => {
    const user = userEvent.setup();
    const { daemon, chats } = readyStore();
    const encoder = new TextEncoder();
    daemon.chatHandler = () =>
      new Response(
        new ReadableStream<Uint8Array>({
          start(controller) {
            controller.enqueue(encoder.encode(chatEvent(textChunk("Part"))));
          },
        }),
        { status: 200, headers: { "Content-Type": "text/event-stream" } },
      );
    await renderAt(daemon, chats, "/chat");
    await say("Count");
    await screen.findByText("Part");
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Settings of this conversation" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();

    await user.keyboard("{Escape}");
    await screen.findByRole("button", { name: "Send" });
  });

  test("a panel open when the conversation changes sends its values to the conversation it belonged to", async () => {
    const user = userEvent.setup();
    const { daemon, chats } = readyStore();
    const first = chats.add({ title: "First", revision: 1 });
    const second = chats.add({ title: "Second", revision: 1 });
    const { location } = await renderAt(daemon, chats, `/chat/${first.id}`);
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "0.5");

    act(() => location.navigate(`/chat/${second.id}`));
    await settleUntil(() => writesTo(chats, first.id, "PUT").length === 1);
    expect(chats.conversations.get(first.id)?.settings).toMatchObject({ temperature: 0.5 });
    expect(chats.conversations.get(second.id)?.settings).toMatchObject({ temperature: null });
    expect(writesTo(chats, second.id, "PUT")).toHaveLength(0);
  });
});

// The path of a request address, without its query.
function pathOf(input: string): string {
  return new URL(input, "http://workbench.invalid").pathname;
}

// An answer of the error shape, as the daemon sends it.
function errorResponse(status: number, code: string, message: string): Response {
  return new Response(JSON.stringify({ error: { code, message, detail: {} } }), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

// The writes of one conversation with one method, in order.
function writesTo(chats: FakeChats, id: string, method: string) {
  return chats.writes().filter((request) => request.method === method && request.path === `/api/v1/chats/${id}`);
}

describe("a message during a load, through the store", () => {
  // The list beside the page needs a wide window, as in the group above.
  beforeEach(() => {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: query === LIST_QUERY,
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
  });

  test("New conversation during the wait sends nothing, and keeps the text", async () => {
    const { daemon, chats } = readyStore();
    daemon.instances = [
      ...daemon.instances,
      fakeInstance({ id: "i-load", state: "loading", model: "demo-chat-2", model_name: "Demo Chat 2B", served_name: "demo-chat-2" }),
    ];
    await renderAt(daemon, chats, "/chat");
    const user = userEvent.setup();
    await user.type(await screen.findByRole("textbox", { name: "Message" }), "Second{Enter}");
    expect(await screen.findByText("Your message goes to Demo Chat 2B when it is ready.")).toBeInTheDocument();

    const list = await screen.findByRole("navigation", { name: "Conversations" });
    await user.click(within(list).getByRole("button", { name: "New conversation" }));
    expect(await screen.findByRole("textbox", { name: "Message" })).toHaveValue("Second");

    act(() => {
      daemon.updateInstance("i-load", { state: "ready", progress: 1, ready_at: "2026-01-01T00:00:05Z", load_seconds: 3 });
    });
    await waitFor(() => expect(screen.queryByText(/is loading/)).not.toBeInTheDocument());
    expect(daemon.chats).toHaveLength(0);
    expect(await screen.findByRole("textbox", { name: "Message" })).toHaveValue("Second");
  });

  /** A conversation with one reply, and a waiting edit of its message: the box then holds "Second". */
  async function waitingEditInStore(daemon: FakeDaemon, chats: FakeChats, user: ReturnType<typeof userEvent.setup>) {
    await renderAt(daemon, chats, "/chat");
    await say("First");
    await screen.findByText("Hello there.");
    act(() => {
      daemon.instances = [
        ...daemon.instances,
        fakeInstance({ id: "i-load", state: "loading", model: "demo-chat-2", model_name: "Demo Chat 2B", served_name: "demo-chat-2" }),
      ];
      daemon.publish("fleet.instance", daemon.instances[1]);
    });
    await user.click(await screen.findByRole("button", { name: "Edit and send again" }));
    await user.clear(screen.getByRole("textbox", { name: "Edit your last message" }));
    await user.type(screen.getByRole("textbox", { name: "Edit your last message" }), "Second{Enter}");
    await user.click(await screen.findByRole("button", { name: "Replace and send" }));
    await screen.findByText("Your message goes to Demo Chat 2B when it is ready.");
  }

  test("a waiting edit, with New conversation, keeps its text in the draft and sends nothing", async () => {
    const { daemon, chats } = readyStore();
    const user = userEvent.setup();
    await waitingEditInStore(daemon, chats, user);

    const list = await screen.findByRole("navigation", { name: "Conversations" });
    await user.click(within(list).getByRole("button", { name: "New conversation" }));
    expect(await screen.findByRole("textbox", { name: "Message" })).toHaveValue("Second");
    expect(daemon.chats).toHaveLength(1);
  });

  test("a waiting edit, with another conversation opened, keeps its text in the draft and sends nothing", async () => {
    const { daemon, chats } = readyStore();
    chats.add({ title: "Stored", messages: [{ role: "user", content: "Old", thinking: "", ended: "" }] });
    const user = userEvent.setup();
    await waitingEditInStore(daemon, chats, user);

    const list = await screen.findByRole("navigation", { name: "Conversations" });
    await user.click(within(list).getByRole("link", { name: "Stored" }));
    expect(await screen.findByRole("textbox", { name: "Message" })).toHaveValue("Second");
    expect(daemon.chats).toHaveLength(1);
  });

  test("a waiting edit, with the conversation loaded again, keeps its text in the draft and sends nothing", async () => {
    const { daemon, chats } = readyStore();
    const user = userEvent.setup();
    await waitingEditInStore(daemon, chats, user);

    // Another window changes the conversation, so the page says so and offers to load it again.
    act(() => {
      chats.changeElsewhere(idOf(chats, "First"), { title: "Changed elsewhere" });
    });
    await screen.findByText("This conversation changed in another window.");

    await user.click(screen.getByRole("button", { name: "Load the conversation again" }));
    await waitFor(() => expect(screen.queryByText("This conversation changed in another window.")).not.toBeInTheDocument());
    expect(await screen.findByRole("textbox", { name: "Message" })).toHaveValue("Second");
    expect(daemon.chats).toHaveLength(1);
  });
});
