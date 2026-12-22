import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import type { FailureAdvice } from "../../api/types.gen";
import { ModelKindDraft, ModelKindOther } from "../../api/types.gen";
import { SESSION_KEY } from "../../api/session";
import { ApiProvider } from "../../api/provider";
import { PLAIN_SPEECH_KEY, PrefsProvider } from "../../app/prefs";
import { signedInApi, testApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeInstance, fakeModel } from "../../test/fakeDaemon";
import { FIT_DEBOUNCE_MS, FIT_SETTLING_MS } from "./fit";
import { settleUntil } from "../../test/sessionEnv";
import logStyles from "../models/EngineLog.module.css";
import { Serve } from "./Serve";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  window.localStorage.clear();
});

type FetchOf = (input: string, init: RequestInit) => Promise<Response>;

/** A fetch of the test that holds each request that matches until release is called. */
function holding(daemon: FakeDaemon, match: (input: string, init: RequestInit) => boolean) {
  let release: () => void = () => undefined;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const fetch: FetchOf = async (input, init) => {
    if (match(input, init)) {
      await gate;
    }
    return daemon.fetch(input, init);
  };
  return { fetch, release };
}

/** Starts and signs in an API whose requests go through the given fetch. */
async function signedInWith(daemon: FakeDaemon, fetch: FetchOf): Promise<TestApi> {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon, { fetch });
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  return made;
}

