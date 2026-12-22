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

const failed: Partial<Instance> = {
  state: "failed",
  failure: { class: "crash", code: "crash", message: "Invented engine message.", log_tail: [], advice: null },
};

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
    daemon.raiseNotification(fakeNotification({ id: "n-same", params: { model_name: "Demo Chat 1B", class: "crash" } }));
    daemon.raiseNotification(fakeNotification({ id: "n-other", params: { model_name: "Heron 4B", class: "crash" } }));
  });
  expect(await within(await screen.findByRole("log")).findByText("Invented engine message.")).toBeInTheDocument();
  const region = await screen.findByRole("region", { name: "New notifications" });
  await waitFor(() => expect(within(region).queryByText("Demo Chat 1B did not load")).not.toBeInTheDocument());
  expect(within(region).getByText("Heron 4B did not load")).toBeInTheDocument();
  // It is read, not dismissed: the list of the bell keeps it.
  await waitFor(() => expect(daemon.notifications.find((note) => note.id === "n-same")?.read).toBe(true));
});
