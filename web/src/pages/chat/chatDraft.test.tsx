import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { SESSION_KEY } from "../../api/session";
import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, testApi, type TestApi } from "../../test/api";
import { FakeChats } from "../../test/fakeChats";
import { fetchCalls } from "../../test/fetchLog";
import { chatEnd, chatEvent, ChatStream, FakeDaemon, fakeInstance, fakeModel, textChunk } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { Chat } from "./Chat";
import { ChatDraftProvider, NO_NEW_CHAT, useChatDraft, type NewChat } from "./chatDraft";
import { NO_SETTINGS } from "./chatSettings";
import { LIST_QUERY } from "./useWide";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.restoreAllMocks();
});

// Runs a frame on the next microtask, so a test never waits for a real frame.
const microtaskFrame = (callback: () => void) => {
  let live = true;
  queueMicrotask(() => {
    if (live) {
      callback();
    }
  });
  return () => {
    live = false;
  };
};

function readyDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.instances = [fakeInstance({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 })];
  return daemon;
}

/** Returns a chunk with new thinking, in the field that the engine uses. */
function thinkingChunk(text: string) {
  return {
    id: "chat-1",
    model: "demo-chat",
    choices: [{ index: 0, delta: { reasoning_content: text }, finish_reason: null }],
    usage: null,
  };
}

/** Answers a chat request at once with a short reply. */
function quickReply(text: string): Response {
  return new Response(chatEvent(textChunk(text)) + chatEnd(1), {
    status: 200,
    headers: { "Content-Type": "text/event-stream" },
  });
}

/**
 * A stand-in for another page of the workbench. The button leaves the chat
 * page, so Chat unmounts, and the button after it brings the chat page back.
 */
function Pages({ clock = () => 0 }: { readonly clock?: () => number }) {
  const [onChat, setOnChat] = useState(true);
  return (
    <>
      {onChat ? (
        <>
          <Chat now={clock} frame={microtaskFrame} />
          <button type="button" onClick={() => setOnChat(false)}>
            Go elsewhere
          </button>
        </>
      ) : (
        <>
          <p>Another page</p>
          <button type="button" onClick={() => setOnChat(true)}>
            Back to chat
          </button>
        </>
      )}
    </>
  );
}

/** Renders the pages under one provider, signed in to the daemon. */
async function renderPages(daemon: FakeDaemon, ended = false) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/chat" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <ChatDraftProvider ended={ended}>
            <Pages />
          </ChatDraftProvider>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

async function message() {
  return screen.findByRole("textbox", { name: "Message" });
}

async function leaveAndReturn(user: ReturnType<typeof userEvent.setup>): Promise<void> {
  await user.click(screen.getByRole("button", { name: "Go elsewhere" }));
  expect(screen.queryByRole("textbox", { name: "Message" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "Back to chat" }));
}