async function renderServe(daemon = new FakeDaemon(), fetch?: FetchOf) {
  current = fetch === undefined ? await signedInApi(daemon) : await signedInWith(daemon, fetch);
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

type User = ReturnType<typeof userEvent.setup>;

/** Opens Advanced settings in a row, where the launch settings are, when it is closed. */
async function openAdvanced(user: User, scope: HTMLElement): Promise<void> {
  const button = await within(scope).findByRole("button", { name: /^Advanced settings/ });
  if (button.getAttribute("aria-expanded") === "false") {
    await user.click(button);
  }
}

/** Opens the row of the model. The form is there when the settings are read, so the click never hits a bare Load. */
async function openRow(user: User, name = /^Demo Chat 1B/) {
  await user.click(await screen.findByRole("button", { name }));
  await openAdvanced(user, await screen.findByRole("region", { name }));
  return screen.findByRole("textbox", { name: "Context length" });
}

/** Opens the demo row and selects its Load. */
async function startLoad(user: User) {
  await openRow(user);
  await user.click(screen.getByRole("button", { name: "Load" }));
}

const otherModel = { ...fakeModel, id: "demo-other", name: "Other Demo 3B", demo: false };

/** A GGUF file of a type that Spork does not know. Invented values. */
const unknownFile = {
  ...fakeModel, id: "gguf-invented-stats-9e8d7c6b", name: "invented-stats.gguf", engine: "", demo: false,
  path: "/models/main/invented-stats.gguf", kind: ModelKindOther, general_type: "seasoning",
};

/** A draft model for speculative decoding. Invented values. */
const draftModel = {
  ...fakeModel, id: "gguf-kestrel-draft-0b5-2b3c4d5e", name: "Kestrel Draft 0.5B", demo: false,
  path: "/models/main/kestrel-draft-0.5b.gguf", kind: ModelKindDraft,
};

/** Reports whether a load request of the page is waiting: the Load of a row is busy. */
function loadIsBusy(name = /^Demo Chat 1B/): boolean {
  return rowRegion(name).querySelector('button[aria-busy="true"]') !== null;
}

/** Makes the page read the models again, as a refetch does. */
async function refetchModels() {
  await current?.api.queries.invalidateQueries();
}

/** The region of the running model. */
function running() {
  return screen.getByRole("region", { name: "Running model" });
}

/** The region of the open row of a model. */
function rowRegion(name = /^Demo Chat 1B/) {
  return screen.getByRole("region", { name });
}

describe("Serve", () => {
  test("leaves draft models out of the list and says how many there are", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [draftModel, fakeModel];
    await renderServe(daemon);
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    const models = screen.getByRole("region", { name: "Models to serve" });
    expect(within(models).queryByRole("button", { name: /Kestrel/ })).not.toBeInTheDocument();
    expect(within(models).getAllByRole("button")).toEqual([row]);
    expect(
      within(models).getByText(/Draft models not listed here, because they do not load alone: 1/),
    ).toBeInTheDocument();
    expect(within(models).getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");
  });

  test("leaves a file of an unknown type out of the list and does not count it as a draft", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [unknownFile, fakeModel];
    await renderServe(daemon);
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    const models = screen.getByRole("region", { name: "Models to serve" });
    expect(within(models).queryByRole("button", { name: /invented-stats/ })).not.toBeInTheDocument();
    expect(within(models).getAllByRole("button")).toEqual([row]);
    expect(within(models).queryByText(/Draft models not listed here/)).not.toBeInTheDocument();
  });

  test("a library of only files of an unknown type shows the empty state, not the draft text", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [unknownFile];
    await renderServe(daemon);
    const models = await screen.findByRole("region", { name: "Models to serve" });
    expect(await within(models).findByText("No model to load yet.")).toBeInTheDocument();
    expect(within(models).queryByText(/Spork found only draft models/)).not.toBeInTheDocument();
    expect(within(models).queryByRole("button")).not.toBeInTheDocument();
  });

  test("a library of only draft models says so and links to Models", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [draftModel];
    await renderServe(daemon);
    const models = await screen.findByRole("region", { name: "Models to serve" });
    expect(await within(models).findByText("No model to load yet.")).toBeInTheDocument();
    expect(
      within(models).getByText(
        "Spork found only draft models. A draft model runs only beside another model, so it does not load alone.",
      ),
    ).toBeInTheDocument();
    expect(within(models).getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");
    expect(within(models).queryByRole("button")).not.toBeInTheDocument();
  });

  test("lists the models that can be served", async () => {
    await renderServe();
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    expect(row).toHaveAttribute("aria-expanded", "false");
    expect(row).toHaveTextContent("Demo");
    expect(row).toHaveTextContent(/700\s*MB/);
    expect(row).toHaveTextContent("8,192 tokens");
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    const models = screen.getByRole("region", { name: "Models to serve" });
    expect(within(models).getAllByRole("button")).toEqual([row]);
    const runningRegion = screen.getByRole("region", { name: "Running model" });
    expect(within(runningRegion).getByText("Nothing is loaded.")).toBeInTheDocument();
  });

  test("loads a model and shows each state without a reload", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "demo-chat" }]));
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    await waitFor(() => expect(row).toHaveAttribute("aria-expanded", "false"));
    await waitFor(() => expect(row).toHaveFocus());
    expect(await within(running()).findByText("Starting")).toBeInTheDocument();

    daemon.updateInstance("i-test0001", { state: "loading", progress: 0.4 });
    expect(await screen.findByText("40%")).toBeInTheDocument();

    daemon.updateInstance("i-test0001", {
      state: "ready",
      progress: 1,
      ready_at: "2026-01-01T00:00:03Z",
      load_seconds: 3.2,
    });
    expect(await within(running()).findByText("Ready")).toBeInTheDocument();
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
    const button = await within(running()).findByRole("button", { name: "Unload" });
    for (let i = 0; i < 30 && document.activeElement !== button; i++) {
      await user.tab();
    }
    expect(document.activeElement).toBe(button);
    await user.keyboard("{Enter}");

    // The busy button keeps its name and adds the word "Working" for a screen reader.
    await waitFor(() => expect(button).toHaveAttribute("aria-busy", "true"));
    expect(await within(running()).findByText("Unloading")).toBeInTheDocument();

    daemon.updateInstance("i-test0001", { state: "stopped" });
    expect(await within(running()).findByText("Nothing is loaded.")).toBeInTheDocument();
    const focused = document.activeElement;
    expect(focused).not.toBe(document.body);
    expect(focused).toHaveAttribute("tabindex", "-1");
    expect(focused).toContainElement(within(running()).getByText("Nothing is loaded."));
  });

  test("shows a busy refusal inside the open row", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", id: "i-other", model: "other-model" })];
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    const alert = await within(rowRegion()).findByRole("alert");
    expect(within(alert).getByText("Another model is running.")).toBeInTheDocument();
    expect(
      within(alert).getByText("Spork serves one model at a time. Unload the running model to load another."),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Demo Chat 1B/ })).toHaveAttribute("aria-expanded", "true");
    expect(within(alert).queryByRole("button", { name: "Dismiss" })).not.toBeInTheDocument();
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
        advice: null,
      },
    });
    expect(await within(running()).findByText("Failed")).toBeInTheDocument();
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("The model did not load.")).toBeInTheDocument();
    expect(within(alert).getByText(/Spork cannot tell why the load failed/)).toBeInTheDocument();
    expect(screen.getByText("The engine ran out of memory while it read the model.")).not.toBeVisible();
    const log = document.querySelector("pre");
    expect(log?.textContent).toBe("line one\nline two");
  });

  test("shows the daemon's message when a load is refused", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseStart = { status: 422, code: "launch_refused", message: "The engine refused a launch setting." };
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    const alert = await within(rowRegion()).findByRole("alert");
    expect(within(alert).getByText("The model did not load.")).toBeInTheDocument();
    expect(within(alert).getByText("The engine refused a launch setting.")).toBeInTheDocument();
  });

  test("a changed field is sent with the load, and the row closes", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    const context = await openRow(user);
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(screen.getByRole("button", { name: "Load" }));

    await waitFor(() => expect(daemon.starts).toEqual([{ model: "demo-chat", options: { context: 4096 } }]));
    expect(daemon.settingsSaves).toEqual([]);
    await waitFor(() => expect(screen.getByRole("button", { name: /^Demo Chat 1B/ })).toHaveAttribute("aria-expanded", "false"));
    expect(await openRow(user)).toHaveValue("");
  });

  test("saves the settings inside the row, and the row shows them when it opens again", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    const context = await openRow(user);
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(screen.getByRole("button", { name: "Save for this model" }));
    await waitFor(() => expect(daemon.settingsSaves).toEqual([{ model: "demo-chat", options: { context: 4096 } }]));
    expect(daemon.starts).toEqual([]);

    await user.click(screen.getByRole("button", { name: /^Demo Chat 1B/ }));
    await waitFor(() => expect(screen.getByRole("button", { name: /^Demo Chat 1B/ })).toHaveAttribute("aria-expanded", "false"));
    expect(await openRow(user)).toHaveValue("4096");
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
    await startLoad(user);
    const region = rowRegion();
    expect(await within(region).findByText(message)).toBeInTheDocument();
    expect(within(region).getByRole("textbox", { name: "Context length" })).toHaveAttribute("aria-invalid", "true");
  });

  test("one row is open at a time, and a row that closes drops its edits", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel, { ...fakeModel, id: "demo-other", name: "Other Demo 3B", demo: false }];
    const user = userEvent.setup();
    await renderServe(daemon);
    const context = await openRow(user);
    await user.type(context, "2048");
    await openRow(user, /^Other Demo 3B/);
    expect(screen.getByRole("button", { name: /^Demo Chat 1B/ })).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByRole("button", { name: /^Other Demo 3B/ })).toHaveAttribute("aria-expanded", "true");

    expect(await openRow(user)).toHaveValue("");
  });

  test("a model loads from Serve with one press and no visible settings", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await user.click(await screen.findByRole("button", { name: /^Demo Chat 1B/ }));
    const region = rowRegion();
    expect(await within(region).findByRole("button", { name: "Load" })).toBeVisible();
    expect(await within(region).findByRole("button", { name: /^Advanced settings/ })).toHaveAttribute("aria-expanded", "false");
    expect(within(region).queryByRole("textbox")).not.toBeInTheDocument();
    await user.click(within(region).getByRole("button", { name: "Load" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "demo-chat" }]));
  });

  test("Advanced settings starts closed each time a row opens", async () => {
    const user = userEvent.setup();
    await renderServe();
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    await openRow(user);
    await user.click(row);
    await waitFor(() => expect(row).toHaveAttribute("aria-expanded", "false"));
    await user.click(row);
    const region = rowRegion();
    expect(await within(region).findByRole("button", { name: /^Advanced settings/ })).toHaveAttribute("aria-expanded", "false");
  });

  test("the unload rules sit in a closed disclosure, also with nothing loaded", async () => {
    const user = userEvent.setup();
    await renderServe();
    const rules = await screen.findByRole("button", { name: "When Spork unloads a model" });
    expect(rules).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("combobox", { name: "Unload when idle" })).not.toBeInTheDocument();
    await user.click(rules);
    expect(await screen.findByRole("combobox", { name: "Unload when idle" })).toBeVisible();
  });

  test("a Load pressed with Advanced settings closed opens it when the daemon refuses a field", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseStart = {
      status: 400,
      code: "option_value_invalid",
      message: "The engine cannot start with these launch settings.",
      detail: { key: "context", problems: [{ code: "option_value_invalid", key: "context", message: "Too small for this engine." }] },
    };
    const user = userEvent.setup();
    await renderServe(daemon);
    await user.click(await screen.findByRole("button", { name: /^Demo Chat 1B/ }));
    const region = rowRegion();
    const advanced = await within(region).findByRole("button", { name: /^Advanced settings/ });
    expect(advanced).toHaveAttribute("aria-expanded", "false");
    await user.click(within(region).getByRole("button", { name: "Load" }));
    await waitFor(() => expect(advanced).toHaveAttribute("aria-expanded", "true"));
    expect(advanced).toHaveTextContent("1 to fix");
    expect(within(region).getByRole("textbox", { name: "Context length" })).toHaveAttribute("aria-invalid", "true");
  });

  test("unload rules that cannot be read count one problem and open their section", async () => {
    const daemon = new FakeDaemon();
    await renderServe(daemon, async (input, init) => {
      if (input.endsWith("/fleet/policy") && (init.method ?? "GET") === "GET") {
        return new Response(JSON.stringify({ code: "internal", message: "The rules could not be read." }), {
          status: 500,
          headers: { "content-type": "application/json" },
        });
      }
      return daemon.fetch(input, init);
    });
    const rules = await screen.findByRole("button", { name: /^When Spork unloads a model/ }, { timeout: 10_000 });
    await waitFor(() => expect(rules).toHaveTextContent("1 to fix"), { timeout: 10_000 });
    expect(rules).toHaveAttribute("aria-expanded", "true");
    expect(await screen.findByText("The unload rules could not be read.")).toBeVisible();
  }, 20_000);

  test("the title of the unload rules shows once, with the section open", async () => {
    const user = userEvent.setup();
    await renderServe();
    await user.click(await screen.findByRole("button", { name: "When Spork unloads a model" }));
    expect(await screen.findByRole("combobox", { name: "Unload when idle" })).toBeVisible();
    const occurrences = (document.body.textContent ?? "").split("When Spork unloads a model").length - 1;
    expect(occurrences).toBe(1);
  });

  test("the running model is the first row and shows its state", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel, { ...fakeModel, id: "demo-other", name: "Other Demo 3B", demo: false }];
    daemon.instances = [
      fakeInstance({ id: "i-other", model: "demo-other", model_name: "Other Demo 3B", state: "ready", ready_at: "2026-01-01T00:00:03Z" }),
    ];
    await renderServe(daemon);
    const list = await screen.findByRole("list", { name: "Models that this Spork can serve" });
    const first = within(list).getAllByRole("button")[0];
    expect(first).toHaveAccessibleName(/^Other Demo 3B/);
    expect(first).toHaveTextContent("Ready");
  });

  test("Escape on the row button closes the row", async () => {
    const user = userEvent.setup();
    await renderServe();
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    await user.click(row);
    await screen.findByRole("button", { name: /^Advanced settings/ });
    expect(row).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(row).toHaveAttribute("aria-expanded", "false");
    expect(row).toHaveFocus();
  });

  test("Escape in a field leaves the row open", async () => {
    const user = userEvent.setup();
    await renderServe();
    const context = await openRow(user);
    await user.click(context);
    await user.type(context, "512");
    await user.keyboard("{Escape}");
    expect(screen.getByRole("button", { name: /^Demo Chat 1B/ })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveValue("512");
  });

  test("a load that ends leaves another open row open", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel, otherModel];
    const hold = holding(daemon, (input, init) => init.method === "POST" && input.endsWith("/fleet/instances"));
    const user = userEvent.setup();
    await renderServe(daemon, hold.fetch);
    await startLoad(user);
    await waitFor(() => expect(loadIsBusy()).toBe(true));

    const context = await openRow(user, /^Other Demo 3B/);
    await user.type(context, "2048");
    hold.release();
    expect(await within(running()).findByText("Starting")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^Other Demo 3B/ })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveValue("2048");
  });

  test("while a model loads, Load in another row is disabled and says why", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel, otherModel];
    const hold = holding(daemon, (input, init) => init.method === "POST" && input.endsWith("/fleet/instances"));
    const user = userEvent.setup();
    await renderServe(daemon, hold.fetch);
    await startLoad(user);
    await waitFor(() => expect(loadIsBusy()).toBe(true));

    await openRow(user, /^Other Demo 3B/);
    const other = rowRegion(/^Other Demo 3B/);
    expect(within(other).getByRole("button", { name: "Load" })).toBeDisabled();
    expect(
      within(other).getByText("Spork serves one model at a time. Unload the running model to load another."),
    ).toBeInTheDocument();
    hold.release();
    expect(await within(running()).findByText("Starting")).toBeInTheDocument();
  });

  test("Load keeps the focus when the settings arrive", async () => {
    const daemon = new FakeDaemon();
    const hold = holding(daemon, (input, init) => (init.method ?? "GET") === "GET" && /\/models\/[^/]+\/settings$/.test(input));
    const user = userEvent.setup();
    await renderServe(daemon, hold.fetch);
    await user.click(await screen.findByRole("button", { name: /^Demo Chat 1B/ }));
    await user.tab();
    const bare = within(rowRegion()).getByRole("button", { name: "Load" });
    expect(bare).toHaveFocus();

    hold.release();
    expect(await screen.findByRole("button", { name: /^Advanced settings/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Load" })).toHaveFocus();
  });

  test("the open row closes when its model leaves the list", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel, otherModel];
    const user = userEvent.setup();
    await renderServe(daemon);
    await openRow(user);

    daemon.models = [otherModel];
    await refetchModels();
    await waitFor(() => expect(screen.queryByRole("button", { name: /^Demo Chat 1B/ })).not.toBeInTheDocument());

    daemon.models = [fakeModel, otherModel];
    await refetchModels();
    expect(await screen.findByRole("button", { name: /^Demo Chat 1B/ })).toHaveAttribute("aria-expanded", "false");
  });

  test("a load sends options only after a change", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "demo-chat" }]));
    daemon.updateInstance("i-test0001", { state: "stopped" });
    await waitFor(() => expect(screen.getByRole("button", { name: /^Demo Chat 1B/ })).toHaveTextContent("Demo"));

    await openRow(user);
    await user.click(screen.getByLabelText("Warm start"));
    await user.click(screen.getByRole("button", { name: "Load" }));
    await waitFor(() =>
      expect(daemon.starts).toEqual([{ model: "demo-chat" }, { model: "demo-chat", options: { "warm-start": true } }]),
    );
  });

  test("says so when this Spork has no fleet", async () => {
    const daemon = new FakeDaemon();
    daemon.fleet = "off";
    await renderServe(daemon);
    expect(await screen.findByText("Serving is not available")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Demo Chat 1B/ })).not.toBeInTheDocument();
  });

  test("with no engine, the empty list points to Engines", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [];
    daemon.engines = [];
    await renderServe(daemon);
    expect(await screen.findByText("No model to load yet.")).toBeInTheDocument();
    expect(screen.getByText("Spork needs an engine first. Basalt is the recommended engine.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/engines");
  });

  test("with an engine and no model, the empty list points to Discover", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [];
    await renderServe(daemon);
    expect(await screen.findByText("No model to load yet.")).toBeInTheDocument();
    expect(screen.getByText("Download a model, or add a folder that already holds models.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Find a model" })).toHaveAttribute("href", "/discover");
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
    const runningRegion = await screen.findByRole("region", { name: "Running model" });
    expect(await within(runningRegion).findByText("Launch settings")).toBeInTheDocument();
    expect(within(runningRegion).getByText("context")).toBeInTheDocument();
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
    const runningRegion = await screen.findByRole("region", { name: "Running model" });
    expect(
      await within(runningRegion).findByText(/Spork unloaded Demo Chat 1B at .+ because no request reached it for the idle time\./),
    ).toBeInTheDocument();
    expect(within(runningRegion).getByText("Nothing is loaded.")).toBeInTheDocument();
    expect(await within(runningRegion).findByLabelText("Unload when idle")).toBeInTheDocument();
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
        failure: { class: "refused_setting", code: "engine_exited", message: "The engine process ended before the model was ready, with the exit code 78.", log_tail: [], advice: null },
      }),
    ];
    await renderServe(daemon);
    const runningRegion = await screen.findByRole("region", { name: "Running model" });
    expect(
      await within(runningRegion).findByText(/Spork loaded Demo Chat 1B again at .+, because the load of Other Demo 3B on demand failed\./),
    ).toBeInTheDocument();
  });

  /** The advice of a failed load, as the daemon sends it. */
  const refusedAdvice = {
    code: "setting_refused",
    certain: true,
    cause: "The engine refused the launch setting context.",
    next_step: "Open the launch settings and load again.",
    action: "launch_settings",
    field_note: "FN-37",
    setting: "context",
    harmless_lines: [],
  };

  test("launch settings action opens the settings of the model", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    daemon.updateInstance("i-test0001", {
      state: "failed",
      failure: { class: "refused_setting", code: "engine_exited", message: "The engine stopped.", log_tail: [], advice: refusedAdvice },
    });
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("The engine refused the launch setting context.")).toBeInTheDocument();
    await user.click(within(alert).getByRole("button", { name: "Open launch settings" }));
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    expect(row).toHaveAttribute("aria-expanded", "true");
    await waitFor(() => expect(rowRegion().contains(document.activeElement)).toBe(true));
  });

  test("load again starts the same model", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    daemon.updateInstance("i-test0001", {
      state: "failed",
      failure: {
        class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [],
        advice: { ...refusedAdvice, code: "port_in_use", action: "load_again", setting: "", cause: "Another program took the port.", next_step: "Load the model again." },
      },
    });
    const alert = await screen.findByRole("alert");
    await user.click(within(alert).getByRole("button", { name: "Load again" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(2));
  });

  test("a refusal with advice shows its next step", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseStart = {
      status: 422, code: "launch_refused", message: "The engine refused a launch setting.",
      detail: { advice: refusedAdvice },
    };
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    const alert = await within(rowRegion()).findByRole("alert");
    expect(
      within(alert).getByText("The engine refused the launch setting context. Next step: Open the launch settings and load again."),
    ).toBeInTheDocument();
    expect(within(alert).queryByText("The engine refused a launch setting.")).not.toBeInTheDocument();
  });

  test("a malformed detail.advice gives today's refusal message", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseStart = {
      status: 422, code: "launch_refused", message: "The engine refused a launch setting.",
      detail: { advice: { code: 7 } },
    };
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    const alert = await within(rowRegion()).findByRole("alert");
    expect(within(alert).getByText("The engine refused a launch setting.")).toBeInTheDocument();
  });

  test("FailureAdvice dims harmless lines", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderServe(daemon);
    await startLoad(user);
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    daemon.updateInstance("i-test0001", {
      state: "failed",
      failure: {
        class: "out_of_memory", code: "load_failed", message: "The engine ran out of memory.",
        log_tail: ["expected start line", "cudamalloc failed"],
        advice: { ...refusedAdvice, code: "gpu_memory", action: "launch_settings", cause: "The model did not fit.", next_step: "Load a smaller variant.", harmless_lines: [0] },
      },
    });
    await screen.findByRole("alert");
    const dimmed = String(logStyles.dimmed);
    expect(screen.getByText("expected start line").className).toContain(dimmed);
    expect(screen.getByText("cudamalloc failed").className).not.toContain(dimmed);
    const note = screen.getByText("The dimmed lines are expected at the start of the engine. They are not the cause.");
    expect(note).toBeInTheDocument();
    expect(screen.getByLabelText("Engine log")).toHaveAttribute("aria-describedby", note.id);
  });
  /** A failed instance of the demo model, shown with the advice given. */
  function failedDemo(advice: FailureAdvice) {
    return fakeInstance({
      id: "i-test0009", state: "failed",
      failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice },
    });
  }

  const loadAgainAdvice = {
    ...refusedAdvice, code: "port_in_use", action: "load_again", setting: "",
    cause: "Another program took the port.", next_step: "Load the model again.",
  };

  test("a failed load whose model is not listed shows the cause and no action", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [otherModel];
    daemon.instances = [failedDemo(loadAgainAdvice)];
    await renderServe(daemon);
    const region = await screen.findByRole("region", { name: "Running model" });
    expect(await within(region).findByText("Another program took the port.")).toBeInTheDocument();
    expect(within(region).getByText("Load the model again.")).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Load again" })).not.toBeInTheDocument();

    daemon.models = [fakeModel, otherModel];
    await refetchModels();
    expect(await within(region).findByRole("button", { name: "Load again" })).toBeInTheDocument();
  });

  test("Open launch settings with the row already open keeps it open", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [
      failedDemo({ ...refusedAdvice, action: "launch_settings" }),
    ];
    const user = userEvent.setup();
    await renderServe(daemon);
    await user.click(await screen.findByRole("button", { name: /^Demo Chat 1B/ }));
    expect(await screen.findByRole("button", { name: /^Demo Chat 1B/ })).toHaveAttribute("aria-expanded", "true");
    await user.click(within(running()).getByRole("button", { name: "Open launch settings" }));
    expect(screen.getByRole("button", { name: /^Demo Chat 1B/ })).toHaveAttribute("aria-expanded", "true");
  });

  test("a failed load with no open row has one primary button, the action", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [failedDemo(loadAgainAdvice)];
    await renderServe(daemon);
    const action = await within(running()).findByRole("button", { name: "Load again" });
    const primary = document.querySelectorAll('button[data-variant="primary"]');
    expect(primary).toHaveLength(1);
    expect(primary[0]).toBe(action);
  });

  test("with a row open, the action is plain and the page keeps one primary button", async () => {
    const daemon = new FakeDaemon();
    daemon.instances = [failedDemo(loadAgainAdvice)];
    const user = userEvent.setup();
    await renderServe(daemon);
    await user.click(await screen.findByRole("button", { name: /^Demo Chat 1B/ }));
    const action = await within(running()).findByRole("button", { name: "Load again" });
    expect(action).toHaveAttribute("data-variant", "plain");
    const primary = document.querySelectorAll('button[data-variant="primary"]');
    expect(primary).toHaveLength(1);
    expect(primary[0]?.textContent).toBe("Load");
  });
});

