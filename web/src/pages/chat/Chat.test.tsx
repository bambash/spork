import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { consoleLines } from "../../test/fetchLog";
import type { Instance, PrepOverview } from "../../api/types.gen";
import { FailureStopFailed, ReplaceUnloadStarted } from "../../api/types.gen";
import {
  chatEnd,
  chatEvent,
  ChatStream,
  FakeDaemon,
  fakeEngine,
  fakeInstance,
  fakeModel,
  progressChunk,
  textChunk,
} from "../../test/fakeDaemon";
import type { ClipboardWriter } from "../../ui/useCopy";
import { ChatDraftProvider } from "./chatDraft";
import { STOP_DOUBLE_CLICK_MS } from "./MessageBox";
import type { LogScroller } from "./followEnd";
import type * as MarkdownParser from "./markdownParser";
import { Chat } from "./Chat";

// The number of parses of a reply: each call that reads the text of a reply.
const parses = vi.hoisted(() => ({ count: 0 }));

vi.mock("./markdownParser", async (importOriginal) => {
  const actual = await importOriginal<typeof MarkdownParser>();
  return {
    ...actual,
    parseBlockLines: (...args: Parameters<typeof actual.parseBlockLines>) => {
      parses.count += 1;
      return actual.parseBlockLines(...args);
    },
  };
});

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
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

/** Renders the chat page signed in to the daemon, with a clock the test sets. */
async function renderChat(
  daemon: FakeDaemon,
  clock: { now: number } = { now: 0 },
  extra: { scroller?: LogScroller; clipboard?: ClipboardWriter } = {},
) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/chat" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Chat now={() => clock.now} frame={microtaskFrame} {...extra} />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/**
 * A log scroller that holds its position. The page is 1000 px and the window
 * 400 px, so the end is at top 600. moveTo fires the scroll event, as a move of
 * the reader does.
 */
function fakeScroller() {
  const state = { top: 0, viewport: 400, content: 1000 };
  const listeners: { onScroll: () => void; onResize: () => void }[] = [];
  const calls = { toEnd: 0 };
  const scroller: LogScroller = {
    position: () => ({ ...state }),
    toEnd() {
      calls.toEnd += 1;
      state.top = state.content - state.viewport;
    },
    listen(onScroll, onResize) {
      const entry = { onScroll, onResize };
      listeners.push(entry);
      return () => {
        listeners.splice(listeners.indexOf(entry), 1);
      };
    },
  };
  const moveTo = (top: number): void => {
    state.top = top;
    act(() => {
      for (const listener of [...listeners]) {
        listener.onScroll();
      }
    });
  };
  // A change of the window size, as the browser reports it.
  const resize = (): void => {
    act(() => {
      for (const listener of [...listeners]) {
        listener.onResize();
      }
    });
  };
  return { scroller, calls, moveTo, resize };
}

function readyDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.instances = [fakeInstance({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 })];
  return daemon;
}

/** Returns a chunk with new thinking, in the field that the engine uses. */
function thinkingChunk(text: string, field: "reasoning_content" | "reasoning" = "reasoning_content") {
  return { id: "chat-1", model: "demo-chat", choices: [{ index: 0, delta: { [field]: text }, finish_reason: null }], usage: null };
}

/** Answers a chat request at once with a short reply. */
function quickReply(text: string): Response {
  return new Response(chatEvent(textChunk(text)) + chatEnd(1), {
    status: 200,
    headers: { "Content-Type": "text/event-stream" },
  });
}

/**
 * Frames that a test runs by hand. A frame that is cancelled leaves the queue,
 * and the count of cancelled frames shows the cancels.
 */
function manualFrames() {
  const queued: (() => void)[] = [];
  const cancelled = { count: 0 };
  const frame = (callback: () => void) => {
    queued.push(callback);
    return () => {
      cancelled.count += 1;
      const at = queued.indexOf(callback);
      if (at !== -1) {
        queued.splice(at, 1);
      }
    };
  };
  const runAll = (): void => {
    for (const callback of queued.splice(0)) {
      act(() => callback());
    }
  };
  return { frame, queued, cancelled, runAll };
}

/** The copy button of the item at index in the log: 0 copies the first message, 1 its reply. */
function copyButton(log: HTMLElement, index: number): HTMLElement {
  const button = within(log).getAllByRole("button", { name: "Copy" }).at(index);
  if (button === undefined) {
    throw new Error(`no copy button at ${index}`);
  }
  return button;
}

/** Renders the chat page with a frame scheduler the test gives. */
async function renderChatWithFrames(daemon: FakeDaemon, frame: (callback: () => void) => () => void) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/chat" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Chat now={() => 0} frame={frame} />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/** Waits for the form of the page, then returns its message field. */
async function message() {
  return screen.findByRole("textbox", { name: "Message" });
}

