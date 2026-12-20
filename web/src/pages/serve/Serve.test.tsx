import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PLAIN_SPEECH_KEY, PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeInstance } from "../../test/fakeDaemon";
import { Serve } from "./Serve";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  window.localStorage.clear();
});

async function renderServe(daemon = new FakeDaemon()) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/serve" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Serve />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/** Clicks Load on the demo model. */
async function startLoad(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: "Load Demo Chat 1B" }));
}

describe("Serve", () => {
  test("lists the models that can be served", async () => {
    await renderServe();
    const table = await screen.findByRole("table", { name: "Models that this Spork can serve" });
    const row = within(table).getByRole("row", { name: /Demo Chat 1B/ });
    expect(row).toHaveTextContent("Demo");
    expect(row).toHaveTextContent("700 MB");
    expect(row).toHaveTextContent("8,192 tokens");
    expect(screen.getByRole("button", { name: "Load Demo Chat 1B" })).toBeInTheDocument();
    const running = screen.getByRole("region", { name: "Running model" });
    expect(within(running).getByText("Nothing is loaded.")).toBeInTheDocument();
  });

  test("loads a model and shows each state without a reload", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "demo-chat" }]));
    expect(await screen.findByText("Starting")).toBeInTheDocument();

    daemon.updateInstance("i-test0001", { state: "loading", progress: 0.4 });
    expect(await screen.findByText("40%")).toBeInTheDocument();

    daemon.updateInstance("i-test0001", {
      state: "ready",
      progress: 1,
      ready_at: "2026-01-01T00:00:03Z",
      load_seconds: 3.2,
    });
    expect(await screen.findByText("Ready")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Order up");
    expect(screen.getByRole("link", { name: "Open Chat" })).toHaveAttribute("href", "/chat");
    expect(await screen.findByText(/fake engine: listening/)).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Engine log" })).toBeInTheDocument();
  });

  test("shows the literal twin of the ready notice with plain speech", async () => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    daemon.updateInstance("i-test0001", { state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 });
    expect(await screen.findByRole("status")).toHaveTextContent("Model is ready");
  });

  test("unloads, and the focus stays on the page", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [
      fakeInstance({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 }),
    ];
    const user = userEvent.setup();
    await renderServe(daemon);
    const button = await screen.findByRole("button", { name: "Unload" });
    for (let i = 0; i < 30 && document.activeElement !== button; i++) {
      await user.tab();
    }
    expect(document.activeElement).toBe(button);
    await user.keyboard("{Enter}");

    // The busy button keeps its name and adds the word "Working" for a screen reader.
    await waitFor(() => expect(button).toHaveAttribute("aria-busy", "true"));
    expect(await screen.findByText("Unloading")).toBeInTheDocument();

    daemon.updateInstance("i-test0001", { state: "stopped" });
    expect(await screen.findByText("Nothing is loaded.")).toBeInTheDocument();
    const focused = document.activeElement;
    expect(focused).not.toBe(document.body);
    expect(focused).toHaveAttribute("tabindex", "-1");
    expect(focused).toContainElement(screen.getByText("Nothing is loaded."));
  });

  test("says that another model runs when a load is refused as busy", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", id: "i-other" })];
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("Another model is running.")).toBeInTheDocument();
    expect(within(alert).getByText("Spork serves one model at a time. Unload the running model to load another.")).toBeInTheDocument();

    await user.click(within(alert).getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("shows a failed load with its message and the log tail", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    daemon.updateInstance("i-test0001", {
      state: "failed",
      failure: {
        class: "out_of_memory",
        code: "load_failed",
        message: "The engine ran out of memory while it read the model.",
        log_tail: ["line one", "line two"],
      },
    });
    expect(await screen.findByText("Failed")).toBeInTheDocument();
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("The model did not load.")).toBeInTheDocument();
    expect(within(alert).getByText("The engine ran out of memory while it read the model.")).toBeInTheDocument();
    const log = document.querySelector("pre");
    expect(log?.textContent).toBe("line one\nline two");
  });

  test("shows the daemon's message when a load is refused", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseStart = { status: 422, code: "launch_refused", message: "The engine refused a launch setting." };
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("The model did not load.")).toBeInTheDocument();
    expect(within(alert).getByText("The engine refused a launch setting.")).toBeInTheDocument();
  });

  test("loads with the values of the panel and saves nothing", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await user.click(await screen.findByRole("button", { name: "Load Demo Chat 1B with settings" }));
    const dialog = await screen.findByRole("dialog", { name: "Launch settings for Demo Chat 1B" });
    const context = within(dialog).getByRole("textbox", { name: "Context" });
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(within(dialog).getByRole("button", { name: "Load" }));

    await waitFor(() => expect(daemon.starts).toEqual([{ model: "demo-chat", options: { context: 4096 } }]));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(daemon.settingsSaves).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Load Demo Chat 1B with settings" }));
    expect(await screen.findByRole("textbox", { name: "Context" })).toHaveValue("");
  });

  test("saves the settings of a model, and the next panel shows them", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await user.click(await screen.findByRole("button", { name: "Load Demo Chat 1B with settings" }));
    const dialog = await screen.findByRole("dialog", { name: "Launch settings for Demo Chat 1B" });
    const context = within(dialog).getByRole("textbox", { name: "Context" });
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(within(dialog).getByRole("button", { name: "Save as the settings of this model" }));
    await waitFor(() => expect(daemon.settingsSaves).toEqual([{ model: "demo-chat", options: { context: 4096 } }]));
    expect(daemon.starts).toEqual([]);

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "Load Demo Chat 1B with settings" }));
    expect(await screen.findByRole("textbox", { name: "Context" })).toHaveValue("4096");
  });

  test("shows a refused value beside its field", async () => {
    const message = 'option "context" must be at least 256 tokens';
    const daemon = new FakeDaemon();
    daemon.refuseStart = {
      status: 400,
      code: "option_value_invalid",
      message: "The engine cannot start with these launch settings.",
      detail: { key: "context", problems: [{ code: "option_value_invalid", key: "context", message }] },
    };
    const user = userEvent.setup();
    await renderServe(daemon);
    await user.click(await screen.findByRole("button", { name: "Load Demo Chat 1B with settings" }));
    const dialog = await screen.findByRole("dialog", { name: "Launch settings for Demo Chat 1B" });
    await user.click(within(dialog).getByRole("button", { name: "Load" }));
    expect(await within(dialog).findByText(message)).toBeInTheDocument();
    expect(within(dialog).getByRole("textbox", { name: "Context" })).toHaveAttribute("aria-invalid", "true");
  });

  test("shows what the running engine was started with", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [
      fakeInstance({
        state: "ready",
        progress: 1,
        ready_at: "2026-01-01T00:00:03Z",
        load_seconds: 3,
        settings: { context: 4096 },
        command_line: "fake-engine --context 4096",
      }),
    ];
    await renderServe(daemon);
    const running = await screen.findByRole("region", { name: "Running model" });
    expect(await within(running).findByText("Launch settings")).toBeInTheDocument();
    expect(within(running).getByText("context")).toBeInTheDocument();
  });

  test("says so when this Spork has no fleet", async () => {
    const daemon = new FakeDaemon();
    daemon.fleet = "off";
    await renderServe(daemon);
    expect(await screen.findByText("Serving is not available")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  test("says so when no model can be served", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [];
    await renderServe(daemon);
    expect(await screen.findByText("No model can be served yet.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");
  });

  test("says what Spork unloaded by itself and why", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [
      fakeInstance({
        state: "stopped",
        stop_reason: "idle",
        ready_at: "2026-01-01T00:00:03Z",
        stopped_at: "2026-01-01T01:00:00Z",
      }),
    ];
    await renderServe(daemon);
    const running = await screen.findByRole("region", { name: "Running model" });
    expect(
      await within(running).findByText(/Spork unloaded Demo Chat 1B at .+ because no request reached it for the idle time\./),
    ).toBeInTheDocument();
    expect(within(running).getByText("Nothing is loaded.")).toBeInTheDocument();
    expect(await within(running).findByLabelText("Unload when idle")).toBeInTheDocument();
  });

  test("says which model Spork loaded again after a failed load on demand", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-test0003", state: "ready", start_reason: "swap_failed",
        started_at: "2026-01-01T01:00:01Z", ready_at: "2026-01-01T01:00:03Z",
      }),
      fakeInstance({
        id: "i-test0002", model: "demo-other", model_name: "Other Demo 3B", state: "failed",
        start_reason: "on_demand", stopped_at: "2026-01-01T01:00:00Z",
        failure: { class: "refused_setting", code: "engine_exited", message: "The engine process ended before the model was ready, with the exit code 78.", log_tail: [] },
      }),
    ];
    await renderServe(daemon);
    const running = await screen.findByRole("region", { name: "Running model" });
    expect(
      await within(running).findByText(/Spork loaded Demo Chat 1B again at .+, because the load of Other Demo 3B on demand failed\./),
    ).toBeInTheDocument();
  });
});