describe("the chat draft across a change of page", () => {
  test("keeps the draft when the page unmounts and mounts again", async () => {
    const user = userEvent.setup();
    await renderPages(readyDaemon());

    await user.type(await message(), "Keep this");
    await leaveAndReturn(user);
    expect(await message()).toHaveValue("Keep this");
  });

  test("does not bring back a sent draft", async () => {
    const daemon = readyDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderPages(daemon);

    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    await screen.findByText("Hi.");
    await leaveAndReturn(user);
    expect(await message()).toHaveValue("");
  });

  test("keeps the text of Send again in the box across a change of page", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderPages(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    // Thinking only, with no text of the reply: the message shows as not answered.
    stream.send(chatEvent(thinkingChunk("Let me think.")));
    await within(log).findByText("Let me think.");
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(stream.cancelled).toBe(true));
    await user.type(await message(), "Next one");

    daemon.chatHandler = () => quickReply("Again.");
    await user.click(within(log).getByRole("button", { name: "Send again" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({ messages: [{ role: "user", content: "Hello" }] });
    expect(await message()).toHaveValue("Next one");

    // The page keeps its conversation only while it is open. The draft outlives it.
    await leaveAndReturn(user);
    expect(await message()).toHaveValue("Next one");
  });

  test("writes the draft to no storage, before the send, on the change of page, or on the send", async () => {
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    const daemon = readyDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderPages(daemon);

    await user.type(await message(), "Draft text");
    await leaveAndReturn(user);
    expect(await message()).toHaveValue("Draft text");
    await user.click(screen.getByRole("button", { name: "Send" }));
    await screen.findByText("Hi.");

    const written = setItem.mock.calls.flat().join("\n");
    expect(written).not.toContain("Draft text");
  });

  test("sends no request with the draft before the send", async () => {
    const daemon = readyDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderPages(daemon);

    await user.type(await message(), "Draft text");
    await leaveAndReturn(user);
    const bodies = fetchCalls().map((call) => `${call.url}\n${call.body ?? ""}`);
    expect(bodies.some((text) => text.includes("Draft text"))).toBe(false);

    await user.click(screen.getByRole("button", { name: "Send" }));
    await screen.findByText("Hi.");
    expect(fetchCalls().some((call) => (call.body ?? "").includes("Draft text"))).toBe(true);
  });

  test("starts empty under a new provider, as after a reload", async () => {
    const user = userEvent.setup();
    const view = await renderPages(readyDaemon());
    await user.type(await message(), "Lost on reload");
    view.unmount();

    const { hook } = memoryLocation({ path: "/chat" });
    render(
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={current!.api}>
            <ChatDraftProvider ended={false}>
              <Pages />
            </ChatDraftProvider>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    expect(await message()).toHaveValue("");
  });
});

/** The pages of the workbench, signed in to a daemon whose conversations are kept in the store. */
async function renderPagesOnStore(daemon: FakeDaemon, chats: FakeChats) {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon, { fetch: chats.fetch });
  current = made;
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  const { hook } = memoryLocation({ path: "/chat" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={made.api}>
          <ChatDraftProvider ended={false}>
            <Pages />
          </ChatDraftProvider>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

describe("a new conversation across a change of page", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  test("keeps the settings from before the first message", async () => {
    const user = userEvent.setup();
    await renderPages(readyDaemon());

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "0.5");
    await user.click(screen.getByRole("button", { name: "Settings" }));
    await leaveAndReturn(user);

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    expect(screen.getByRole("textbox", { name: "Temperature" })).toHaveValue("0.5");
  });

  test("keeps the settings of a panel that is open when the page is left", async () => {
    const user = userEvent.setup();
    await renderPages(readyDaemon());

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "0.5");
    await leaveAndReturn(user);

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    expect(screen.getByRole("textbox", { name: "Temperature" })).toHaveValue("0.5");
  });

  test("keeps the chosen model, and loads nothing", async () => {
    const daemon = readyDaemon();
    daemon.models = [fakeModel, { ...fakeModel, id: "other-model", name: "Other Chat 3B", size_bytes: 2_000_000_000 }];
    const user = userEvent.setup();
    await renderPages(daemon);

    await user.click(await screen.findByRole("button", { name: /^Model:/ }));
    await user.click(await screen.findByRole("menuitemradio", { name: "Other Chat 3B" }));
    expect(await screen.findByRole("button", { name: "Model: Other Chat 3B" })).toBeInTheDocument();
    await leaveAndReturn(user);

    expect(await screen.findByRole("button", { name: "Model: Other Chat 3B" })).toBeInTheDocument();
    expect(daemon.starts).toEqual([]);
  });

  test("a sent message ends the kept settings", async () => {
    const daemon = readyDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderPages(daemon);

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "0.5");
    await user.click(screen.getByRole("button", { name: "Settings" }));
    await user.type(await message(), "Hello{Enter}");
    await screen.findByText("Hi.");
    await leaveAndReturn(user);

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    expect(screen.getByRole("textbox", { name: "Temperature" })).toHaveValue("");
  });

  test("New conversation starts without the kept settings", async () => {
    // The list is beside the page, so its New conversation button shows.
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: query === LIST_QUERY,
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    }));
    const daemon = readyDaemon();
    const chats = new FakeChats(daemon);
    const user = userEvent.setup();
    await renderPagesOnStore(daemon, chats);

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "0.5");
    await user.click(screen.getByRole("button", { name: "Settings" }));
    const list = await screen.findByRole("navigation", { name: "Conversations" });
    await user.click(within(list).getByRole("button", { name: "New conversation" }));
    await leaveAndReturn(user);

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    expect(screen.getByRole("textbox", { name: "Temperature" })).toHaveValue("");
  });
});

/** Shows the kept values of a new conversation, and keeps a value when it is pressed. */
function NewChatProbe({ onValue }: { readonly onValue: (value: NewChat) => void }) {
  const { newChat, setNewChat } = useChatDraft();
  onValue(newChat);
  return (
    <button
      type="button"
      onClick={() => setNewChat({ settings: { ...NO_SETTINGS, instructions: "Kept" }, chosen: null })}
    >
      Keep
    </button>
  );
}