describe("Chat", () => {
  test("sends to the ready model and shows the reply as it streams", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const clock = { now: 0 };
    const user = userEvent.setup();
    await renderChat(daemon, clock);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    expect(within(log).getByText("Hello")).toBeInTheDocument();
    expect(within(log).getByText("Waiting for the reply")).toBeInTheDocument();

    stream.send(chatEvent(textChunk("Hi")));
    expect(await within(log).findByText("Hi")).toBeInTheDocument();
    clock.now = 2000;
    stream.send(chatEvent(textChunk(" there")));
    expect(await within(log).findByText("Hi there")).toBeInTheDocument();
    stream.send(chatEnd(51));
    expect(await within(log).findByText(/25\s+tok\/s for this reply/)).toBeInTheDocument();

    expect(daemon.chats[0]).toEqual({
      model: "demo-chat",
      messages: [{ role: "user", content: "Hello" }],
      stream: true,
      stream_options: { include_usage: true },
    });
  });

  test("sends the conversation so far with the next message", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    expect(await screen.findByText("Hello there.")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());

    await user.type(await message(), "Again{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({
      messages: [
        { role: "user", content: "Hello" },
        { role: "assistant", content: "Hello there." },
        { role: "user", content: "Again" },
      ],
    });
  });

  test("stops a reply, and the stream ends", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    stream.send(chatEvent(textChunk("Hi")));
    await screen.findByText("Hi");
    const button = screen.getByRole("button", { name: "Stop" });
    await user.click(button);

    await waitFor(() => expect(stream.cancelled).toBe(true));
    expect(await screen.findByText(/Stopped\. The text above/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBe(button);
    expect(document.activeElement).toBe(button);
  });

  test("stops a reply with Escape", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    stream.send(chatEvent(textChunk("Hi")));
    await screen.findByText("Hi");
    await user.keyboard("{Escape}");

    await waitFor(() => expect(stream.cancelled).toBe(true));
    expect(await screen.findByText(/Stopped\. The text above/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument();
  });

  test("says that a reply was cut off, and keeps the text", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    stream.send(chatEvent(textChunk("Hi")));
    await screen.findByText("Hi");
    stream.cut();

    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("The reply was cut off.")).toBeInTheDocument();
    expect(screen.getByText("Hi")).toBeInTheDocument();
  });

  test("shows the error body of a refused message", async () => {
    const daemon = readyDaemon();
    daemon.chatHandler = () =>
      new Response(
        JSON.stringify({
          error: {
            message: "No model is running. Load one first.",
            type: "server_error",
            param: null,
            code: "no_model_running",
          },
        }),
        { status: 503, headers: { "Content-Type": "application/json" } },
      );
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("The model did not reply.")).toBeInTheDocument();
    expect(within(alert).getByText("No model is running. Load one first.")).toBeInTheDocument();
  });

  test("offers Models when no model is ready, and says when one is loading", async () => {
    const empty = new FakeDaemon();
    empty.models = [];
    const first = await renderChat(empty);
    expect(await screen.findByText("No model is on this machine.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");
    first.unmount();
    current?.api.stop();

    const loading = new FakeDaemon();
    loading.instances = [fakeInstance({ state: "loading", progress: 0.2 })];
    await renderChat(loading);
    expect(
      await screen.findByText("Demo Chat 1B is loading. A message that you send now waits until it is ready."),
    ).toBeInTheDocument();
  });

  test("writes no prompt and no reply to storage or the console", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    stream.send(chatEvent(textChunk("Hi")));
    stream.send(chatEvent(textChunk(" there")));
    stream.send(chatEnd(2));
    await screen.findByText("Hi there");
    await user.type(await message(), "Draft only");

    const stored = Object.keys(window.localStorage)
      .map((key) => `${key}=${window.localStorage.getItem(key) ?? ""}`)
      .join("\n");
    const logged = consoleLines().join("\n");
    for (const text of [stored, logged, storedText()]) {
      expect(text).not.toContain("Hello");
      expect(text).not.toContain("Hi there");
      expect(text).not.toContain("Draft only");
    }
  });

  test("shows the thinking while it arrives, then the reply, and sends no thinking back", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(thinkingChunk("Let me ")));
    stream.send(chatEvent(thinkingChunk("think.", "reasoning")));
    expect(await within(log).findByText("Let me think.")).toBeInTheDocument();
    expect(within(log).queryByText("Waiting for the reply")).not.toBeInTheDocument();
    expect(within(log).getByText("Thinking")).toBeInTheDocument();
    const details = log.querySelector("details");
    expect(details).toHaveAttribute("open");

    stream.send(chatEvent(textChunk("Hi there.")));
    expect(await within(log).findByText("Hi there.")).toBeInTheDocument();
    expect(details).not.toHaveAttribute("open");
    expect(within(log).getByText("Thinking before the reply")).toBeInTheDocument();
    stream.send(chatEnd(5));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());

    daemon.chatHandler = () => quickReply("Fine.");
    await user.type(await message(), "Again{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({
      messages: [
        { role: "user", content: "Hello" },
        { role: "assistant", content: "Hi there." },
        { role: "user", content: "Again" },
      ],
    });
  });

  test("splits a <think> block at the start of the reply into thinking and reply", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(textChunk("<thi")));
    stream.send(chatEvent(textChunk("nk>Plan the greeting.")));
    expect(await within(log).findByText("Plan the greeting.")).toBeInTheDocument();
    expect(log.querySelector("details")).toHaveAttribute("open");
    expect(within(log).queryByText(/<think>/)).not.toBeInTheDocument();

    stream.send(chatEvent(textChunk("</think>\n\nHi there.")));
    expect(await within(log).findByText("Hi there.")).toBeInTheDocument();
    expect(log.querySelector("details")).not.toHaveAttribute("open");
    stream.send(chatEnd(9));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());

    daemon.chatHandler = () => quickReply("Fine.");
    await user.type(await message(), "Again{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({
      messages: [
        { role: "user", content: "Hello" },
        { role: "assistant", content: "Hi there." },
        { role: "user", content: "Again" },
      ],
    });
  });

  test("leaves a reply stopped before its first word out of the next request, and offers the message again", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(thinkingChunk("Let me think.")));
    await within(log).findByText("Let me think.");
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(stream.cancelled).toBe(true));

    expect(await within(log).findByText(/^Not answered\./)).toBeInTheDocument();
    expect(within(log).queryByText("Let me think.")).not.toBeInTheDocument();
    expect(within(log).queryByText(/Stopped\. The text above/)).not.toBeInTheDocument();
    expect(within(log).getAllByRole("listitem")).toHaveLength(1);

    daemon.chatHandler = () => quickReply("Hi.");
    await user.click(within(log).getByRole("button", { name: "Send again" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({ messages: [{ role: "user", content: "Hello" }] });
    expect(await message()).toHaveValue("");
  });

  test("sends a reply stopped after some text as the assistant turn", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(textChunk("Hi")));
    await within(log).findByText("Hi");
    await user.click(screen.getByRole("button", { name: "Stop" }));
    expect(await within(log).findByText(/Stopped\. The text above/)).toBeInTheDocument();
    expect(within(log).queryByText(/^Not answered\./)).not.toBeInTheDocument();

    daemon.chatHandler = () => quickReply("Fine.");
    await user.type(await message(), "Again{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({
      messages: [
        { role: "user", content: "Hello" },
        { role: "assistant", content: "Hi" },
        { role: "user", content: "Again" },
      ],
    });
  });

  test("adds a line with Shift+Enter and sends with Enter", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    const box = await message();
    await user.type(box, "Line one{Shift>}{Enter}{/Shift}Line two");
    expect(box).toHaveValue("Line one\nLine two");
    expect(daemon.chats).toHaveLength(0);

    await user.keyboard("{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    expect(daemon.chats[0]).toMatchObject({ messages: [{ role: "user", content: "Line one\nLine two" }] });
    expect(box).toHaveValue("");
  });

  test("sends a message again at once and keeps the draft in the box", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(thinkingChunk("Let me think.")));
    await within(log).findByText("Let me think.");
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(stream.cancelled).toBe(true));
    await user.type(await message(), "Next one");

    daemon.chatHandler = () => quickReply("Hi.");
    await user.click(within(log).getByRole("button", { name: "Send again" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({ messages: [{ role: "user", content: "Hello" }] });
    expect(await message()).toHaveValue("Next one");
  });

  test("refuses Send again while a reply streams", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(thinkingChunk("Let me think.")));
    await within(log).findByText("Let me think.");
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(stream.cancelled).toBe(true));

    const next = new ChatStream();
    daemon.chatHandler = () => next.response;
    await user.type(await message(), "Second{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    const again = within(log).getByRole("button", { name: "Send again" });
    expect(again).toBeDisabled();
    await user.click(again);
    expect(daemon.chats).toHaveLength(2);
  });

  test("keeps the draft when the model is swapped", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Keep this");
    act(() => {
      daemon.instances = [readyOther()];
      daemon.publish("fleet.instance", daemon.instances[0]);
    });
    expect(await screen.findByText(/Demo Chat 2B/)).toBeInTheDocument();
    expect(await message()).toHaveValue("Keep this");
  });

  test("keeps the draft while the model loads", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Keep this");
    act(() => {
      daemon.instances = [fakeInstance({ state: "loading", progress: 0.5 })];
      daemon.publish("fleet.instance", daemon.instances[0]);
    });
    expect(
      await screen.findByText("Demo Chat 1B is loading. A message that you send now waits until it is ready."),
    ).toBeInTheDocument();

    act(() => {
      daemon.instances = [readyDaemonInstance()];
      daemon.publish("fleet.instance", daemon.instances[0]);
    });
    expect(await message()).toHaveValue("Keep this");
  });

  test("keeps the draft when the fleet read fails", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Keep this");
    act(() => {
      daemon.fleet = "off";
      daemon.publish("fleet.instance", readyDaemonInstance());
    });
    expect(await screen.findByText("Serving is not available")).toBeInTheDocument();

    act(() => {
      daemon.fleet = "on";
      daemon.publish("fleet.instance", readyDaemonInstance());
    });
    expect(await message()).toHaveValue("Keep this");
  });

  test("stores no draft in browser storage, before Send or after it", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Draft text");
    expect(daemon.chats).toHaveLength(0);
    expect(storedText()).not.toContain("Draft text");

    await user.keyboard("{Enter}");
    stream.send(chatEvent(textChunk("Hi")));
    await screen.findByText("Hi");
    expect(storedText()).not.toContain("Draft text");
    expect(consoleLines().join("\n")).not.toContain("Draft text");
    stream.send(chatEnd(1));
  });

  test("closes the thinking after the reply ends", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(thinkingChunk("Let me think.")));
    await within(log).findByText("Let me think.");
    const details = log.querySelector("details");
    expect(details).toHaveAttribute("open");

    stream.send(chatEvent(textChunk("Hi there.")));
    await within(log).findByText("Hi there.");
    stream.send(chatEnd(5));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    expect(details).not.toHaveAttribute("open");
    expect(within(log).getByText("Thinking before the reply")).toBeInTheDocument();
  });

  test("keeps the thinking closed after the user closes it during the stream", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(thinkingChunk("Let me ")));
    await within(log).findByText("Let me");
    const details = log.querySelector("details");
    expect(details).toHaveAttribute("open");

    await user.click(within(log).getByText("Thinking"));
    expect(details).not.toHaveAttribute("open");
    stream.send(chatEvent(thinkingChunk("more.", "reasoning")));
    await within(log).findByText(/more\./);
    expect(details).not.toHaveAttribute("open");
  });

  test("shows a never-closed think block as closed thinking, and offers Send again", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(textChunk("<think>Plan the greeting")));
    await within(log).findByText("Plan the greeting");
    stream.send(chatEnd(4));

    expect(await within(log).findByText(/^Not answered\./)).toBeInTheDocument();
    expect(log.querySelector("details")).not.toHaveAttribute("open");
    expect(within(log).getByText("Thinking before the reply")).toBeInTheDocument();
    expect(within(log).getByRole("button", { name: "Send again" })).toBeEnabled();
  });
  test("parses a burst of tokens once per frame", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const frames = manualFrames();
    const user = userEvent.setup();
    await renderChatWithFrames(daemon, frames.frame);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    parses.count = 0;
    // Ten reads of one hundred tokens each. A frame runs after each read.
    const burst = chatEvent(textChunk("x")).repeat(100);
    for (let frameNumber = 0; frameNumber < 10; frameNumber += 1) {
      stream.send(burst);
      await waitFor(() => expect(frames.queued).toHaveLength(1));
      frames.runAll();
    }
    stream.send(chatEnd(1000));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    expect(within(log).getByText("x".repeat(1000))).toBeInTheDocument();
    expect(parses.count).toBeLessThanOrEqual(11);
  });

  test("shows all text after a stop, without a frame", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const frames = manualFrames();
    const user = userEvent.setup();
    await renderChatWithFrames(daemon, frames.frame);

    await user.type(await message(), "Hello{Enter}");
    stream.send(chatEvent(textChunk("Hi there")));
    await waitFor(() => expect(frames.queued).toHaveLength(1));
    await user.click(screen.getByRole("button", { name: "Stop" }));
    expect(await screen.findByText("Hi there")).toBeInTheDocument();
    expect(await screen.findByText(/Stopped\. The text above/)).toBeInTheDocument();
    expect(frames.queued).toHaveLength(0);
  });

  test("shows all text when the reply ends, without a frame", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const frames = manualFrames();
    const user = userEvent.setup();
    await renderChatWithFrames(daemon, frames.frame);

    await user.type(await message(), "Hello{Enter}");
    stream.send(chatEvent(textChunk("Hi there.")) + chatEnd(2));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    expect(screen.getByText("Hi there.")).toBeInTheDocument();
    expect(frames.queued).toHaveLength(0);
  });

  test("drops the frame that was to update a reply when the page leaves", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const frames = manualFrames();
    const user = userEvent.setup();
    const view = await renderChatWithFrames(daemon, frames.frame);

    await user.type(await message(), "Hello{Enter}");
    stream.send(chatEvent(textChunk("Hi")));
    await waitFor(() => expect(frames.queued).toHaveLength(1));
    view.unmount();
    expect(frames.cancelled.count).toBe(1);
    expect(frames.queued).toHaveLength(0);
  });
});

