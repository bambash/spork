import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeInstance } from "../../test/fakeDaemon";
import { TopicFleetInstance } from "../../api/types.gen";
import { settle } from "../../test/sessionEnv";
import { LoadedModelCard, type LoadedModelCardProps } from "./LoadedModelCard";

const GIB = 2 ** 30;

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** A time that is the given number of minutes before now, in RFC 3339. */
function minutesAgo(minutes: number): string {
  return new Date(Date.now() - minutes * 60_000).toISOString();
}

/** Renders the card signed in to a fake daemon. */
async function renderCard(daemon: FakeDaemon, props: Partial<LoadedModelCardProps> = {}) {
  current = await signedInApi(daemon);
  const location = memoryLocation({ path: "/", record: true });
  const view = render(
    <Router hook={location.hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <LoadedModelCard memory={props.memory ?? null} checklist={props.checklist ?? false} primary={props.primary ?? true} />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return { ...view, location };
}

describe("LoadedModelCard", () => {
  test("shows a loaded model with its facts", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [
      fakeInstance({ state: "ready", engine_version: "0.9.0", ready_at: minutesAgo(2) }),
    ];
    await renderCard(daemon);
    expect(await screen.findByRole("heading", { level: 3, name: "Demo Chat 1B" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "Now serving" })).toBeInTheDocument();
    expect(screen.getByText("Ready")).toBeInTheDocument();
    expect(screen.getByText("Fake engine 0.9.0")).toBeInTheDocument();
    expect(screen.getByText("Context 8,192 tokens")).toBeInTheDocument();
    expect(screen.getByText("Loaded 2 min ago")).toBeInTheDocument();
  });

  test("shows the GPU memory that a ready model holds, as the last fact", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [
      fakeInstance({ state: "ready", ready_at: minutesAgo(2), gpu_memory_bytes: Math.round(55.1 * GIB) }),
    ];
    await renderCard(daemon);
    expect(await screen.findByText("Holds 55.1 GB of GPU memory")).toBeInTheDocument();
    const facts = screen.getByText("Loaded 2 min ago").closest("ul") as HTMLElement;
    expect(within(facts).getAllByRole("listitem").at(-1)).toHaveTextContent("Holds 55.1 GB of GPU memory");
  });

  test("shows no GPU memory line without a reading or before the model is ready", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", ready_at: minutesAgo(2), gpu_memory_bytes: null })];
    await renderCard(daemon);
    expect(await screen.findByText("Loaded 2 min ago")).toBeInTheDocument();
    expect(screen.queryByText(/^Holds /)).toBeNull();
  });

  test("shows no GPU memory line for a loading model, even with a number", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "loading", gpu_memory_bytes: Math.round(55.1 * GIB) })];
    await renderCard(daemon);
    expect(await screen.findByRole("heading", { level: 3, name: "Demo Chat 1B" })).toBeInTheDocument();
    expect(screen.queryByText(/^Holds /)).toBeNull();
  });

  test("says the engine stopped, and never Ready, after a failure inside a request", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [
      fakeInstance({
        state: "ready",
        ready_at: minutesAgo(2),
        engine_fault: { phase: "stopped", count: 1, last_at: minutesAgo(1), message: "" },
      }),
    ];
    await renderCard(daemon);
    expect(await screen.findByText("Engine stopped")).toBeInTheDocument();
    expect(screen.queryByText("Ready")).toBeNull();
  });

  test("shows the engine name alone when the version is not known", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", engine_version: "" })];
    await renderCard(daemon);
    expect(await screen.findByText("Fake engine")).toBeInTheDocument();
    expect(screen.queryByText(/^Fake engine \d/)).not.toBeInTheDocument();
  });

  test("unloads with one press and no dialog", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    daemon.unloadTo = "stopped";
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    const empty = await screen.findByText("Nothing is loaded.");
    await waitFor(() => expect(empty).toHaveFocus());
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  test("with no reply running, one press sends the unload", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", in_flight: 0 })];
    daemon.unloadTo = "stopped";
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    await screen.findByText("Nothing is loaded.");
    expect(daemon.stops).toEqual([daemon.instances[0]?.id]);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  test("with a reply running, one press asks first and sends no unload", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", in_flight: 2 })];
    daemon.unloadTo = "stopped";
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Unload Demo Chat 1B?" });
    expect(within(dialog).getByText("It answers 2 requests now. An unload cuts the replies.")).toBeInTheDocument();
    expect(daemon.stops).toEqual([]);
    expect(screen.getByRole("button", { name: "Keep it loaded" })).toHaveFocus();
  });

  test("confirming the question sends one unload", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", in_flight: 2 })];
    daemon.unloadTo = "stopped";
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Unload Demo Chat 1B?" });
    await user.click(within(dialog).getByRole("button", { name: "Unload" }));
    const empty = await screen.findByText("Nothing is loaded.");
    await waitFor(() => expect(empty).toHaveFocus());
    expect(daemon.stops).toEqual([daemon.instances[0]?.id]);
  });

  test("keeping the model closes the question, sends nothing and returns the focus to Unload", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", in_flight: 1 })];
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    await screen.findByRole("alertdialog");
    await user.click(screen.getByRole("button", { name: "Keep it loaded" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Unload" })).toHaveFocus();
    expect(daemon.stops).toEqual([]);
  });

  test("says when the unload failed", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    daemon.refuseUnload = { status: 500, code: "internal_error", message: "The engine did not stop." };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    expect(await screen.findByText("The model did not unload.")).toBeInTheDocument();
    expect(screen.getByText("The engine did not stop.")).toBeInTheDocument();
  });

  test("stays quiet for an instance that is gone", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    daemon.refuseUnload = { status: 404, code: "instance_not_found", message: "There is no such instance." };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    await act(() => settle());
    expect(screen.queryByText("The model did not unload.")).not.toBeInTheDocument();
  });

  test("shows the progress of a load, and no Open Chat", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "loading", progress: 0.42, detail: "Reading the weights" })];
    await renderCard(daemon);
    expect(await screen.findByText("42% loaded")).toBeInTheDocument();
    expect(screen.getByText("Reading the weights")).toBeInTheDocument();
    expect(screen.getByText("Loading")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Open Chat" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Load another model" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Unload" })).toBeInTheDocument();
  });

  test("shows no percentage of a load without a progress", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "loading", progress: null })];
    await renderCard(daemon);
    expect(await screen.findByText("Loading")).toBeInTheDocument();
    expect(screen.queryByText(/loaded$/)).not.toBeInTheDocument();
  });

  test("shows the cause of a failed load and leads to Models", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [
      fakeInstance({
        state: "failed",
        failure: { class: "engine", code: "engine_exited", message: "The engine exited.", log_tail: [], advice: null },
      }),
    ];
    const { location } = await renderCard(daemon);
    expect(await screen.findByText("The engine exited.")).toBeInTheDocument();
    expect(screen.getByText("Failed")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Open Models" }));
    expect(location.history.at(-1)).toBe("/models");
  });

  test("with no model has one action, Open Models; with the checklist, none", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [];
    const first = await renderCard(daemon);
    expect(await screen.findByRole("button", { name: "Open Models" })).toBeInTheDocument();
    expect(screen.getByText("Nothing is loaded.")).toBeInTheDocument();
    first.unmount();
    current?.api.stop();

    await renderCard(daemon, { checklist: true });
    expect(await screen.findByText("Nothing is loaded.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Open Models" })).not.toBeInTheDocument();
  });

  test("says that the memory has no reading, and never shows zero", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    await renderCard(daemon, { memory: null });
    const meter = await screen.findByText("GPU memory");
    const group = meter.closest("div")?.parentElement as HTMLElement;
    expect(within(group).getByText("No reading yet")).toBeInTheDocument();
    expect(within(group).queryByText(/^0 /)).not.toBeInTheDocument();
    expect(screen.getByText("In use on this machine by all programs, this model included.")).toBeInTheDocument();
  });

  test("shows the memory of the machine as a meter for a ready model", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    await renderCard(daemon, { memory: { used: 12 * GIB, total: 64 * GIB } });
    const meter = await screen.findByRole("meter", { name: "GPU memory" });
    expect(meter.getAttribute("aria-valuetext")?.replaceAll("\u00a0", " ")).toBe("12 GB of 64 GB");
  });

  test("has a plain button while the invite holds the primary one", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [];
    await renderCard(daemon, { primary: false });
    expect(await screen.findByRole("button", { name: "Open Models" })).toHaveAttribute("data-variant", "plain");
  });

  test("offers to read the fleet again after an error", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    daemon.refuseFleetRead = { status: 500, code: "internal_error", message: "The fleet did not answer." };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Try again" }));
    await act(() => settle());
    expect(screen.getByText("The running model could not be read.")).toBeInTheDocument();
    daemon.refuseFleetRead = null;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("heading", { level: 3, name: "Demo Chat 1B" })).toBeInTheDocument();
  });

  test("does not move the focus on a later idle unload after a failed one", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    daemon.refuseUnload = { status: 500, code: "internal_error", message: "The engine did not stop." };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    expect(await screen.findByText("The engine did not stop.")).toBeInTheDocument();
    // The daemon ends the model by itself, later on.
    daemon.refuseUnload = null;
    daemon.instances = [fakeInstance({ state: "stopped", failure: null })];
    daemon.publish(TopicFleetInstance, daemon.instances[0]);
    expect(await screen.findByText("Nothing is loaded.")).toBeInTheDocument();
    expect(screen.getByText("Nothing is loaded.")).not.toHaveFocus();
  });

  test("does not move the focus when another instance takes the card before a later idle unload", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    daemon.unloadTo = "stopping";
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    const next = fakeInstance({ id: "i-next0002", model_name: "Demo Chat 2B", state: "ready" });
    daemon.instances = [next];
    daemon.publish(TopicFleetInstance, next);
    expect(await screen.findByRole("heading", { level: 3, name: "Demo Chat 2B" })).toBeInTheDocument();
    daemon.instances = [fakeInstance({ id: "i-next0002", state: "stopped", failure: null })];
    daemon.publish(TopicFleetInstance, daemon.instances[0]);
    expect(await screen.findByText("Nothing is loaded.")).toBeInTheDocument();
    expect(screen.getByText("Nothing is loaded.")).not.toHaveFocus();
  });

  test("shows the card inside its frame, with the actions in order: Open Chat, Unload, Load another model", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready" })];
    await renderCard(daemon);
    const region = await screen.findByRole("region", { name: "Now serving" });
    // The part sits in the surface of the card, not on the page.
    expect(region.parentElement?.className).toMatch(/card/);
    const chat = await screen.findByRole("button", { name: "Open Chat" });
    const unload = screen.getByRole("button", { name: "Unload" });
    const more = screen.getByRole("link", { name: "Load another model" });
    expect(chat.parentElement).toBe(unload.parentElement);
    expect(unload.parentElement).toContainElement(more);
    expect(chat.compareDocumentPosition(unload) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(unload.compareDocumentPosition(more) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

});
