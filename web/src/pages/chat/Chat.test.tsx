import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { consoleLines } from "../../test/fetchLog";
import { chatEnd, chatEvent, ChatStream, FakeDaemon, fakeInstance, textChunk } from "../../test/fakeDaemon";
import { Chat } from "./Chat";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the chat page signed in to the daemon, with a clock the test sets. */
async function renderChat(daemon: FakeDaemon, clock: { now: number } = { now: 0 }) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/chat" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Chat now={() => clock.now} />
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

    const stored = Object.keys(window.localStorage)
      .map((key) => `${key}=${window.localStorage.getItem(key) ?? ""}`)
      .join("\n");
    const logged = consoleLines().join("\n");
    for (const text of [stored, logged]) {
      expect(text).not.toContain("Hello");
      expect(text).not.toContain("Hi there");
    }
  });
});