describe("Chat layout", () => {
  test("shows the model button and one line without a message, and no header", async () => {
    await renderChat(readyDaemon());
    expect(await screen.findByRole("button", { name: "Model: Demo Chat 1B" })).toBeInTheDocument();
    expect(screen.getByText("Write a message to start the conversation.")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 2 })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New conversation" })).not.toBeInTheDocument();
    expect(screen.queryByRole("log")).not.toBeInTheDocument();
  });

  test("Escape with the model list open during no reply closes the list and sends nothing", async () => {
    const daemon = readyDaemon();
    await renderChat(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));
    expect(screen.getByRole("menu", { name: "Model" })).toBeInTheDocument();

    await user.keyboard("{Escape}");

    expect(screen.queryByRole("menu", { name: "Model" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Model: Demo Chat 1B" })).toHaveFocus();
    expect(daemon.chats).toHaveLength(0);
  });

  test("keeps the same text area, with the focus, after the first send", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    const box = await message();
    await user.type(box, "Hello{Enter}");
    await screen.findByRole("log", { name: "Conversation" });
    expect(await message()).toBe(box);
    expect(box).toHaveFocus();
    stream.send(chatEnd(1));
  });

  test("copies the reply without the thinking, from the field and from a think block", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const clipboard = { writeText: vi.fn().mockResolvedValue(undefined) };
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { clipboard });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(thinkingChunk("Field thought.")));
    stream.send(chatEvent(textChunk("<think>Block thought.</think>\n\nHi there.")));
    await within(log).findByText("Hi there.");
    stream.send(chatEnd(3));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());

    await user.click(copyButton(log, 1));
    expect(clipboard.writeText).toHaveBeenCalledWith("Hi there.");
    expect(await within(log).findByRole("button", { name: "Copied" })).toBeInTheDocument();
  });

  test("copies the message of the person", async () => {
    const daemon = readyDaemon();
    const clipboard = { writeText: vi.fn().mockResolvedValue(undefined) };
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { clipboard });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Hello there.");
    await user.click(copyButton(log, 0));
    expect(clipboard.writeText).toHaveBeenCalledWith("Hello");
  });

  test("selects the text when the clipboard refuses, and says so", async () => {
    const daemon = readyDaemon();
    const clipboard = { writeText: vi.fn().mockRejectedValue(new Error("refused")) };
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { clipboard });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Hello there.");
    await user.click(copyButton(log, 0));
    expect(await within(log).findByText("Selected. Copy it with Ctrl+C.")).toBeInTheDocument();
    expect(window.getSelection()?.toString()).toContain("Hello");
  });

  test("Try again drops the last reply and sends its message with the earlier history", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText("Hello there.");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    daemon.chatHandler = () => quickReply("Fine.");
    await user.type(await message(), "Again{Enter}");
    const log = screen.getByRole("log", { name: "Conversation" });
    await within(log).findByText("Fine.");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());

    daemon.chatHandler = () => quickReply("Second try.");
    await user.click(within(log).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(3));
    expect(daemon.chats[2]).toMatchObject({
      messages: [
        { role: "user", content: "Hello" },
        { role: "assistant", content: "Hello there." },
        { role: "user", content: "Again" },
      ],
    });
    expect(await within(log).findByText("Second try.")).toBeInTheDocument();
    expect(within(log).queryByText("Fine.")).not.toBeInTheDocument();
    expect(within(log).getAllByRole("listitem")).toHaveLength(4);
  });

  test("Try again keeps the draft", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Hello there.");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    await user.type(await message(), "Draft");
    await user.click(within(log).getByRole("button", { name: "Try again" }));
    expect(await message()).toHaveValue("Draft");
  });

  test("Try again is on the last reply only, and not while a reply streams", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Hello there.");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());

    daemon.chatHandler = () => stream.response;
    await user.type(await message(), "Again{Enter}");
    stream.send(chatEvent(textChunk("Fine.")));
    await within(log).findByText("Fine.");
    expect(within(log).queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
    stream.send(chatEnd(1));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    expect(within(log).getAllByRole("button", { name: "Try again" })).toHaveLength(1);
  });

  test("Try again is not offered on a message without an answer", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(thinkingChunk("Let me think.")));
    await within(log).findByText("Let me think.");
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(stream.cancelled).toBe(true));
    expect(await within(log).findByText(/^Not answered\./)).toBeInTheDocument();
    expect(within(log).queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
  });

  test("Try again works after a cut reply that has text", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(textChunk("Hi")));
    await within(log).findByText("Hi");
    stream.cut();
    await within(log).findByText("The reply was cut off.");

    daemon.chatHandler = () => quickReply("Second.");
    await user.click(within(log).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({ messages: [{ role: "user", content: "Hello" }] });
    expect(await within(log).findByText("Second.")).toBeInTheDocument();
  });

  test("Escape stops a reply when the focus is on the Stop button, with one key press", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    stream.send(chatEvent(textChunk("Hi")));
    await screen.findByText("Hi");
    const stop = screen.getByRole("button", { name: "Stop" });
    act(() => stop.focus());
    expect(stop).toHaveFocus();
    await user.keyboard("{Escape}");

    await waitFor(() => expect(stream.cancelled).toBe(true));
    expect(await screen.findByText(/Stopped\. The text above/)).toBeInTheDocument();
  });

  test("an Enter that ends a composition sends nothing", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    const box = await message();
    await user.type(box, "Hello");
    fireEvent.keyDown(box, { key: "Enter", isComposing: true });
    expect(box).toHaveValue("Hello");
    expect(daemon.chats).toHaveLength(0);
  });

  test("follows the reply while at the end: the log is taken to its end with each piece", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { scroller, calls } = fakeScroller();
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { scroller });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    const before = calls.toEnd;
    stream.send(chatEvent(textChunk("Hi")));
    await within(log).findByText("Hi");
    const afterFirst = calls.toEnd;
    expect(afterFirst).toBeGreaterThan(before);
    stream.send(chatEvent(textChunk(" there")));
    await within(log).findByText("Hi there");
    expect(calls.toEnd).toBeGreaterThan(afterFirst);
    stream.send(chatEnd(2));
  });

  test("does not move after the reader scrolls up during a stream, and shows the button", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { scroller, calls, moveTo } = fakeScroller();
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { scroller });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(textChunk("Hi")));
    await within(log).findByText("Hi");
    moveTo(100);
    expect(await screen.findByRole("button", { name: "Go to the latest message" })).toBeInTheDocument();

    const before = calls.toEnd;
    stream.send(chatEvent(textChunk(" there")));
    await within(log).findByText("Hi there");
    expect(calls.toEnd).toBe(before);
    stream.send(chatEnd(2));
  });

  test("the button goes to the end, moves the focus to the log, and goes away", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { scroller, calls, moveTo } = fakeScroller();
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { scroller });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(textChunk("Hi")));
    await within(log).findByText("Hi");
    moveTo(100);
    const latest = await screen.findByRole("button", { name: "Go to the latest message" });

    const before = calls.toEnd;
    await user.click(latest);
    expect(calls.toEnd).toBeGreaterThan(before);
    expect(log).toHaveFocus();
    expect(screen.queryByRole("button", { name: "Go to the latest message" })).not.toBeInTheDocument();
    stream.send(chatEnd(2));
  });

  test("the log takes the focus when the button goes away under it", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { scroller, moveTo } = fakeScroller();
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { scroller });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(textChunk("Hi")));
    await within(log).findByText("Hi");
    moveTo(100);
    const latest = await screen.findByRole("button", { name: "Go to the latest message" });
    act(() => latest.focus());

    moveTo(600);
    expect(screen.queryByRole("button", { name: "Go to the latest message" })).not.toBeInTheDocument();
    expect(log).toHaveFocus();
    stream.send(chatEnd(2));
  });

  test("the focus stays in the box when the button goes away", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const { scroller, moveTo } = fakeScroller();
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { scroller });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(textChunk("Hi")));
    await within(log).findByText("Hi");
    moveTo(100);
    await screen.findByRole("button", { name: "Go to the latest message" });
    const box = await message();
    act(() => box.focus());

    moveTo(600);
    expect(screen.queryByRole("button", { name: "Go to the latest message" })).not.toBeInTheDocument();
    expect(box).toHaveFocus();
    stream.send(chatEnd(2));
  });

  test("a resize with no message does not scroll the page", async () => {
    const daemon = readyDaemon();
    const { scroller, calls, resize } = fakeScroller();
    await renderChat(daemon, { now: 0 }, { scroller });

    await message();
    resize();
    expect(calls.toEnd).toBe(0);
  });

  test("a resize goes to the end while the log follows", async () => {
    const daemon = readyDaemon();
    const { scroller, calls, resize } = fakeScroller();
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { scroller });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Hello there.");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    const before = calls.toEnd;
    resize();
    expect(calls.toEnd).toBeGreaterThan(before);
  });

  test("sending a message follows again", async () => {
    const daemon = readyDaemon();
    const { scroller, moveTo } = fakeScroller();
    const user = userEvent.setup();
    await renderChat(daemon, { now: 0 }, { scroller });

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Hello there.");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    moveTo(100);
    expect(await screen.findByRole("button", { name: "Go to the latest message" })).toBeInTheDocument();

    await user.type(await message(), "Again{Enter}");
    await waitFor(() => expect(screen.queryByRole("button", { name: "Go to the latest message" })).not.toBeInTheDocument());
  });

  test("a log that does not stream has aria-busy false, and one that streams has true", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    expect(log).toHaveAttribute("aria-busy", "true");
    stream.send(chatEvent(textChunk("Hi")));
    await within(log).findByText("Hi");
    stream.send(chatEnd(1));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    expect(log).toHaveAttribute("aria-busy", "false");
  });
});

/** An instance of the fake daemon that is ready, as readyDaemon lists it. */
function readyDaemonInstance() {
  return fakeInstance({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 });
}

/** A second ready instance with another model, for a swap. Invented names. */
function readyOther() {
  return fakeInstance({
    id: "i-test0002",
    model: "demo-chat-2",
    model_name: "Demo Chat 2B",
    served_name: "demo-chat-2",
    state: "ready",
    progress: 1,
    ready_at: "2026-01-01T00:00:05Z",
    load_seconds: 3,
  });
}

/** A daemon with a ready model, and a second model that is still loading. Invented names. */
function loadingDaemon(): FakeDaemon {
  const daemon = readyDaemon();
  daemon.instances = [
    ...daemon.instances,
    fakeInstance({
      id: "i-load",
      state: "loading",
      progress: 0.4,
      model: "demo-chat-2",
      model_name: "Demo Chat 2B",
      served_name: "demo-chat-2",
    }),
  ];
  return daemon;
}

/** The change that makes the loading model ready, as the daemon reports it. */
const becomesReady = {
  state: "ready",
  progress: 1,
  ready_at: "2026-01-01T00:00:05Z",
  load_seconds: 3,
} as const;

/** The line above the box while the second model loads. */
const LOADING_LINE = "Your message goes to Demo Chat 2B when it is ready.";
// The line while a model loads and no message waits for it: the text in the box is a draft.
const OPEN_LOADING_LINE = "Demo Chat 2B is loading. A message that you send now waits until it is ready.";