// The fit routes of the tests. A handler answers a request, or returns null to let the fake daemon answer it.
type FitHandler = (input: string, init: RequestInit) => Response | null | Promise<Response | null>;

/** A fetch that answers the fit routes with the handler, and every other request with the same fake daemon. */
function withFit(daemon: FakeDaemon, handle: FitHandler): FetchOf {
  return async (input, init) => (await handle(input, init)) ?? daemon.fetch(input, init);
}

function json(value: unknown): Response {
  return new Response(JSON.stringify(value), { status: 200, headers: { "Content-Type": "application/json" } });
}

/** The list of labels: one entry for the demo model. */
function listOf(label: string | null, unavailable: string | null = null) {
  return { models: [{ model: "demo-chat", label, unavailable }], truncated: false, basis: null };
}

/** The verdict of the demo model with a label, one next step and the limit that binds. */
function verdictOf(label: string, next: string | null, limit: string | null = null) {
  return {
    model: "demo-chat",
    engine: "fake",
    basis: "current",
    verdict: { label, binding: limit, limits: [], streamed_bytes: 0, engine_plan: "none", reasons: [], largest_context: [] },
    unavailable: null,
    shown: { limit, reason: null, next_step: next, tokens: null, context_tokens: 8192 },
  };
}

/** The options that a verdict request sent, parsed. */
function sentOptions(init: RequestInit): Record<string, unknown> {
  const body = JSON.parse(typeof init.body === "string" ? init.body : "{}") as { options?: Record<string, unknown> };
  return body.options ?? {};
}