/** Shows the draft that the hook gives, and a box that types into it. */
function DraftProbe() {
  const { draft, setDraft } = useChatDraft();
  return (
    <>
      <p>draft:{draft}</p>
      <input aria-label="Probe" value={draft} onChange={(event) => setDraft(event.target.value)} />
    </>
  );
}

describe("the edit across a change of page", () => {
  test("an edit ends when the page is left, and the earlier draft returns", async () => {
    const daemon = readyDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderPages(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText("Hi.");
    await user.type(await message(), "Draft");
    await user.click(screen.getByRole("button", { name: "Edit and send again" }));
    expect(screen.getByRole("textbox", { name: "Edit your last message" })).toHaveValue("Hello");

    await leaveAndReturn(user);
    expect(await message()).toHaveValue("Draft");
    expect(screen.queryByRole("textbox", { name: "Edit your last message" })).not.toBeInTheDocument();
    expect(daemon.chats).toHaveLength(1);
  });
});

describe("useChatDraft", () => {
  test("keeps its own draft when no provider is above it", async () => {
    const user = userEvent.setup();
    const view = render(<DraftProbe />);
    await user.type(screen.getByRole("textbox", { name: "Probe" }), "Local");
    expect(screen.getByText("draft:Local")).toBeInTheDocument();
    view.unmount();
    render(<DraftProbe />);
    expect(screen.getByText("draft:")).toBeInTheDocument();
  });

  test("empties the draft when the session ends, and keeps it empty until a new one", async () => {
    const user = userEvent.setup();
    const view = render(
      <ChatDraftProvider ended={false}>
        <DraftProbe />
      </ChatDraftProvider>,
    );
    await user.type(screen.getByRole("textbox", { name: "Probe" }), "Signed in");
    expect(screen.getByText("draft:Signed in")).toBeInTheDocument();

    view.rerender(
      <ChatDraftProvider ended={true}>
        <DraftProbe />
      </ChatDraftProvider>,
    );
    expect(screen.getByText("draft:")).toBeInTheDocument();

    view.rerender(
      <ChatDraftProvider ended={false}>
        <DraftProbe />
      </ChatDraftProvider>,
    );
    expect(screen.getByText("draft:")).toBeInTheDocument();
  });

  test("drops the kept settings of a new conversation when the session ends", async () => {
    const user = userEvent.setup();
    const seen: NewChat[] = [];
    const view = render(
      <ChatDraftProvider ended={false}>
        <NewChatProbe onValue={(value) => seen.push(value)} />
      </ChatDraftProvider>,
    );
    await user.click(screen.getByRole("button", { name: "Keep" }));
    expect(seen.at(-1)?.settings.instructions).toBe("Kept");

    view.rerender(
      <ChatDraftProvider ended={true}>
        <NewChatProbe onValue={(value) => seen.push(value)} />
      </ChatDraftProvider>,
    );
    expect(seen.at(-1)).toBe(NO_NEW_CHAT);
  });
});

/** The app's gate: the chat page is drawn only while the session has not ended. Its provider stays above it. */
function Gated({ ended }: { readonly ended: boolean }) {
  return (
    <ChatDraftProvider ended={ended}>
      {ended ? <p>Signed out</p> : <Chat now={() => 0} frame={microtaskFrame} />}
    </ChatDraftProvider>
  );
}

describe("the end of the session with the chat page open", () => {
  /** Renders the gate under one provider, signed in. Returns the view and the tree for each state of the session. */
  async function renderGated() {
    const made = await signedInApi(readyDaemon());
    current = made;
    const { hook } = memoryLocation({ path: "/chat" });
    const tree = (ended: boolean) => (
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={made.api}>
            <Gated ended={ended} />
          </ApiProvider>
        </PrefsProvider>
      </Router>
    );
    return { view: render(tree(false)), tree };
  }

  test("the instructions and the limits do not come back when the session ends with the panel open", async () => {
    const user = userEvent.setup();
    const { view, tree } = await renderGated();

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Instructions for this conversation" }), "Private text");
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "0.5");
    view.rerender(tree(true));
    expect(screen.getByText("Signed out")).toBeInTheDocument();

    view.rerender(tree(false));
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    expect(screen.getByRole("textbox", { name: "Instructions for this conversation" })).toHaveValue("");
    expect(screen.getByRole("textbox", { name: "Temperature" })).toHaveValue("");
  });

  test("a typed message does not come back when the session ends", async () => {
    const user = userEvent.setup();
    const { view, tree } = await renderGated();

    await user.type(await message(), "Unsent words");
    view.rerender(tree(true));
    expect(screen.getByText("Signed out")).toBeInTheDocument();

    view.rerender(tree(false));
    expect(await message()).toHaveValue("");
  });
});