describe("a message during a load", () => {
  test("a message to a model that loads waits, then is sent once", async () => {
    const daemon = loadingDaemon();
    // The first request gets a reply that ends. A later request would get a reply that never ends.
    const first = new ChatStream();
    const later = new ChatStream();
    let calls = 0;
    daemon.chatHandler = () => {
      calls += 1;
      return calls === 1 ? first.response : later.response;
    };
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    expect(await screen.findByText(LOADING_LINE)).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);

    act(() => {
      daemon.updateInstance("i-load", becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    expect(daemon.chats[0]).toMatchObject({ model: "demo-chat-2" });
    first.send(chatEvent(textChunk("Hi.")));
    first.send(chatEnd(1));
    expect(await screen.findByText("Hi.")).toBeInTheDocument();
    // The reply has ended when Stop is gone. A second send would show Stop again and a second request.
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument());
    expect(daemon.chats).toHaveLength(1);
  });

  test("the box keeps the text, read-only, until the model is ready", async () => {
    const daemon = loadingDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText(LOADING_LINE);
    expect(await message()).toHaveValue("Hello");
    expect(await message()).toHaveAttribute("readonly");

    act(() => {
      daemon.updateInstance("i-load", becomesReady);
    });
    await screen.findByText("Hi.");
    expect(await message()).toHaveValue("");
    expect(await message()).not.toHaveAttribute("readonly");
  });

  test("Stop ends the wait with no stop sentence, sends nothing, sends no DELETE, and keeps the text", async () => {
    const daemon = loadingDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText(LOADING_LINE);
    // A click on Stop must not submit the form: the button is Send for the moment the state changes.
    // One press of a pointer: detail 1. A press of a key right after the send does nothing.
    expect(fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 1 })).toBe(false);
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument());
    expect(screen.queryByText("The load was stopped.")).not.toBeInTheDocument();
    expect(await message()).toHaveValue("Hello");
    expect(await message()).not.toHaveAttribute("readonly");

    act(() => {
      daemon.updateInstance("i-load", becomesReady);
    });
    await waitFor(() => expect(screen.queryByText(LOADING_LINE)).not.toBeInTheDocument());
    expect(daemon.chats).toHaveLength(0);
    expect(daemon.stops).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("Escape stops the wait with no stop sentence, and sends nothing", async () => {
    const daemon = loadingDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText(LOADING_LINE);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument());
    expect(screen.queryByText("The load was stopped.")).not.toBeInTheDocument();
    act(() => {
      daemon.updateInstance("i-load", becomesReady);
    });
    await waitFor(() => expect(screen.queryByText(LOADING_LINE)).not.toBeInTheDocument());
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("a load that fails after Stop shows no failure in the log", async () => {
    const daemon = loadingDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText(LOADING_LINE);
    await user.click(screen.getByRole("button", { name: "Stop" }));
    act(() => {
      daemon.updateInstance("i-load", {
        state: "failed",
        failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
      });
    });
    // The page has read the failed instance when the line above the box stops saying that the model loads.
    await waitFor(() => expect(screen.queryByText(LOADING_LINE)).not.toBeInTheDocument());
    expect(screen.queryByText("The model did not load.")).not.toBeInTheDocument();
    expect(screen.queryByText("Invented engine message.")).not.toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("a load that fails while a draft is typed keeps the same message box, its focus and its caret", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel];
    daemon.instances = [fakeInstance({ id: "i-load", state: "loading" })];
    const user = userEvent.setup();
    await renderChat(daemon);
    const box = (await message()) as HTMLTextAreaElement;
    await user.type(box, "Keep this");
    box.setSelectionRange(4, 4);
    act(() => {
      daemon.updateInstance("i-load", {
        state: "failed",
        failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
      });
    });
    // The page reads the models after the failure. The box is back when the read has answered.
    await waitFor(() => expect(daemon.modelReads).toBeGreaterThan(0));
    expect(await message()).toBe(box);
    expect(box).toHaveFocus();
    expect(box.selectionStart).toBe(4);
  });

  test("a machine with no model shows the empty state after a failed load", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [];
    daemon.instances = [fakeInstance({ id: "i-load", state: "loading" })];
    await renderChat(daemon);
    act(() => {
      daemon.updateInstance("i-load", {
        state: "failed",
        failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
      });
    });
    expect(await screen.findByText("No model is on this machine.")).toBeInTheDocument();
  });

  test("Stop during a reply is a click that does not submit, also with a new draft in the box", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "First{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    await user.type(await message(), "Second");
    // One press of a pointer: detail 1. A press of a key right after the send does nothing.
    expect(fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 1 })).toBe(false);
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument());
    expect(daemon.chats).toHaveLength(1);
    expect(await message()).toHaveValue("Second");
  });

  test("a load that fails shows its advice, and the text stays", async () => {
    const daemon = loadingDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText(LOADING_LINE);
    act(() => {
      daemon.updateInstance("i-load", {
        state: "failed",
        failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
      });
    });
    expect(await screen.findByText("The model did not load.")).toBeInTheDocument();
    expect(screen.getByText("Invented engine message.")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Open Models" }).length).toBeGreaterThan(0);
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("a load that another window cancels says what is loaded", async () => {
    const daemon = loadingDaemon();
    daemon.instances = [readyDaemonInstance(), ...daemon.instances];
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText(LOADING_LINE);
    act(() => {
      daemon.forgetInstance("i-load");
    });
    expect(await screen.findByText("The load ended.")).toBeInTheDocument();
    expect(screen.getByText("Demo Chat 1B is loaded.")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("a daemon that lost the load ends the wait, and says that nothing is loaded", async () => {
    const daemon = loadingDaemon();
    daemon.instances = daemon.instances.filter((instance) => instance.id === "i-load");
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText(LOADING_LINE);
    act(() => {
      daemon.forgetInstance("i-load");
    });
    expect(await screen.findByText("The load ended.")).toBeInTheDocument();
    expect(screen.getByText("Nothing is loaded.")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
  });

  test("a failed read of the fleet during the wait does not end it", async () => {
    const daemon = loadingDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText(LOADING_LINE);
    act(() => {
      daemon.fleet = "off";
      daemon.publish("fleet.instance", daemon.instances[0]);
    });
    // The daemon has refused the read, and the page has had the answer before it checks the wait.
    await waitFor(() => expect(daemon.refusedFleetReads).toBeGreaterThan(0));
    await act(() => new Promise((resolve) => setTimeout(resolve, 0)));
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();
    expect(screen.getByText(LOADING_LINE)).toBeInTheDocument();
    expect(await message()).toHaveAttribute("readonly");
    expect(daemon.chats).toHaveLength(0);
  });

  test("leaving the page during the wait sends nothing later, and the text is there on the return", async () => {
    const daemon = loadingDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    const signed = await signedInApi(daemon);
    current = signed;
    const { hook } = memoryLocation({ path: "/chat" });
    const tree = (page: ReactNode) => (
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={signed.api}>
            <ChatDraftProvider ended={false}>{page}</ChatDraftProvider>
          </ApiProvider>
        </PrefsProvider>
      </Router>
    );
    const view = render(tree(<Chat now={() => 0} frame={microtaskFrame} />));

    await user.type(await message(), "Hello{Enter}");
    await screen.findByText(LOADING_LINE);
    view.rerender(tree(<p>Elsewhere</p>));
    act(() => {
      daemon.updateInstance("i-load", becomesReady);
    });
    expect(daemon.chats).toHaveLength(0);

    view.rerender(tree(<Chat now={() => 0} frame={microtaskFrame} />));
    expect(await message()).toHaveValue("Hello");
    expect(daemon.chats).toHaveLength(0);
  });

  test("a page opened during a load shows its line, and a message then waits", async () => {
    const daemon = loadingDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderChat(daemon);

    expect(await screen.findByText(OPEN_LOADING_LINE)).toBeInTheDocument();
    expect(await message()).toHaveValue("");
    await user.type(await message(), "Hello{Enter}");
    expect(await message()).toHaveAttribute("readonly");
    expect(daemon.chats).toHaveLength(0);
    // Now a message waits, and the line says that it goes out.
    expect(await screen.findByText(LOADING_LINE)).toBeInTheDocument();
    expect(screen.queryByText(OPEN_LOADING_LINE)).not.toBeInTheDocument();
  });

  test("an edit waits too, and replaces the exchange when the model is ready", async () => {
    const daemon = readyDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderChat(daemon);
    await user.type(await message(), "Hello{Enter}");
    await screen.findByText("Hi.");

    act(() => {
      daemon.instances = [readyDaemonInstance(), fakeInstance({ id: "i-load", state: "loading", model: "demo-chat-2", model_name: "Demo Chat 2B", served_name: "demo-chat-2" })];
      daemon.publish("fleet.instance", daemon.instances[0]);
    });
    await user.click(await screen.findByRole("button", { name: "Edit and send again" }));
    // While the edit is open, the box has the name of the edit, so the test takes the only text box.
    await user.clear(screen.getByRole("textbox"));
    await user.type(screen.getByRole("textbox"), "Hello again{Enter}");
    await user.click(await screen.findByRole("button", { name: "Replace and send" }));
    await screen.findByText(LOADING_LINE);
    expect(daemon.chats).toHaveLength(1);

    act(() => {
      daemon.updateInstance("i-load", becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({ model: "demo-chat-2" });
    expect(await screen.findByText("Hello again")).toBeInTheDocument();
  });
});

describe("a double click on Stop", () => {
  // The window of the double click is measured with Date, so the test moves the clock and nothing waits.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  test("(a) the second click does not send a waiting message, and its text stays", async () => {
    const daemon = readyDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.type(await message(), "First{Enter}");
    await screen.findByText("Hi.");
    act(() => {
      daemon.instances = [...daemon.instances, loadingInstanceOf()];
      daemon.publish("fleet.instance", daemon.instances[1]);
    });
    await user.type(await message(), "Second{Enter}");
    await screen.findByText(LOADING_LINE);

    await user.dblClick(screen.getByRole("button", { name: "Stop" }));
    expect(await message()).toHaveValue("Second");
    act(() => {
      daemon.updateInstance("i-load", becomesReady);
    });
    await waitFor(() => expect(screen.queryByText(LOADING_LINE)).not.toBeInTheDocument());
    expect(daemon.chats).toHaveLength(1);
    expect(await message()).toHaveValue("Second");
  });

  test("(b) the second click does not send the draft of a reply that streams", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.type(await message(), "First{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    await user.type(await message(), "Draft");

    await user.dblClick(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument());
    expect(daemon.chats).toHaveLength(1);
    expect(await message()).toHaveValue("Draft");
  });

  /** A ready model whose first reply is stopped and whose second reply ends at once. */
  function stoppedReplyDaemon(): FakeDaemon {
    const daemon = readyDaemon();
    let calls = 0;
    daemon.chatHandler = () => {
      calls += 1;
      return calls === 1 ? new ChatStream().response : quickReply("Again.");
    };
    return daemon;
  }

  test("(c) a click on Send 600 ms after a Stop sends", async () => {
    const daemon = stoppedReplyDaemon();
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.type(await message(), "First{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument());

    vi.setSystemTime(Date.now() + STOP_DOUBLE_CLICK_MS + 100);
    await user.type(await message(), "Next");
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
  });

  test("(d) Enter in the box right after a Stop click sends", async () => {
    const daemon = stoppedReplyDaemon();
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.type(await message(), "First{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument());

    await user.type(await message(), "Next{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
  });

  test("(e) Enter on the Send button right after a Stop click sends, since it is no pointer click", async () => {
    const daemon = stoppedReplyDaemon();
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.type(await message(), "First{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument());

    await user.type(await message(), "Next");
    screen.getByRole("button", { name: "Send" }).focus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
  });
});

/**
 * Sends a message to the ready model, adds a second model that loads, and edits the message into a
 * waiting one. An optional draft is typed first, so it stays in the draft while the edit is open.
 */
async function startWaitingEdit(daemon: FakeDaemon, user: ReturnType<typeof userEvent.setup>, draftText: string): Promise<void> {
  daemon.chatHandler = () => quickReply("Hi.");
  await user.type(await message(), "Hello{Enter}");
  await screen.findByText("Hi.");
  act(() => {
    daemon.instances = [...daemon.instances, loadingInstanceOf()];
    daemon.publish("fleet.instance", daemon.instances[1]);
  });
  if (draftText !== "") {
    await user.type(await message(), draftText);
  }
  await user.click(await screen.findByRole("button", { name: "Edit and send again" }));
  await user.clear(screen.getByRole("textbox"));
  await user.type(screen.getByRole("textbox"), "Hello again{Enter}");
  await user.click(await screen.findByRole("button", { name: "Replace and send" }));
  await screen.findByText(LOADING_LINE);
}

/** The second model of the page, as it loads. Invented names. */
function loadingInstanceOf() {
  return fakeInstance({ id: "i-load", state: "loading", model: "demo-chat-2", model_name: "Demo Chat 2B", served_name: "demo-chat-2" });
}

/** Renders the page under the draft provider, and returns the view and how to draw the page again. */
async function leavablePage(daemon: FakeDaemon) {
  const signed = await signedInApi(daemon);
  current = signed;
  const { hook } = memoryLocation({ path: "/chat" });
  const tree = (page: ReactNode) => (
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={signed.api}>
          <ChatDraftProvider ended={false}>{page}</ChatDraftProvider>
        </ApiProvider>
      </PrefsProvider>
    </Router>
  );
  const view = render(tree(<Chat now={() => 0} frame={microtaskFrame} />));
  return { view, tree };
}

describe("a wait that ends unsent keeps its text", () => {
  test("a waiting edit, with the page left and opened again, keeps its text beside the draft and sends nothing", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    const { view, tree } = await leavablePage(daemon);
    await startWaitingEdit(daemon, user, "Keep");

    view.rerender(tree(<p>Elsewhere</p>));
    view.rerender(tree(<Chat now={() => 0} frame={microtaskFrame} />));
    expect(await message()).toHaveValue("Keep\n\nHello again");
    expect(daemon.chats).toHaveLength(1);
  });

  test("a waiting edit with an empty draft leaves its text alone in the box", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    const { view, tree } = await leavablePage(daemon);
    await startWaitingEdit(daemon, user, "");

    view.rerender(tree(<p>Elsewhere</p>));
    view.rerender(tree(<Chat now={() => 0} frame={microtaskFrame} />));
    expect(await message()).toHaveValue("Hello again");
    expect(daemon.chats).toHaveLength(1);
  });

  test("Stop on a waiting edit keeps its text in the draft, and the edit closes", async () => {
    const daemon = readyDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);
    await startWaitingEdit(daemon, user, "Keep");

    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument());
    expect(await message()).toHaveValue("Keep\n\nHello again");
    expect(await message()).not.toHaveAttribute("readonly");
    expect(daemon.chats).toHaveLength(1);
  });
});

describe("the model button during a load", () => {
  test("with a model ready and another loading, the button names the loading model and is off", async () => {
    const daemon = loadingDaemon();
    await renderChat(daemon);

    expect(await screen.findByText(OPEN_LOADING_LINE)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Model: Demo Chat 2B" })).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Model: Demo Chat 1B" })).not.toBeInTheDocument();
  });

  test("with nothing ready and a model loading, the button names the loading model", async () => {
    const daemon = loadingDaemon();
    daemon.instances = daemon.instances.filter((instance) => instance.id === "i-load");
    await renderChat(daemon);

    expect(await screen.findByText(OPEN_LOADING_LINE)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Model: Demo Chat 2B" })).toBeDisabled();
  });
});

/** The text that the page could leave in browser storage, the address or the cookies. */
function storedText(): string {
  const local = Object.keys(window.localStorage).map((key) => `${key}=${window.localStorage.getItem(key) ?? ""}`);
  const session = Object.keys(window.sessionStorage).map((key) => `${key}=${window.sessionStorage.getItem(key) ?? ""}`);
  return [...local, ...session, document.cookie, window.location.href].join("\n");
}

/** A ready daemon whose model takes the prompt report, or does not. */
function progressDaemon(reports: boolean): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.instances = [
    fakeInstance({
      state: "ready",
      progress: 1,
      ready_at: "2026-01-01T00:00:03Z",
      load_seconds: 3,
      reports_prompt_progress: reports,
    }),
  ];
  return daemon;
}

/** A second model of the machine, invented. It is loadable and not loaded. */
const otherModel = { ...fakeModel, id: "other-model", name: "Other Chat 3B", size_bytes: 2_000_000_000 };

/** The advice of a load that failed, with the action that loads the model again. */
const againAdvice = {
  code: "port_in_use",
  certain: true,
  cause: "Another program took the port.",
  next_step: "Load the model again.",
  action: "load_again",
  field_note: "",
  setting: "",
  harmless_lines: [],
};

/** The failure of a load that the fake daemon reports, without advice. */
function failedAdvice() {
  return { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null };
}

/**
 * A daemon with the ready model loaded, and a second model on the machine that is not loaded. The loaded
 * instance takes the extra fields, such as its replies or its thinking switch.
 */
function notLoadedDaemon(extra: Partial<Instance> = {}): FakeDaemon {
  const daemon = readyDaemon();
  daemon.instances = daemon.instances.map((instance) => ({ ...instance, ...extra }));
  daemon.models = [fakeModel, otherModel];
  return daemon;
}

/** Chooses the other model in the list of the box. Nothing loads: a choice is not a send. */
async function chooseOther(user: ReturnType<typeof userEvent.setup>): Promise<void> {
  await user.click(await screen.findByRole("button", { name: /^Model:|^Choose a model$/ }));
  // The rows come after the read of the models, so the row is waited for.
  await user.click(await screen.findByRole("menuitemradio", { name: "Other Chat 3B" }));
}

/** The load instance that the start queued behind the loaded model. */
function queuedOf(daemon: FakeDaemon): Instance {
  const queued = daemon.instances.find((instance) => instance.state === "queued");
  if (queued === undefined) {
    throw new Error("the fake daemon has no queued load");
  }
  return queued;
}

describe("a model that is not loaded", () => {
  test("the list shows every loadable model, the loaded one first, and a model that does not fit is off with its reason", async () => {
    const daemon = notLoadedDaemon();
    daemon.fitList = { models: [{ model: "other-model", label: "will_not_fit", unavailable: null }], truncated: false, basis: null };
    const user = userEvent.setup();
    await renderChat(daemon);
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));

    const rows = await screen.findAllByRole("menuitemradio");
    expect(rows.map((row) => row.textContent)).toEqual([expect.stringContaining("Demo Chat 1B"), expect.stringContaining("Other Chat 3B")]);
    expect(screen.getByRole("menuitemradio", { name: "Demo Chat 1B" })).toHaveTextContent("Loaded");
    const big = screen.getByRole("menuitemradio", { name: "Other Chat 3B" });
    await waitFor(() => expect(big).toHaveAttribute("aria-disabled", "true"));
    expect(big).toHaveAccessibleDescription(/It does not fit in the free memory or disk space/);
  });

  test("no load starts on open, on a choice or on a re-render", async () => {
    const daemon = notLoadedDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);
    await message();
    expect(daemon.starts).toHaveLength(0);

    await chooseOther(user);
    expect(daemon.starts).toHaveLength(0);
    await user.type(await message(), "Still");
    expect(daemon.starts).toHaveLength(0);
    expect(daemon.chats).toHaveLength(0);
  });

  test("the choice sends nothing, and the line says what a send does", async () => {
    const daemon = notLoadedDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);

    expect(await screen.findByText("Your message loads Other Chat 3B. Spork unloads Demo Chat 1B first.")).toBeInTheDocument();
    expect(daemon.starts).toHaveLength(0);
  });

  test("a send makes one start with replace and no options, shows the wait, the unload and the load, then sends the message once", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");

    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    expect(daemon.starts[0]).toEqual({ model: "other-model", replace: oldId });
    // The log and the hidden status both say it.
    expect((await screen.findAllByText("Unloads Demo Chat 1B first")).length).toBeGreaterThan(0);
    expect(daemon.chats).toHaveLength(0);

    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
    });
    act(() => {
      daemon.updateInstance(queued.id, { state: "loading", progress: 0.4 });
    });
    act(() => {
      daemon.updateInstance(queued.id, becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    expect(daemon.chats[0]).toMatchObject({ model: "other-model" });
    expect(await screen.findByText("Hi.")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(1);
  });

  test("two replies of the loaded model: the wait names them, and the page sends no DELETE for the loaded instance", async () => {
    const daemon = notLoadedDaemon({ in_flight: 2 });
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");

    expect((await screen.findAllByText("Waits for 2 replies of Demo Chat 1B")).length).toBeGreaterThan(0);
    expect(daemon.stops).toHaveLength(0);
  });

  test("with nothing loaded, a send is a plain start with no replace", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel, otherModel];
    const user = userEvent.setup();
    await renderChat(daemon);
    expect(await screen.findByRole("button", { name: "Choose a model" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();

    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    expect(daemon.starts[0]).toEqual({ model: "other-model" });
    const started = daemon.instances[0]?.id ?? "";
    act(() => {
      daemon.updateInstance(started, becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    expect(daemon.chats[0]).toMatchObject({ model: "other-model" });
  });

  test("Stop while the load waits behind the loaded model sends one DELETE, and says the old model is still loaded", async () => {
    const daemon = notLoadedDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    await waitFor(() => expect(daemon.stops).toEqual([queued.id]));
    expect(await screen.findByText("The load was stopped.")).toBeInTheDocument();
    expect(screen.getByText("Demo Chat 1B is still loaded.")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("a double click on Stop cancels at most once, and sends nothing", async () => {
    const daemon = notLoadedDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));

    await user.dblClick(await screen.findByRole("button", { name: "Stop" }));
    await waitFor(() => expect(daemon.stops).toHaveLength(1));
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("Stop while the load starts or loads cancels nothing, and the line says that the load goes on", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
    });
    act(() => {
      daemon.updateInstance(queued.id, { state: "loading", progress: 0.4 });
    });

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect((await screen.findAllByText("Other Chat 3B keeps loading. To stop it, select Unload on the Models page.")).length).toBeGreaterThan(0);
    expect(daemon.stops).toHaveLength(0);
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("Stop after the unload began cancels nothing, and the load goes on", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopping" });
      if (queued.replaces !== undefined) {
        daemon.updateInstance(queued.id, { replaces: { ...queued.replaces, unload: ReplaceUnloadStarted } });
      }
    });

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect((await screen.findAllByText("Other Chat 3B keeps loading. To stop it, select Unload on the Models page.")).length).toBeGreaterThan(0);
    expect(daemon.stops).toHaveLength(0);
  });

  test("a load that gets ready after a stop sends nothing", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, { state: "loading", progress: 0.4 });
    });
    await user.click(await screen.findByRole("button", { name: "Stop" }));
    await screen.findAllByText("Other Chat 3B keeps loading. To stop it, select Unload on the Models page.");

    act(() => {
      daemon.updateInstance(queued.id, becomesReady);
    });
    expect(await screen.findByText("Other Chat 3B is loaded.")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("Stop before the answer of the start cancels the queued load when the answer comes, and sends nothing", async () => {
    const daemon = notLoadedDaemon();
    let release: () => void = () => undefined;
    daemon.startHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect(await within(screen.getByRole("log")).findByText("Stopping the load")).toBeInTheDocument();
    expect(daemon.stops).toHaveLength(0);

    act(() => {
      release();
    });
    await waitFor(() => expect(daemon.stops).toHaveLength(1));
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("a cancel that fails says so, and the message is not sent", async () => {
    const daemon = notLoadedDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    daemon.refuseUnload = { status: 409, code: "conflict", message: "Invented refusal of the cancel." };

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect(await screen.findByText("The load did not cancel.")).toBeInTheDocument();
    // The load goes on, so the line says so, and the place of the reply says it too.
    await waitFor(() => expect(lineText(GOES_ON)).toBeDefined());
    expect(within(screen.getByRole("log")).getByText(GOES_ON)).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("a pinned model asks; Keep it loaded sends nothing more, and keeps the text", async () => {
    const daemon = notLoadedDaemon();
    daemon.policy = { ...daemon.policy, pinned: ["demo-chat"] };
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");

    expect(await screen.findByRole("alertdialog", { name: "Replace Demo Chat 1B?" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Keep it loaded" }));
    expect(screen.queryByRole("alertdialog", { name: "Replace Demo Chat 1B?" })).not.toBeInTheDocument();
    expect(daemon.starts).toHaveLength(1);
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("a pinned model asks; Unload and load sends the start with replace_pinned", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    daemon.policy = { ...daemon.policy, pinned: ["demo-chat"] };
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");

    await user.click(await screen.findByRole("button", { name: "Unload and load" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(2));
    expect(daemon.starts[1]).toEqual({ model: "other-model", replace: oldId, replace_pinned: true });
  });

  test("a refused load shows its reason, and the text and the choice stay", async () => {
    const daemon = notLoadedDaemon();
    daemon.refuseStart = { status: 500, code: "internal", message: "Invented refusal of the start." };
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");

    expect(await screen.findByText("Invented refusal of the start.")).toBeInTheDocument();
    expect(await message()).toHaveValue("Hello");
    expect(screen.getByText("Your message loads Other Chat 3B. Spork unloads Demo Chat 1B first.")).toBeInTheDocument();
  });

  test("a load that fails after the start shows its advice, and the text stays", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, {
        state: "failed",
        failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
      });
    });

    expect(await screen.findByText("The model did not load.")).toBeInTheDocument();
    expect(screen.getByText("Invented engine message.")).toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("Load again after a failed load starts the load, and the message goes out when the model is ready", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, { state: "failed", failure: { ...failedAdvice(), advice: againAdvice } });
    });
    await user.click(await screen.findByRole("button", { name: "Load again" }));

    await waitFor(() => expect(daemon.starts).toHaveLength(2));
    expect(daemon.starts[1]).toEqual({ model: "other-model" });
    expect(await message()).toHaveFocus();
    act(() => {
      daemon.updateInstance(daemon.instances[0]?.id ?? "", becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    expect(daemon.chats[0]).toMatchObject({ model: "other-model", messages: [{ role: "user", content: "Hello" }] });
  });

  test("Load again sends the message with the instructions and the limits that were kept", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Instructions for this conversation" }), "Answer in two sentences.");
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "0.5");
    await user.type(screen.getByRole("textbox", { name: "Longest reply" }), "64");
    await user.click(await screen.findByRole("button", { name: "Settings" }));
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, { state: "failed", failure: { ...failedAdvice(), advice: againAdvice } });
    });
    await user.click(await screen.findByRole("button", { name: "Load again" }));

    await waitFor(() => expect(daemon.starts).toHaveLength(2));
    act(() => {
      daemon.updateInstance(daemon.instances[0]?.id ?? "", becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    expect(daemon.chats[0]).toMatchObject({
      temperature: 0.5,
      max_tokens: 64,
      messages: [
        { role: "system", content: "Answer in two sentences." },
        { role: "user", content: "Hello" },
      ],
    });
  });

  test("Load again sends the text of the box as it is now", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, { state: "failed", failure: { ...failedAdvice(), advice: againAdvice } });
    });
    await screen.findByRole("button", { name: "Load again" });
    const box = await message();
    await user.clear(box);
    await user.type(box, "Changed");
    await user.click(await screen.findByRole("button", { name: "Load again" }));

    await waitFor(() => expect(daemon.starts).toHaveLength(2));
    act(() => {
      daemon.updateInstance(daemon.instances[0]?.id ?? "", becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    expect(daemon.chats[0]).toMatchObject({ messages: [{ role: "user", content: "Changed" }] });
  });

  test("with an empty box, a failed load offers no Load again", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, { state: "failed", failure: { ...failedAdvice(), advice: againAdvice } });
    });
    expect(await screen.findByRole("button", { name: "Load again" })).toBeInTheDocument();
    await user.clear(await message());
    expect(screen.queryByRole("button", { name: "Load again" })).not.toBeInTheDocument();
  });

  test("Load again for a message of the log sends that message, and keeps the draft and replaces the reply", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    daemon.chatHandler = () => quickReply("Hello there.");
    const user = userEvent.setup();
    await renderChat(daemon);
    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    await within(log).findByText("Hello there.");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    await chooseOther(user);
    await user.type(await message(), "Draft");

    daemon.chatHandler = () => quickReply("Second try.");
    await user.click(within(log).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queuedOf(daemon).id, { state: "failed", failure: { ...failedAdvice(), advice: againAdvice } });
    });
    await user.click(await screen.findByRole("button", { name: "Load again" }));

    await waitFor(() => expect(daemon.starts).toHaveLength(2));
    act(() => {
      daemon.updateInstance(daemon.instances[0]?.id ?? "", becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({ model: "other-model", messages: [{ role: "user", content: "Hello" }] });
    expect(await within(log).findByText("Second try.")).toBeInTheDocument();
    expect(within(log).queryByText("Hello there.")).not.toBeInTheDocument();
    expect(await message()).toHaveValue("Draft");
  });

  test("an older daemon says to unload by hand", async () => {
    const daemon = notLoadedDaemon();
    daemon.refuseStart = { status: 400, code: "invalid_json", message: "Invented.", detail: { field: "replace" } };
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");

    expect(
      await screen.findByText(
        "This Spork is older than its workbench and cannot replace a loaded model. Unload the loaded model, then load this one.",
      ),
    ).toBeInTheDocument();
  });

  test("a refusal of an earlier send is not shown again on the next send", async () => {
    const daemon = notLoadedDaemon();
    daemon.refuseStart = { status: 500, code: "internal", message: "Invented refusal of the start." };
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    expect(await screen.findByText("Invented refusal of the start.")).toBeInTheDocument();

    daemon.refuseStart = null;
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(2));
    expect(screen.queryByText("Invented refusal of the start.")).not.toBeInTheDocument();
  });

  test("the Thinking switch is hidden while the chosen model is not loaded", async () => {
    const daemon = notLoadedDaemon({ thinking_switch: true });
    const user = userEvent.setup();
    await renderChat(daemon);
    expect(await screen.findByRole("switch", { name: "Thinking" })).toBeInTheDocument();

    await chooseOther(user);
    expect(screen.queryByRole("switch", { name: "Thinking" })).not.toBeInTheDocument();
  });

  test("after a reply, a model loaded elsewhere is not replaced by the next message", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    await screen.findByText("Hi.");

    const third = fakeInstance({ id: "i-third", state: "ready", model: "third-model", served_name: "third-model", model_name: "Third 4B" });
    act(() => {
      daemon.instances = [third, ...daemon.instances];
      daemon.publish("fleet.instance", third);
    });
    await user.type(await message(), "Again{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({ model: "other-model" });
    expect(daemon.starts).toHaveLength(1);
  });

  test("a page load with a loaded model reads no model list", async () => {
    const daemon = notLoadedDaemon();
    await renderChat(daemon);
    await message();
    expect(daemon.modelReads).toBe(0);
  });

  test("the models, the fit and the engines are read only while the list is open", async () => {
    const daemon = notLoadedDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);
    await message();
    expect(daemon.modelReads).toBe(0);
    expect(daemon.fitReads).toBe(0);
    expect(daemon.engineReads).toBe(0);

    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));
    await screen.findByRole("menuitemradio", { name: "Other Chat 3B" });
    expect(daemon.modelReads).toBeGreaterThan(0);
    expect(daemon.fitReads).toBeGreaterThan(0);
    expect(daemon.engineReads).toBeGreaterThan(0);
  });

  test("no model on the machine: the empty state and Open Models", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [];
    await renderChat(daemon);
    expect(await screen.findByText("No model is on this machine.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");
  });
});