const isVerdictRequest = (input: string, init: RequestInit) =>
  init.method === "POST" && /\/models\/demo-chat\/fit$/.test(input);

const isListRequest = (input: string, init: RequestInit) =>
  (init.method ?? "GET") === "GET" && input.endsWith("/models/fit");

describe("Serve: the fit of a model before a load", () => {
  test("the list shows the label of a model", async () => {
    const daemon = new FakeDaemon();
    const fetch = withFit(daemon, (input, init) => (isListRequest(input, init) ? json(listOf("will_not_fit")) : null));
    await renderServe(daemon, fetch);
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    await waitFor(() => expect(row).toHaveTextContent("Will not fit"));
  });

  test("a daemon without the fit route shows no label and no error", async () => {
    await renderServe();
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    expect(row).not.toHaveTextContent(/Fits|Tight|Will not fit|Streams from disk/);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("a list that is unavailable for the model shows no label and no error", async () => {
    const daemon = new FakeDaemon();
    const fetch = withFit(daemon, (input, init) =>
      isListRequest(input, init) ? json(listOf(null, "machine_settling")) : null,
    );
    await renderServe(daemon, fetch);
    const row = await screen.findByRole("button", { name: /^Demo Chat 1B/ });
    expect(row).not.toHaveTextContent(/Fits|Tight|Will not fit|Streams from disk/);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("the open row asks for its verdict with the form's settings, and Load stays enabled", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const sent: Record<string, unknown>[] = [];
    const fetch = withFit(daemon, (input, init) => {
      if (isListRequest(input, init)) {
        return json(listOf("will_not_fit"));
      }
      if (isVerdictRequest(input, init)) {
        sent.push(sentOptions(init));
        return json(verdictOf("will_not_fit", "smaller_model", "gpu_memory"));
      }
      return null;
    });
    await renderServe(daemon, fetch);
    const box = await openRow(user);
    await screen.findByText(/Spork expects this load to fail/);
    expect(screen.getByRole("button", { name: "Load" })).toBeEnabled();
    expect(sent[0]).toEqual({});

    await user.clear(box);
    await user.type(box, "4096");
    await waitFor(() => expect(sent.at(-1)).toEqual({ context: 4096 }));
    expect(screen.getByRole("button", { name: "Load" })).toBeEnabled();
  });

  test("a late answer for older settings never replaces the answer for the newer settings", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      const daemon = new FakeDaemon();
      const sent: string[] = [];
      let releaseOld: () => void = () => undefined;
      const oldGate = new Promise<void>((resolve) => {
        releaseOld = resolve;
      });
      const fetch = withFit(daemon, async (input, init) => {
        if (isListRequest(input, init)) {
          return json(listOf("will_not_fit"));
        }
        if (isVerdictRequest(input, init)) {
          const options = sentOptions(init);
          sent.push(JSON.stringify(options));
          if (options.context === 2048) {
            // The older settings: the answer arrives only after the newer one has been shown.
            await oldGate;
            return json(verdictOf("will_not_fit", "smaller_model", "gpu_memory"));
          }
          if (options.context === 4096) {
            return json(verdictOf("tight", "shorter_context"));
          }
          return json(verdictOf("fits", null));
        }
        return null;
      });
      await renderServe(daemon, fetch);
      const box = await openRow(user);
      await screen.findByText("Fits this machine with these settings.");

      await user.clear(box);
      await user.type(box, "2048");
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      await waitFor(() => expect(sent).toContain('{"context":2048}'));
      // The request for these settings is on its way: the page shows that it checks, not the old verdict.
      expect(screen.getByText("Checking…")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: /^Demo Chat 1B/ })).not.toHaveTextContent("Will not fit");

      await user.clear(box);
      await user.type(box, "4096");
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      await screen.findByText("This load may fail.");

      releaseOld();
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      expect(screen.getByText("This load may fail.")).toBeInTheDocument();
      expect(screen.queryByText("This load needs more memory than the machine has.")).not.toBeInTheDocument();
      expect(screen.queryByText("Checking…")).not.toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  test("saving or clearing the settings asks for the verdict and the list again", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      const daemon = new FakeDaemon();
      // The answer for the form's unchanged settings follows nextLabel, so a new request shows a new answer.
      let nextLabel = "fits";
      let listReads = 0;
      const sent: string[] = [];
      const fetch = withFit(daemon, (input, init) => {
        if (isListRequest(input, init)) {
          listReads += 1;
          return json(listOf("fits"));
        }
        if (isVerdictRequest(input, init)) {
          const options = sentOptions(init);
          sent.push(JSON.stringify(options));
          if (options.context === 4096) {
            return json(verdictOf("will_not_fit", "smaller_model", "gpu_memory"));
          }
          return json(nextLabel === "fits" ? verdictOf("fits", null) : verdictOf("tight", "shorter_context"));
        }
        return null;
      });
      await renderServe(daemon, fetch);
      const box = await openRow(user);
      await screen.findByText("Fits this machine with these settings.");

      await user.clear(box);
      await user.type(box, "4096");
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      await screen.findByText("This load needs more memory than the machine has.");

      // Save: the form now holds the saved settings, so it sends {} again. Its verdict must be asked again.
      nextLabel = "tight";
      const readsBeforeSave = listReads;
      await user.click(screen.getByRole("button", { name: "Save for this model" }));
      await waitFor(() => expect(sent.filter((options) => options === "{}")).toHaveLength(2));
      await screen.findByText("This load may fail.");
      expect(listReads).toBeGreaterThan(readsBeforeSave);

      // Clear: the form is back at the defaults, so it sends {} again, and the new verdict is asked again.
      nextLabel = "fits";
      const readsBeforeClear = listReads;
      await user.click(await screen.findByRole("button", { name: "Clear saved settings" }));
      await waitFor(() => expect(sent.filter((options) => options === "{}")).toHaveLength(3));
      await screen.findByText("Fits this machine with these settings.");
      expect(listReads).toBeGreaterThan(readsBeforeClear);
    } finally {
      vi.useRealTimers();
    }
  });

  test("a verdict that keeps settling is asked for at most six times", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      const daemon = new FakeDaemon();
      let verdictReads = 0;
      const fetch = withFit(daemon, (input, init) => {
        if (isListRequest(input, init)) {
          return json(listOf("fits"));
        }
        if (isVerdictRequest(input, init)) {
          verdictReads += 1;
          return json({ model: "demo-chat", engine: "fake", basis: null, verdict: null, unavailable: "machine_settling", shown: null });
        }
        return null;
      });
      await renderServe(daemon, fetch);
      await openRow(user);
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      await waitFor(() => expect(verdictReads).toBe(1));
      // Each settling answer schedules the next ask, FIT_SETTLING_MS later, until the sixth answer.
      for (let step = 0; step < 10; step += 1) {
        await vi.advanceTimersByTimeAsync(FIT_SETTLING_MS);
      }
      expect(verdictReads).toBe(6);
      expect(screen.getByText("Spork has no fresh memory reading yet. Open this row again in a moment.")).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });
});
