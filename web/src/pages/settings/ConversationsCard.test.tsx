import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";

import { ApiProvider } from "../../api/provider";
import { SESSION_KEY } from "../../api/session";
import { PrefsProvider } from "../../app/prefs";
import { testApi, type TestApi } from "../../test/api";
import { FakeChats } from "../../test/fakeChats";
import { FakeDaemon } from "../../test/fakeDaemon";
import type { Fetch } from "../../api/client";
import { settleUntil } from "../../test/sessionEnv";
import { ConversationsCard } from "./ConversationsCard";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the card for a signed-in browser, and waits until the setting is read. */
async function renderCard(daemon: FakeDaemon, fetch: Fetch) {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon, { fetch });
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  current = made;
  render(
    <PrefsProvider>
      <ApiProvider api={made.api}>
        <ConversationsCard />
      </ApiProvider>
    </PrefsProvider>,
  );
  await screen.findByRole("group", { name: "Conversations" });
  await waitFor(() => expect(screen.queryByText("Reading the conversation setting")).not.toBeInTheDocument());
}

/** A daemon with the store of the conversations, and two of them kept. */
function withStore(): { daemon: FakeDaemon; chats: FakeChats } {
  const daemon = new FakeDaemon();
  const chats = new FakeChats(daemon);
  chats.add({ title: "First" });
  chats.add({ title: "Second" });
  return { daemon, chats };
}

describe("Settings: Conversations", () => {
  test("shows the switch on, and the count of the kept conversations", async () => {
    const { daemon, chats } = withStore();
    await renderCard(daemon, chats.fetch);
    expect(screen.getByRole("switch", { name: "Keep conversations" })).toBeChecked();
    expect(screen.getByText("2 conversations are kept.")).toBeInTheDocument();
  });

  test("turns the setting off, and the store has it off", async () => {
    const { daemon, chats } = withStore();
    await renderCard(daemon, chats.fetch);
    const user = userEvent.setup();

    await user.click(screen.getByRole("switch", { name: "Keep conversations" }));

    await waitFor(() => expect(screen.getByRole("switch", { name: "Keep conversations" })).not.toBeChecked());
    expect(chats.keep).toBe(false);
    expect(chats.writes()).toEqual([{ method: "PUT", path: "/api/v1/settings/chat", body: { keep_history: false } }]);
  });

  test("delete all asks first; Keep them sends nothing; Delete all empties the store", async () => {
    const { daemon, chats } = withStore();
    await renderCard(daemon, chats.fetch);
    const user = userEvent.setup();

    await user.click(screen.getByRole("button", { name: "Delete all conversations" }));
    const dialog = screen.getByRole("alertdialog", { name: "Delete all conversations?" });
    await user.click(within(dialog).getByRole("button", { name: "Keep them" }));
    expect(chats.conversations.size).toBe(2);
    expect(chats.writes()).toEqual([]);

    await user.click(screen.getByRole("button", { name: "Delete all conversations" }));
    await user.click(within(screen.getByRole("alertdialog", { name: "Delete all conversations?" })).getByRole("button", { name: "Delete all" }));

    await waitFor(() => expect(screen.getByText("0 conversations are kept.")).toBeInTheDocument());
    expect(chats.conversations.size).toBe(0);
    expect(screen.getByRole("button", { name: "Delete all conversations" })).toBeDisabled();
  });

  test("a failed save of the setting shows its notice", async () => {
    const { daemon, chats } = withStore();
    const fetch: Fetch = (input, init) =>
      init.method === "PUT" && input.endsWith("/settings/chat")
        ? Promise.resolve(
            new Response(JSON.stringify({ error: { code: "invalid_request", message: "No.", detail: {} } }), {
              status: 400,
              headers: { "Content-Type": "application/json" },
            }),
          )
        : chats.fetch(input, init);
    await renderCard(daemon, fetch);
    const user = userEvent.setup();

    await user.click(screen.getByRole("switch", { name: "Keep conversations" }));

    expect(await screen.findByText("The setting was not saved.")).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "Keep conversations" })).toBeChecked();
  });

  test("is hidden when the daemon has no conversations", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    const made = testApi(daemon);
    made.api.start();
    await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
    current = made;
    const { container } = render(
      <PrefsProvider>
        <ApiProvider api={made.api}>
          <ConversationsCard />
        </ApiProvider>
      </PrefsProvider>,
    );
    await settleUntil(() => made.api.session.getState().kind === "signedIn");
    expect(container).toBeEmptyDOMElement();
  });
});