/** The status element whose text is the line above the box, or undefined. */
function lineText(text: string): HTMLElement | undefined {
  return screen.queryAllByRole("status").find((element) => element.textContent === text);
}

/** Lets the pending reads of the page finish, so a default that would appear later has appeared. */
async function settle(): Promise<void> {
  for (let index = 0; index < 5; index += 1) {
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  }
}

const GOES_ON = "Other Chat 3B keeps loading. To stop it, select Unload on the Models page.";

describe("the review of the first pull request", () => {
  test("after a Stop that leaves a started load running, the line above the box says it goes on, and a send waits again", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, { state: "loading", progress: 0.4 });
    });
    await user.click(await screen.findByRole("button", { name: "Stop" }));

    await waitFor(() => expect(lineText(GOES_ON)).toBeDefined());
    expect(daemon.cancels).toHaveLength(0);

    await user.type(await message(), "Again{Enter}");
    await waitFor(() =>
      expect(lineText("Your message goes to Other Chat 3B when it is ready.")).toBeDefined(),
    );
    expect(daemon.starts).toHaveLength(1);
    expect(daemon.chats).toHaveLength(0);
  });

  test("after a Stop on a load of another window, the line above the box says it goes on, and nothing is sent", async () => {
    const daemon = loadingDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(lineText(LOADING_LINE)).toBeDefined());

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    await waitFor(() =>
      expect(lineText("Demo Chat 2B keeps loading. To stop it, select Unload on the Models page.")).toBeDefined(),
    );
    expect(daemon.stops).toHaveLength(0);
    expect(daemon.chats).toHaveLength(0);
  });

  test("a load that finishes after Stop shows only that the model is loaded", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, { state: "loading", progress: 0.4 });
    });
    await user.click(await screen.findByRole("button", { name: "Stop" }));
    act(() => {
      daemon.updateInstance(queued.id, becomesReady);
    });

    const log = screen.getByRole("log");
    await waitFor(() => expect(within(log).getByText("Other Chat 3B is loaded.")).toBeInTheDocument());
    expect(within(log).queryByText("The load was stopped.")).not.toBeInTheDocument();
    expect(within(log).queryByText(/keeps loading/)).not.toBeInTheDocument();
    expect(daemon.chats).toHaveLength(0);
  });

  test("a cancel that the daemon answers as stopping says the load was stopped, and what is loaded", async () => {
    const daemon = notLoadedDaemon();
    daemon.cancelEnds = false;
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    await waitFor(() => expect(daemon.cancels).toEqual([queued.id]));
    const log = screen.getByRole("log");
    await waitFor(() => expect(within(log).getByText("The load was stopped.")).toBeInTheDocument());
    expect(within(log).getByText("Demo Chat 1B is still loaded.")).toBeInTheDocument();
    expect(within(log).queryByText(/keeps loading/)).not.toBeInTheDocument();
    // While the list shows the canceled load as stopping, the line says so, and the button stays Stop.
    await waitFor(() => expect(lineText("Stopping the load")).toBeDefined());
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();

    // The canceled load ends. The answer of the cancel is old now: the line follows the list, and says what a send does.
    act(() => {
      daemon.updateInstance(queued.id, { state: "stopped", stop_reason: "user" });
    });
    await waitFor(() =>
      expect(lineText("Your message loads Other Chat 3B. Spork unloads Demo Chat 1B first.")).toBeDefined(),
    );
    expect(lineText("Another model is loading or unloading. Wait until it ends.")).toBeUndefined();
    expect(within(log).getByText("The load was stopped.")).toBeInTheDocument();
  });

  test("a stop before the answer whose start is refused ends as the load was stopped, not as stopping", async () => {
    const daemon = notLoadedDaemon();
    let release: () => void = () => undefined;
    daemon.startHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect(await within(screen.getByRole("log")).findByText("Stopping the load")).toBeInTheDocument();

    daemon.refuseStart = { status: 500, code: "internal", message: "Invented refusal of the start." };
    act(() => {
      release();
    });
    const log = screen.getByRole("log");
    await waitFor(() => expect(within(log).getByText("The load was stopped.")).toBeInTheDocument());
    expect(within(log).queryByText("Stopping the load")).not.toBeInTheDocument();
    expect(daemon.cancels).toHaveLength(0);
  });

  test("a Stop before the answer cancels nothing when the list says the unload has started", async () => {
    const daemon = notLoadedDaemon();
    daemon.unloadBeginsAtOnce = true;
    let release: () => void = () => undefined;
    daemon.startHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await user.click(await screen.findByRole("button", { name: "Stop" }));

    act(() => {
      release();
    });
    await waitFor(() => expect(queuedOf(daemon).replaces?.unload).toBe("started"));
    await waitFor(() => expect(lineText(GOES_ON)).toBeDefined());
    expect(daemon.cancels).toHaveLength(0);
  });

  test("a Stop while the start is out: a pinned refusal opens no question and sends no second start", async () => {
    const daemon = notLoadedDaemon();
    daemon.policy = { ...daemon.policy, pinned: ["demo-chat"] };
    let release: () => void = () => undefined;
    daemon.startHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await user.click(await screen.findByRole("button", { name: "Stop" }));

    act(() => {
      release();
    });
    const log = screen.getByRole("log");
    await waitFor(() => expect(within(log).getByText("The load was stopped.")).toBeInTheDocument());
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(daemon.starts).toHaveLength(1);
  });

  test("a model that the list shows as off is never the default, with nothing loaded", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel];
    daemon.fitList = { models: [{ model: "demo-chat", label: "will_not_fit", unavailable: null }], truncated: false, basis: null };
    const user = userEvent.setup();
    await renderChat(daemon);
    await settle();

    expect(await screen.findByRole("button", { name: "Choose a model" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Model: Demo Chat 1B" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    await user.type(await message(), "Hello{Enter}");
    expect(daemon.starts).toHaveLength(0);
  });

  test.each([
    ["an unsupported model", (daemon: FakeDaemon) => {
      daemon.models = [{ ...fakeModel, unsupported: { code: "x", message: "Invented unsupported message.", engine_version: "0.9.0" } }];
      daemon.fitList = { models: [], truncated: false, basis: null };
    }],
    ["an engine that is not ready", (daemon: FakeDaemon) => {
      daemon.engines = [{ ...fakeEngine, state: "failed" }];
      daemon.fitList = { models: [], truncated: false, basis: null };
    }],
    ["a model being converted", (daemon: FakeDaemon) => {
      daemon.fitList = { models: [], truncated: false, basis: null };
      daemon.prep = { jobs: [{ id: "j1", model_id: "demo-chat", state: "running" }] } as unknown as PrepOverview;
    }],
    ["a fit read that fails", (daemon: FakeDaemon) => {
      daemon.fitList = null;
    }],
  ])("with nothing loaded and %s, the box names no model, and a send starts no load", async (_name, setup) => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel];
    setup(daemon);
    const user = userEvent.setup();
    await renderChat(daemon);
    await settle();

    expect(await screen.findByRole("button", { name: "Choose a model" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Model: Demo Chat 1B" })).not.toBeInTheDocument();
    await user.type(await message(), "Hello{Enter}");
    expect(daemon.starts).toHaveLength(0);
  });

  test("a load that this page started and that the list drops ends as the load ended, and the box is editable", async () => {
    const daemon = notLoadedDaemon();
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    await waitFor(() => expect(screen.getByRole("log")).toBeInTheDocument());

    act(() => {
      daemon.forgetInstance(queued.id);
    });
    const log = screen.getByRole("log");
    await waitFor(() => expect(within(log).getByText("The load ended.")).toBeInTheDocument());
    expect(await message()).not.toHaveAttribute("readonly");
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).toHaveValue("Hello");
  });

  test("after a reply to a model that was not loaded, a send does not load it again once it is unloaded", async () => {
    const daemon = notLoadedDaemon();
    const oldId = daemon.instances[0]?.id ?? "";
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    await screen.findByText("Hi.");

    const third = fakeInstance({ id: "i-third", state: "ready", model: "third-model", served_name: "third-model", model_name: "Third 4B" });
    act(() => {
      daemon.updateInstance(queued.id, { state: "stopped", stop_reason: "swap" });
      daemon.instances = [third, ...daemon.instances];
      daemon.publish("fleet.instance", third);
    });
    await user.type(await message(), "Again{Enter}");
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({ model: "third-model" });
    expect(daemon.starts).toHaveLength(1);
  });

  test("two sends at once start one load", async () => {
    const daemon = notLoadedDaemon();
    let release: () => void = () => undefined;
    daemon.startHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}{Enter}");
    act(() => {
      release();
    });
    await waitFor(() => expect(queuedOf(daemon)).toBeDefined());
    await settle();
    expect(daemon.starts).toHaveLength(1);
  });

  test("while a start is out, the model button is off, and the cancel that the start owes is still sent", async () => {
    const daemon = notLoadedDaemon();
    let release: () => void = () => undefined;
    daemon.startHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup();
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await user.click(await screen.findByRole("button", { name: "Stop" }));

    // No choice can end the wait before the answer: the button is off until the stop is over.
    expect(screen.getByRole("button", { name: "Model: Other Chat 3B" })).toBeDisabled();
    act(() => {
      release();
    });
    await waitFor(() => expect(daemon.cancels).toHaveLength(1));
  });
});

