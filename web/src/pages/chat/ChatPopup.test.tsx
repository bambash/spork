import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import type { Instance } from "../../api/types.gen";
import { App } from "../../App";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeInstance, fakeMeta, fakeModel, fakeNotification } from "../../test/fakeDaemon";

let current: TestApi;

afterEach(() => {
  current.api.stop();
  vi.unstubAllGlobals();
});

/** The failed instance. It ended at 00:05:00; its popups are raised after that time. */
const failed: Partial<Instance> = {
  state: "failed",
  stopped_at: "2026-01-01T00:05:00Z",
  failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
};

/** A notification of a load that failed, for the model of the Chat page. */
function loadFailed(id: string, created: string, model = "Demo Chat 1B") {
  return fakeNotification({ id, created_at: created, params: { model_name: model, class: "crash" } });
}

/** The App on the Chat page, with a model that loads and a message that waits for it. */
async function waitingChat(): Promise<FakeDaemon> {
  vi.stubGlobal("scrollTo", vi.fn());
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "notifications"] };
  daemon.models = [fakeModel];
  daemon.instances = [fakeInstance({ id: "i-load", state: "loading" })];
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/chat" });
  render(
    <Router hook={hook}>
      <App api={current.api} />
    </Router>,
  );
  await waitFor(() => expect(current.api.stream.status()).toBe("open"), { timeout: 15_000 });
  await userEvent.type(await screen.findByRole("textbox", { name: "Message" }), "Hello{Enter}");
  await screen.findByText("Your message goes to Demo Chat 1B when it is ready.");
  return daemon;
}

test("the popup of a failed load closes when the place of the reply says why, and another popup stays", async () => {
  const daemon = await waitingChat();
  act(() => {
    daemon.updateInstance("i-load", failed);
    daemon.raiseNotification(loadFailed("n-same", "2026-01-01T00:05:01Z"));
    daemon.raiseNotification(fakeNotification({ id: "n-other", params: { model_name: "Heron 4B", class: "crash" } }));
  });
  expect(await within(await screen.findByRole("log")).findByText("Invented engine message.")).toBeInTheDocument();
  const region = await screen.findByRole("region", { name: "New notifications" });
  await waitFor(() => expect(within(region).queryByText("Demo Chat 1B did not load")).not.toBeInTheDocument());
  expect(within(region).getByText("Heron 4B did not load")).toBeInTheDocument();
  // It is read, not dismissed: the list of the bell keeps it. It is marked once.
  await waitFor(() => expect(daemon.notifications.find((note) => note.id === "n-same")?.read).toBe(true));
  expect(daemon.notificationCalls.filter((route) => route === "POST /api/v1/notifications/n-same/read")).toHaveLength(1);
});

test("a later failure of the same model keeps its popup, and is not marked read", async () => {
  const daemon = await waitingChat();
  act(() => {
    daemon.updateInstance("i-load", failed);
    daemon.raiseNotification(loadFailed("n-first", "2026-01-01T00:05:01Z"));
  });
  await waitFor(() => expect(daemon.notificationCalls).toContain("POST /api/v1/notifications/n-first/read"));
  // A second failure of the same model, from another window, after the first was handled.
  act(() => {
    daemon.raiseNotification(loadFailed("n-again", "2026-01-01T00:09:00Z"));
  });
  const region = await screen.findByRole("region", { name: "New notifications" });
  expect(await within(region).findByText("Demo Chat 1B did not load")).toBeInTheDocument();
  expect(daemon.notifications.find((note) => note.id === "n-again")?.read).toBe(false);
  expect(daemon.notificationCalls).not.toContain("POST /api/v1/notifications/n-again/read");
});

test("an older popup of the same model leaves for the newer one and stays unread", async () => {
  const daemon = await waitingChat();
  act(() => {
    daemon.raiseNotification(loadFailed("n-old", "2026-01-01T00:01:00Z"));
  });
  const region = await screen.findByRole("region", { name: "New notifications" });
  expect(await within(region).findByText("Demo Chat 1B did not load")).toBeInTheDocument();
  // The instance fails before the newer notification arrives. The Chat page must not close n-old: it was raised before the end.
  act(() => {
    daemon.updateInstance("i-load", failed);
  });
  expect(await within(await screen.findByRole("log")).findByText("Invented engine message.")).toBeInTheDocument();
  expect(within(region).getByText("Demo Chat 1B did not load")).toBeInTheDocument();
  expect(daemon.notificationCalls).not.toContain("POST /api/v1/notifications/n-old/read");
  act(() => {
    daemon.raiseNotification(loadFailed("n-same", "2026-01-01T00:05:01Z"));
  });
  await waitFor(() => expect(within(region).queryByText("Demo Chat 1B did not load")).not.toBeInTheDocument());
  expect(daemon.notificationCalls).not.toContain("POST /api/v1/notifications/n-old/read");
  expect(daemon.notifications.find((note) => note.id === "n-old")?.read).toBe(false);
});

test("a model that was ready and then failed: a later failed load keeps its popup", async () => {
  const daemon = await waitingChat();
  act(() => {
    daemon.updateInstance("i-load", { ...failed, ready_at: "2026-01-01T00:04:00Z" });
  });
  expect(await within(await screen.findByRole("log")).findByText("Invented engine message.")).toBeInTheDocument();
  act(() => {
    daemon.raiseNotification(loadFailed("n-later", "2026-01-01T00:05:04Z"));
  });
  const region = await screen.findByRole("region", { name: "New notifications" });
  expect(await within(region).findByText("Demo Chat 1B did not load")).toBeInTheDocument();
  expect(daemon.notificationCalls).not.toContain("POST /api/v1/notifications/n-later/read");
  expect(daemon.notifications.find((note) => note.id === "n-later")?.read).toBe(false);
});

test("a failure whose popup never came leaves the next one", async () => {
  const daemon = await waitingChat();
  act(() => {
    daemon.updateInstance("i-load", failed);
  });
  expect(await within(await screen.findByRole("log")).findByText("Invented engine message.")).toBeInTheDocument();
  act(() => {
    daemon.raiseNotification(loadFailed("n-next", "2026-01-01T00:09:00Z"));
  });
  const region = await screen.findByRole("region", { name: "New notifications" });
  expect(await within(region).findByText("Demo Chat 1B did not load")).toBeInTheDocument();
  expect(daemon.notificationCalls).not.toContain("POST /api/v1/notifications/n-next/read");
});

test("a failure with no end time closes no popup", async () => {
  const daemon = await waitingChat();
  act(() => {
    daemon.updateInstance("i-load", { ...failed, stopped_at: null });
  });
  expect(await within(await screen.findByRole("log")).findByText("Invented engine message.")).toBeInTheDocument();
  act(() => {
    daemon.raiseNotification(loadFailed("n-timeless", new Date(Date.now() + 60_000).toISOString()));
  });
  const region = await screen.findByRole("region", { name: "New notifications" });
  expect(await within(region).findByText("Demo Chat 1B did not load")).toBeInTheDocument();
  expect(daemon.notificationCalls).not.toContain("POST /api/v1/notifications/n-timeless/read");
});
