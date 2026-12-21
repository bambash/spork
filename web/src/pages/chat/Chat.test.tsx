import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { consoleLines } from "../../test/fetchLog";
import { chatEnd, chatEvent, ChatStream, FakeDaemon, fakeInstance, textChunk } from "../../test/fakeDaemon";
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
async function renderChat(daemon: FakeDaemon, clock: { now: number } = { now: 0 }) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/chat" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Chat now={() => clock.now} frame={microtaskFrame} />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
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

  test("offers Serve when no model is ready, and says when one is loading", async () => {
    const empty = new FakeDaemon();
    const first = await renderChat(empty);
    expect(await screen.findByText("No model is ready.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Serve" })).toHaveAttribute("href", "/serve");
    first.unmount();
    current?.api.stop();

    const loading = new FakeDaemon();
    loading.instances = [fakeInstance({ state: "loading", progress: 0.2 })];
    await renderChat(loading);
    expect(await screen.findByText("The model is still loading.")).toBeInTheDocument();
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
    expect(await screen.findByText("The model is still loading.")).toBeInTheDocument();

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

/** The text that the page could leave in browser storage, the address or the cookies. */
function storedText(): string {
  const local = Object.keys(window.localStorage).map((key) => `${key}=${window.localStorage.getItem(key) ?? ""}`);
  const session = Object.keys(window.sessionStorage).map((key) => `${key}=${window.sessionStorage.getItem(key) ?? ""}`);
  return [...local, ...session, document.cookie, window.location.href].join("\n");
}