describe("the second review of the first pull request", () => {
  beforeEach(() => {
    // Only the clock of the dates is faked: the presses and the replies run on real timers.
    vi.useFakeTimers({ toFake: ["Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  /** A conversation with one exchange on the ready model, and the other model on the machine. */
  async function conversationWithOneExchange(daemon: FakeDaemon, user: ReturnType<typeof userEvent.setup>): Promise<void> {
    await renderChat(daemon);
    await user.type(await message(), "First{Enter}");
    await screen.findByText("Hi.");
    await chooseOther(user);
  }

  test("a double click on Send starts one load, the wait goes on, and the message is sent when the model is ready", async () => {
    const daemon = notLoadedDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const oldId = daemon.instances[0]?.id ?? "";
    const user = userEvent.setup({ delay: null });
    await conversationWithOneExchange(daemon, user);
    await user.type(await message(), "Second");

    await user.click(screen.getByRole("button", { name: "Send" }));
    vi.setSystemTime(Date.now() + 100);
    // The second press of a double click lands on the Stop button that the first press shows.
    fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 2 });

    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    expect(await message()).toHaveAttribute("readonly");
    expect(daemon.stops).toHaveLength(0);
    const queued = queuedOf(daemon);
    act(() => {
      daemon.updateInstance(oldId, { state: "stopped", stop_reason: "swap" });
      daemon.updateInstance(queued.id, becomesReady);
    });
    await waitFor(() => expect(daemon.chats).toHaveLength(2));
    expect(daemon.chats[1]).toMatchObject({ model: "other-model" });
    expect(daemon.starts).toHaveLength(1);
  });

  test("a second Enter on the Send button starts one load, and the wait goes on", async () => {
    const daemon = notLoadedDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup({ delay: null });
    await conversationWithOneExchange(daemon, user);
    await user.type(await message(), "Second");

    // Enter on the focused button sends. The button stays the same element and turns into Stop, with the focus,
    // so a second Enter 100 ms later is a press of Stop. A press of a key has detail 0.
    const send = screen.getByRole("button", { name: "Send" });
    send.focus();
    await user.keyboard("{Enter}");
    vi.setSystemTime(Date.now() + 100);
    const stop = screen.getByRole("button", { name: "Stop" });
    expect(stop).toHaveFocus();
    fireEvent.click(stop, { detail: 0 });

    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    expect(await message()).toHaveAttribute("readonly");
    expect(daemon.stops).toHaveLength(0);
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();
  });

  test("a slow triple click on Send starts one load, and the wait goes on", async () => {
    const daemon = notLoadedDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup({ delay: null });
    await conversationWithOneExchange(daemon, user);
    await user.type(await message(), "Second");

    await user.click(screen.getByRole("button", { name: "Send" }));
    // The clicks are 300 ms apart, so the third comes 600 ms after the send. It is still the same run of clicks.
    vi.setSystemTime(Date.now() + 300);
    fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 2 });
    vi.setSystemTime(Date.now() + 300);
    fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 3 });

    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    expect(await message()).toHaveAttribute("readonly");
    expect(daemon.stops).toHaveLength(0);

    // A press of its own, later, stops.
    vi.setSystemTime(Date.now() + 600);
    fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 1 });
    await waitFor(() => expect(daemon.cancels).toHaveLength(1));
  });

  test("a held Enter on the Send button does not press Stop, however long it is held", async () => {
    const daemon = notLoadedDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup({ delay: null });
    await conversationWithOneExchange(daemon, user);
    await user.type(await message(), "Second");

    const send = screen.getByRole("button", { name: "Send" });
    send.focus();
    await user.keyboard("{Enter}");
    vi.setSystemTime(Date.now() + 2000);
    const stop = screen.getByRole("button", { name: "Stop" });
    // The browser makes a click from a keydown of Enter unless the default is prevented.
    expect(fireEvent.keyDown(stop, { key: "Enter", repeat: true })).toBe(false);
    // A new press of Enter is a press of Stop.
    expect(fireEvent.keyDown(stop, { key: "Enter", repeat: false })).toBe(true);
    expect(daemon.stops).toHaveLength(0);
  });

  test("a press of a key on Stop 600 ms after the send stops the load", async () => {
    const daemon = notLoadedDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup({ delay: null });
    await conversationWithOneExchange(daemon, user);
    await user.type(await message(), "Second");

    await user.click(screen.getByRole("button", { name: "Send" }));
    vi.setSystemTime(Date.now() + 600);
    fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 0 });

    await waitFor(() => expect(daemon.cancels).toHaveLength(1));
    expect(daemon.chats).toHaveLength(1);
  });

  test("one pointer press on Stop 300 ms after the send stops the load", async () => {
    const daemon = notLoadedDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup({ delay: null });
    await conversationWithOneExchange(daemon, user);
    await user.type(await message(), "Second{Enter}");

    vi.setSystemTime(Date.now() + 300);
    fireEvent.click(await screen.findByRole("button", { name: "Stop" }), { detail: 1 });

    await waitFor(() => expect(daemon.cancels).toHaveLength(1));
    expect(daemon.chats).toHaveLength(1);
  });

  test("a second press on Stop 600 ms after the send stops the load", async () => {
    const daemon = notLoadedDaemon();
    daemon.chatHandler = () => quickReply("Hi.");
    const user = userEvent.setup({ delay: null });
    await conversationWithOneExchange(daemon, user);
    await user.type(await message(), "Second");

    await user.click(screen.getByRole("button", { name: "Send" }));
    vi.setSystemTime(Date.now() + 600);
    fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 2 });

    await waitFor(() => expect(daemon.cancels).toHaveLength(1));
    expect(daemon.chats).toHaveLength(1);
  });

  test("a press on Stop right after a reply's send does not stop the reply", async () => {
    const daemon = readyDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.type(await message(), "Hello{Enter}");
    stream.send(chatEvent(textChunk("Part")));
    await screen.findByText("Part");

    fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 2 });
    stream.send(chatEvent(textChunk(" two.")));
    stream.send(chatEnd(2));
    expect(await screen.findByText("Part two.")).toBeInTheDocument();
    expect(screen.queryByText("Stopped. The text above is what the model wrote before the stop.")).not.toBeInTheDocument();
  });

  test("while the pinned question is open, the line and the place of the reply say that no load runs", async () => {
    const daemon = notLoadedDaemon();
    daemon.policy = { ...daemon.policy, pinned: ["demo-chat"] };
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");

    expect(await screen.findByRole("alertdialog", { name: "Replace Demo Chat 1B?" })).toBeInTheDocument();
    expect(lineText("Your message loads Other Chat 3B. Spork unloads Demo Chat 1B first.")).toBeDefined();
    expect(screen.queryByText(/is loading/)).not.toBeInTheDocument();
    expect(screen.queryByText("Starting")).not.toBeInTheDocument();
    expect(screen.queryByText("On disk")).not.toBeInTheDocument();
  });

  test("while a Stop's cancel is out, the place of the reply and the line say that the load is stopping, not that it keeps loading", async () => {
    const daemon = notLoadedDaemon();
    let release: () => void = () => undefined;
    daemon.cancelHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));

    await user.click(await screen.findByRole("button", { name: "Stop" }));
    // The cancel is held by the daemon, so the page shows the cancel as out, and the daemon has not recorded it yet.
    const log = await screen.findByRole("log");
    expect(within(log).getByText("Stopping the load")).toBeInTheDocument();
    expect(lineText("Stopping the load")).toBeDefined();
    expect(within(log).queryByText(/keeps loading/)).not.toBeInTheDocument();

    act(() => {
      release();
    });
    await waitFor(() => expect(within(log).getByText("The load was stopped.")).toBeInTheDocument());
  });

  test.each([
    ["starting", "starting"],
    ["queued with its unload started", "queued-started"],
  ] as const)(
    "a cancel answered as %s says that the load goes on, in the line and in the log",
    async (_name, answer) => {
      const daemon = notLoadedDaemon();
      daemon.cancelTo = answer;
      const user = userEvent.setup({ delay: null });
      await renderChat(daemon);
      await chooseOther(user);
      await user.type(await message(), "Hello{Enter}");
      await waitFor(() => expect(daemon.starts).toHaveLength(1));

      await user.click(await screen.findByRole("button", { name: "Stop" }));
      await waitFor(() => expect(daemon.cancels).toHaveLength(1));
      await waitFor(() => expect(lineText(GOES_ON)).toBeDefined());
      expect(within(screen.getByRole("log")).getByText(GOES_ON)).toBeInTheDocument();
      expect(daemon.chats).toHaveLength(0);
      expect(await message()).toHaveValue("Hello");
    },
  );

  test("with nothing loaded, a model with 'Unload not confirmed' is never the default", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel];
    daemon.fitList = { models: [], truncated: false, basis: null };
    daemon.instances = [
      fakeInstance({
        id: "i-stuck",
        state: "stopped",
        model: "demo-chat",
        model_name: "Demo Chat 1B",
        served_name: "demo-chat",
        ready_at: "2026-01-01T00:00:03Z",
        failure: { class: "stop", code: FailureStopFailed, message: "Invented.", log_tail: [], advice: null },
        stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
      }),
    ];
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await settle();

    expect(await screen.findByRole("button", { name: "Choose a model" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Model: Demo Chat 1B" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    await user.type(await message(), "Hello{Enter}");
    expect(daemon.starts).toHaveLength(0);
  });

  test("with nothing loaded, a conversions read that fails does not hold the default back", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel];
    daemon.fitList = { models: [], truncated: false, basis: null };
    // The prep route answers 404 here, as a daemon without it: the default is still offered.
    await renderChat(daemon);
    await settle();
    expect(await screen.findByRole("button", { name: "Model: Demo Chat 1B" })).toBeEnabled();
  });

  test("when another window starts a load while the list is open, the list closes and the focus goes to the box", async () => {
    const daemon = readyDaemon();
    daemon.models = [fakeModel, otherModel];
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.click(await screen.findByRole("button", { name: "Model: Demo Chat 1B" }));
    expect(screen.getByRole("menu", { name: "Model" })).toBeInTheDocument();

    act(() => {
      const loading = fakeInstance({
        id: "i-other-window",
        state: "loading",
        model: "other-model",
        served_name: "other-model",
        model_name: "Other Chat 3B",
      });
      daemon.instances = [loading, ...daemon.instances];
      daemon.publish("fleet.instance", loading);
    });

    await waitFor(() => expect(screen.queryByRole("menu", { name: "Model" })).not.toBeInTheDocument());
    expect(await message()).toHaveFocus();
  });
});

describe("Chat prompt progress", () => {
  test("shows how much of the prompt is read, then the reply", async () => {
    const daemon = progressDaemon(true);
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    stream.send(chatEvent(progressChunk(25, 100)));
    expect(await within(log).findByText("Reading the prompt: 25% (25 of 100 tokens)")).toBeInTheDocument();
    stream.send(chatEvent(progressChunk(75, 100)));
    expect(await within(log).findByText("Reading the prompt: 75% (75 of 100 tokens)")).toBeInTheDocument();

    stream.send(chatEvent(textChunk("Hi")));
    expect(await within(log).findByText("Hi")).toBeInTheDocument();
    expect(within(log).queryByText(/Reading the prompt/)).not.toBeInTheDocument();
    stream.send(chatEnd(1));

    expect(daemon.chats[0]).toMatchObject({ return_progress: true });
  });

  test("an engine that reports nothing gets no unknown field", async () => {
    const daemon = progressDaemon(false);
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    expect(within(log).getByText("Waiting for the reply")).toBeInTheDocument();
    expect(daemon.chats[0]).not.toHaveProperty("return_progress");
    stream.send(chatEnd(0));
  });

  test("an engine with the flag that sends no report keeps the waiting line", async () => {
    const daemon = progressDaemon(true);
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    const user = userEvent.setup();
    await renderChat(daemon);

    await user.type(await message(), "Hello{Enter}");
    const log = await screen.findByRole("log", { name: "Conversation" });
    expect(within(log).getByText("Waiting for the reply")).toBeInTheDocument();
    stream.send(chatEnd(0));
  });
});

describe("the smaller points of a message to any model", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  test("a load that waits behind a reply: the line does not say that the model loads", async () => {
    const daemon = notLoadedDaemon({ in_flight: 1 });
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    expect(await within(await screen.findByRole("log")).findByText("Waits for 1 reply of Demo Chat 1B")).toBeInTheDocument();
    expect(lineText("Your message goes to Other Chat 3B when it is ready.")).toBeDefined();
    expect(screen.queryByText(/is loading/)).not.toBeInTheDocument();
  });

  test("a Stop before the answer keeps the focus on the button until Send is on again", async () => {
    const daemon = notLoadedDaemon();
    let release: () => void = () => undefined;
    daemon.startHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    const button = await screen.findByRole("button", { name: "Stop" });
    button.focus();
    vi.setSystemTime(Date.now() + 600);
    await user.keyboard("{Enter}");
    expect(await within(screen.getByRole("log")).findByText("Stopping the load")).toBeInTheDocument();
    expect(button).toHaveAccessibleName("Stop");
    expect(button).toBeEnabled();
    fireEvent.click(button, { detail: 1 });
    act(() => {
      release();
    });
    await waitFor(() => expect(daemon.cancels).toHaveLength(1));
    await waitFor(() => expect(button).toHaveAccessibleName("Send"));
    await waitFor(() => expect(button).toBeEnabled());
    expect(button).toHaveFocus();
    expect(daemon.cancels).toHaveLength(1);
    expect(daemon.starts).toHaveLength(1);
  });

  test("a Stop before the answer holds the box while the canceled load stops, and ends with Send", async () => {
    const daemon = notLoadedDaemon();
    daemon.cancelEnds = false;
    let release: () => void = () => undefined;
    daemon.startHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    const button = await screen.findByRole("button", { name: "Stop" });
    button.focus();
    vi.setSystemTime(Date.now() + 600);
    await user.keyboard("{Enter}");
    expect(await within(screen.getByRole("log")).findByText("Stopping the load")).toBeInTheDocument();
    act(() => {
      release();
    });
    await waitFor(() => expect(daemon.cancels).toHaveLength(1));
    // The canceled instance is still stopping: the box stays held, and Stop keeps the focus.
    await waitFor(() => expect(lineText("Stopping the load")).toBeDefined());
    expect(button).toHaveAccessibleName("Stop");
    expect(button).toHaveFocus();
    expect(await message()).toHaveAttribute("readonly");
    expect(screen.queryByText("Another model is loading or unloading. Wait until it ends.")).not.toBeInTheDocument();

    // The canceled instance ends: the box is free, and no message went out.
    act(() => {
      daemon.updateInstance(daemon.cancels[0] ?? "", { state: "stopped", stopped_at: "2026-01-01T00:10:00Z", stop_reason: "user" });
    });
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    expect(await message()).not.toHaveAttribute("readonly");
    expect(daemon.chats).toHaveLength(0);
  });

  test("a Stop before the answer holds the box at every read of the fleet until the cancel is sent", async () => {
    const daemon = notLoadedDaemon();
    let release: () => void = () => undefined;
    daemon.startHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    const button = await screen.findByRole("button", { name: "Stop" });
    button.focus();
    vi.setSystemTime(Date.now() + 600);
    await user.keyboard("{Enter}");
    expect(await within(screen.getByRole("log")).findByText("Stopping the load")).toBeInTheDocument();

    // Every read of the list is held. Each held read is a moment in which the answer of the start has not
    // sent its cancel yet, and the box must stay held at each of them.
    const held: (() => void)[] = [];
    daemon.fleetHold = (free) => {
      held.push(free);
    };
    act(() => {
      release();
    });
    for (let index = 0; index < 10; index += 1) {
      await waitFor(() => expect(held.length + daemon.cancels.length).toBeGreaterThan(0));
      if (daemon.cancels.length > 0) {
        break;
      }
      await settle();
      expect(button).toHaveAccessibleName("Stop");
      expect(lineText("Stopping the load")).toBeDefined();
      expect(within(screen.getByRole("log")).getByText("Stopping the load")).toBeInTheDocument();
      expect(await message()).toHaveAttribute("readonly");
      fireEvent.keyDown(await message(), { key: "Enter" });
      expect(daemon.starts).toHaveLength(1);
      act(() => {
        for (const free of held.splice(0)) {
          free();
        }
      });
    }
    await waitFor(() => expect(daemon.cancels).toHaveLength(1));

    daemon.fleetHold = null;
    act(() => {
      for (const free of held.splice(0)) {
        free();
      }
    });
    await waitFor(() => expect(button).toHaveAccessibleName("Send"));
    await waitFor(() => expect(button).toBeEnabled());
    expect(daemon.cancels).toHaveLength(1);
    expect(daemon.starts).toHaveLength(1);
    expect(daemon.chats).toHaveLength(0);
    expect(await message()).not.toHaveAttribute("readonly");
    expect(await message()).toHaveValue("Hello");
  });

  test("with nothing loaded, an unload that is not confirmed says above the box why nothing can be sent", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel, otherModel];
    daemon.instances = [
      fakeInstance({
        id: "i-stuck",
        state: "stopped",
        ready_at: "2026-01-01T00:00:03Z",
        failure: { class: "stop", code: FailureStopFailed, message: "Invented.", log_tail: [], advice: null },
        stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
      }),
    ];
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() =>
      expect(
        lineText("Spork could not confirm that Demo Chat 1B was unloaded. Unload it again in the model list, then choose a model."),
      ).toBeDefined(),
    );
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    fireEvent.keyDown(await message(), { key: "Enter" });
    await settle();
    expect(daemon.starts).toHaveLength(0);
    expect(daemon.chats).toHaveLength(0);
  });

  test("while a model is ready, the line does not name an unload that is not confirmed", async () => {
    const daemon = readyDaemon();
    daemon.instances = [
      ...daemon.instances,
      fakeInstance({
        id: "i-stuck",
        model: "other-model",
        model_name: "Other Chat 3B",
        served_name: "other-model",
        state: "stopped",
        ready_at: "2026-01-01T00:00:03Z",
        failure: { class: "stop", code: FailureStopFailed, message: "Invented.", log_tail: [], advice: null },
        stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
      }),
    ];
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.type(await message(), "Hello");
    await settle();
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
    expect(screen.queryByText(/could not confirm that/)).not.toBeInTheDocument();
  });

  test("a second Enter right after Unload and load does not stop the load", async () => {
    const daemon = notLoadedDaemon();
    daemon.policy = { ...daemon.policy, pinned: ["demo-chat"] };
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello");
    screen.getByRole("button", { name: "Send" }).focus();
    await user.keyboard("{Enter}");
    const confirm = await screen.findByRole("button", { name: "Unload and load" });
    vi.setSystemTime(Date.now() + 3000);
    confirm.focus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    const stop = screen.getByRole("button", { name: "Stop" });
    expect(stop).toHaveFocus();
    vi.setSystemTime(Date.now() + 100);
    fireEvent.click(stop, { detail: 0 });
    await waitFor(() => expect(daemon.starts).toHaveLength(2));
    expect(await message()).toHaveAttribute("readonly");
    expect(daemon.stops).toHaveLength(0);
  });

  test("while an unload is not confirmed, every other model is off, and the reason names that model", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel, otherModel];
    daemon.instances = [
      fakeInstance({
        id: "i-stuck",
        state: "stopped",
        ready_at: "2026-01-01T00:00:03Z",
        failure: { class: "stop", code: FailureStopFailed, message: "Invented.", log_tail: [], advice: null },
        stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
      }),
    ];
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await user.click(await screen.findByRole("button", { name: "Choose a model" }));
    const row = await screen.findByRole("menuitemradio", { name: "Other Chat 3B" });
    expect(row).toHaveAttribute("aria-disabled", "true");
    // The row is tied to the line of the stuck model, and says its short reason. It does not send to the Models page.
    expect(row).toHaveAccessibleDescription(/Spork could not confirm that the engine of Demo Chat 1B has ended/);
    expect(row).toHaveAccessibleDescription(/Off until the unload works\./);
    expect(row).not.toHaveAccessibleDescription(/Models page/);
  });

  test("with nothing loaded, the default waits for the read of the conversions", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel];
    daemon.fitList = { models: [], truncated: false, basis: null };
    let release: () => void = () => undefined;
    daemon.prepHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    await renderChat(daemon);
    await settle();
    expect(await screen.findByRole("button", { name: "Choose a model" })).toBeInTheDocument();
    act(() => {
      release();
    });
    expect(await screen.findByRole("button", { name: "Model: Demo Chat 1B" })).toBeInTheDocument();
  });

  test("a load that a Stop left running does not lock the box when it is unloaded later", async () => {
    const daemon = notLoadedDaemon();
    const user = userEvent.setup({ delay: null });
    await renderChat(daemon);
    await chooseOther(user);
    await user.type(await message(), "Hello{Enter}");
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const id = queuedOf(daemon).id;
    act(() => {
      daemon.updateInstance(id, { state: "loading", progress: 0.4 });
      daemon.publish("fleet.instance", daemon.instances.find((instance) => instance.id === id));
    });
    // The reply shows the progress of a loading instance: the page has the state before Stop is pressed.
    await within(await screen.findByRole("log")).findByRole("progressbar");
    await user.click(await screen.findByRole("button", { name: "Stop" }));
    expect(daemon.cancels).toHaveLength(0);

    act(() => {
      daemon.updateInstance(id, { state: "ready" });
      daemon.publish("fleet.instance", daemon.instances.find((instance) => instance.id === id));
    });
    await user.type(await message(), "Draft");
    act(() => {
      daemon.updateInstance(id, { state: "stopping" });
      daemon.publish("fleet.instance", daemon.instances.find((instance) => instance.id === id));
    });
    await waitFor(() => expect(screen.queryByRole("button", { name: "Model: Demo Chat 1B" })).not.toBeInTheDocument());
    expect(await message()).not.toHaveAttribute("readonly");
    // The model unloads, so no send is possible now; the button still reads Send, and it is not Stop.
    expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument();
    expect(screen.queryByText("Stopping the load")).not.toBeInTheDocument();
    expect(daemon.cancels).toHaveLength(0);
  });

  test("Send shows no tooltip over the box", async () => {
    const daemon = readyDaemon();
    await renderChat(daemon);
    const send = await screen.findByRole("button", { name: "Send" });
    await waitFor(() => expect(send).toBeEnabled());
    act(() => send.focus());
    expect(document.querySelector('[role="tooltip"]')).toBeNull();
  });
});
