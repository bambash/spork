import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { SESSION_KEY } from "../../api/session";
import { queryKeys } from "../../api/queries";
import { ApiProvider } from "../../api/provider";
import {
  FailureStopFailed,
  type FailureAdvice,
  ModelKindDraft,
  ModelKindOther,
  TopicPrepJob,
  TopicPrepJobFinished,
  type Model,
  type PrepJob,
} from "../../api/types.gen";
import { PLAIN_SPEECH_KEY, PrefsProvider } from "../../app/prefs";
import { signedInApi, testApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeDownload, fakeEngine, fakeInstance, fakeModel, fakeVitals } from "../../test/fakeDaemon";
import { TopicFleetInstance, type HubDownload, type Instance } from "../../api/types.gen";
import { translate } from "../../strings";
import { FIT_DEBOUNCE_MS, FIT_SETTLING_MS } from "../serve/fit";
import { settleUntil } from "../../test/sessionEnv";
import { Page } from "../../shell/Page";
import logStyles from "./EngineLog.module.css";
import { Models } from "./Models";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  window.localStorage.clear();
  window.history.replaceState(null, "", "/");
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

/** Renders the page. With the header, the page sits in its Page, so its PageActions show. */
async function renderModels(daemon = new FakeDaemon(), fetch?: FetchOf, withHeader = false) {
  current = fetch === undefined ? await signedInApi(daemon) : await signedInWith(daemon, fetch);
  const { hook, history } = memoryLocation({ path: "/models", record: true });
  const page = withHeader ? (
    <Page title="Models" strapline="Test">
      <Models />
    </Page>
  ) : (
    <Models />
  );
  const rendered = render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>{page}</ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return { ...rendered, history };
}

/** Starts and signs in an API whose requests go through the given fetch. */
async function signedInWith(daemon: FakeDaemon, fetch: FetchOf): Promise<TestApi> {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon, { fetch });
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  return made;
}

const GB = 1_073_741_824;

/** Two models with files, beside the demo model. Invented values. */
const tern: Model = {
  id: "gguf-tern-9b-0a1b2c3d", name: "Tern 9B", engine: "llamacpp", format: "gguf",
  size_bytes: 5 * GB, context_length: 32768, vision: false, demo: false, path: "/models/main/tern-9b.gguf",
};
const plover: Model = {
  id: "basalt-plover-3b-1a2b3c4d", name: "Plover 3B", engine: "basalt", format: "basalt_pack",
  size_bytes: 2 * GB, context_length: 0, vision: false, demo: false, path: "/models/more/plover-3b.basalt",
};

/** A draft model for speculative decoding in the main folder. Invented values. */
const kestrel: Model = {
  id: "gguf-kestrel-draft-0b5-2b3c4d5e", name: "Kestrel Draft 0.5B", engine: "llamacpp", format: "gguf",
  size_bytes: 3 * GB, context_length: 0, vision: false, demo: false,
  path: "/models/main/kestrel-draft-0.5b.gguf", kind: ModelKindDraft,
};

/** A GGUF file of a type that Spork does not know, in the main folder. Invented values. */
const unknownFile: Model = {
  id: "gguf-invented-stats-9e8d7c6b", name: "invented-stats.gguf", engine: "", format: "gguf",
  size_bytes: GB, context_length: 0, vision: false, demo: false,
  path: "/models/main/invented-stats.gguf", kind: ModelKindOther, general_type: "seasoning",
};

/** A library of the given size. Two in three models are GGUF files. Invented values. */
function manyModels(count: number): Model[] {
  return Array.from({ length: count }, (_, i) => {
    const n = String(i).padStart(3, "0");
    const gguf = i % 3 !== 0;
    return {
      id: `${gguf ? "gguf" : "basalt"}-sample-${n}-0a1b2c3d`,
      name: `Sample ${n}`,
      engine: gguf ? "llamacpp" : "basalt",
      format: gguf ? "gguf" : "basalt_pack",
      size_bytes: (i + 1) * 1_048_576,
      context_length: 4096,
      vision: false,
      demo: false,
      path: `/models/main/sample-${n}.${gguf ? "gguf" : "basalt"}`,
    };
  });
}

function libraryDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.models = [fakeModel, tern, plover];
  // The engines of the library: each one works, unless a test says otherwise.
  daemon.engines = [
    { ...fakeEngine, id: "llamacpp", name: "llamacpp" },
    { ...fakeEngine, id: "basalt", name: "basalt" },
  ];
  return daemon;
}

/** The demo library and six more models: nine, so the search has several rows to match. Invented values. */
function libraryOfNine(): FakeDaemon {
  const daemon = libraryDaemon();
  daemon.models = [...daemon.models, ...manyModels(6)];
  return daemon;
}


/** A fetch that answers the fit routes with the handler, and every other request with the same fake daemon. */
type FitHandler = (input: string, init: RequestInit) => Response | null | Promise<Response | null>;
function withFit(daemon: FakeDaemon, handle: FitHandler): FetchOf {
  return async (input, init) => (await handle(input, init)) ?? daemon.fetch(input, init);
}
function json(value: unknown): Response {
  return new Response(JSON.stringify(value), { status: 200, headers: { "Content-Type": "application/json" } });
}
/** The list of labels: one entry for the demo model. */
function listOf(label: string | null) {
  return { models: [{ model: "demo-chat", label, unavailable: null }], truncated: false, basis: null };
}
/** The verdict of the demo model with a label, one next step and the limit that binds. */
function verdictOf(label: string, next: string | null, limit: string | null = null) {
  return {
    model: "demo-chat", engine: "fake", basis: "current",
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
const isVerdictRequest = (input: string, init: RequestInit) => init.method === "POST" && /\/models\/demo-chat\/fit$/.test(input);
const isListRequest = (input: string, init: RequestInit) => (init.method ?? "GET") === "GET" && input.endsWith("/models/fit");

const LIST = "Models that Spork found on this machine";

type User = ReturnType<typeof userEvent.setup>;

/** The row of a model: the row whose name cell holds the name. The name is matched whole. */
async function rowOf(name: string): Promise<HTMLElement> {
  const span = await screen.findByText(name, { selector: "th span" });
  const row = span.closest("tr");
  if (row === null) {
    throw new Error(`no row for ${name}`);
  }
  return row;
}

/** Opens the settings panel of a model, and returns it once its settings are read. */
async function openPanel(user: User, name: string): Promise<HTMLElement> {
  await user.click(within(await rowOf(name)).getByRole("button", { name: `Load settings of ${name}` }));
  const panel = await screen.findByRole("region", { name });
  await within(panel).findByRole("button", { name: /^Advanced settings/ });
  return panel;
}

/** Opens Advanced settings in a panel, when it is closed. */
async function openAdvanced(user: User, scope: HTMLElement): Promise<void> {
  const button = await within(scope).findByRole("button", { name: /^Advanced settings/ });
  if (button.getAttribute("aria-expanded") === "false") {
    await user.click(button);
  }
}

/** Opens a closed section of the page by the start of its button name, when it is closed. */
async function openSection(user: User, name: string): Promise<void> {
  const button = await screen.findByRole("button", { name: new RegExp(`^${name}`) });
  if (button.getAttribute("aria-expanded") === "false") {
    await user.click(button);
  }
}

/** Reads the names of the rows of the table, in their order. */
async function rowNames(): Promise<string[]> {
  const table = await screen.findByRole("table", { name: LIST });
  return within(table)
    .getAllByRole("rowheader")
    .map((header) => header.querySelector("span")?.textContent ?? "");
}

/** A prep job of the given state. Invented values. */
function prepJob(state: string, id = "job-0001"): PrepJob {
  return {
    id, model_id: tern.id, source_title: tern.name, recipe_id: "", engine_version: "0.9.0",
    output_name: "tern-9b", output_path: "/models/main/tern-9b.basalt", state, phase: "convert",
    done_bytes: 0, total_bytes: 0, section: "", log_tail: [], warnings: [], code: "", message: "", detail: "",
    pack_bytes: 0, started_at: "2026-03-04T12:00:00Z", ended_at: "",
  } as PrepJob;
}

/** A fetch that answers the prep overview with the jobs that the test holds. The list may change. */
function withPrep(daemon: FakeDaemon, jobs: PrepJob[]): FetchOf {
  return async (input, init) => {
    if (/\/api\/v1\/prep$/.test(new URL(input, "http://localhost").pathname)) {
      const overview = { engine: { version: "0.9.0", converter: "ready" }, recipes: [], sources: [], jobs };
      return new Response(JSON.stringify(overview), { status: 200, headers: { "Content-Type": "application/json" } });
    }
    return daemon.fetch(input, init);
  };
}

/**
 * Records the ID of the element of each scrollIntoView call, until restore is called. jsdom has no
 * scrollIntoView, so the test gives one, and takes it away again.
 */
function recordScrolls(): (() => string[]) & { restore: () => void } {
  const ids: string[] = [];
  const element = Element.prototype as { scrollIntoView?: unknown };
  const original = element.scrollIntoView;
  element.scrollIntoView = function (this: Element) {
    ids.push(this.id);
  };
  return Object.assign(() => [...ids], {
    restore: () => {
      if (original === undefined) {
        delete element.scrollIntoView;
      } else {
        element.scrollIntoView = original;
      }
    },
  });
}

/** A fetch whose first read of the models fails, then answers as the daemon does. */
function failModelsRead(daemon: FakeDaemon): FetchOf {
  let failed = false;
  return async (input, init) => {
    const path = new URL(input, "http://localhost").pathname;
    if (!failed && path === "/api/v1/models" && (init.method ?? "GET") === "GET") {
      failed = true;
      const body = { error: { code: "internal", message: "The models could not be read.", detail: {} } };
      return new Response(JSON.stringify(body), { status: 500, headers: { "Content-Type": "application/json" } });
    }
    return daemon.fetch(input, init);
  };
}

/** A fetch whose first read of the model folders fails, then answers as the daemon does. */
function failFolderRead(daemon: FakeDaemon): FetchOf {
  let failed = false;
  return async (input, init) => {
    const path = new URL(input, "http://localhost").pathname;
    if (!failed && path === "/api/v1/settings/models" && (init.method ?? "GET") === "GET") {
      failed = true;
      const body = { error: { code: "internal", message: "The folders could not be read.", detail: {} } };
      return new Response(JSON.stringify(body), { status: 500, headers: { "Content-Type": "application/json" } });
    }
    return daemon.fetch(input, init);
  };
}

describe("Models", () => {
  test("lists every model as a row, with its state, fit, size and engine", async () => {
    await renderModels(libraryDaemon());
    const table = await screen.findByRole("table", { name: LIST });
    expect(within(table).getAllByRole("columnheader").map((head) => head.textContent)).toEqual([
      "Favorite", "Model", "State", "Fit", "Size", "Engine", "Action",
    ]);
    const row = await rowOf("Tern 9B");
    expect(within(row).getByRole("rowheader")).toHaveTextContent("GGUF");
    expect(row).toHaveTextContent("32,768 tokens");
    expect(row).toHaveTextContent("On disk");
    expect(row).toHaveTextContent("5 GB");
    expect(row).toHaveTextContent("llamacpp");
    expect(row).not.toHaveTextContent("/models/main/tern-9b.gguf");
    // The header row and the three models.
    expect(within(table).getAllByRole("row")).toHaveLength(4);
  });

  test("a row has one main button, a settings button and a menu, each named for its model", async () => {
    await renderModels(libraryDaemon());
    const row = await rowOf("Tern 9B");
    const names = within(row)
      .getAllByRole("button")
      .map((button) => button.getAttribute("aria-label") ?? button.textContent ?? "");
    expect(names).toEqual(["Favorite: Tern 9B", "Load Tern 9B", "Load settings of Tern 9B", "Actions for Tern 9B"]);
    expect(screen.queryByRole("textbox", { name: "Context length" })).not.toBeInTheDocument();
  });

  test("the settings panel shows the files of a model, and the demo model has none", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const panel = await openPanel(user, "Tern 9B");
    expect(panel).toHaveTextContent("Files");
    expect(panel).toHaveTextContent("/models/main/tern-9b.gguf");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    const demo = await openPanel(user, "Demo Chat 1B");
    expect(demo).toHaveTextContent("No files: a demo model");
  });

  test("a draft row shows its badge and its size, has no Load, and its Files button opens its path", async () => {
    const daemon = libraryDaemon();
    daemon.models = [kestrel, fakeModel, tern, plover];
    const user = userEvent.setup();
    await renderModels(daemon);
    const row = await rowOf("Kestrel Draft 0.5B");
    expect(row).toHaveTextContent("Draft model");
    expect(row).toHaveTextContent("Runs only beside another model, for speculative decoding.");
    expect(row).toHaveTextContent("3 GB");
    expect(within(row).queryByRole("button", { name: "Load Kestrel Draft 0.5B" })).not.toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Load settings of Kestrel Draft 0.5B" })).not.toBeInTheDocument();
    expect(await rowNames()).toHaveLength(4);
    expect((await rowNames()).at(-1)).toBe("Kestrel Draft 0.5B");
    await user.click(within(row).getByRole("button", { name: "Files of Kestrel Draft 0.5B" }));
    const panel = await screen.findByRole("region", { name: "Kestrel Draft 0.5B" });
    expect(panel).toHaveTextContent("/models/main/kestrel-draft-0.5b.gguf");
    expect(within(panel).queryByRole("button", { name: /^Advanced settings/ })).not.toBeInTheDocument();
  });

  test("a file of an unknown type shows its badge and its type in the panel, and no Load", async () => {
    const paths: string[] = [];
    const daemon = libraryDaemon();
    daemon.models = [...daemon.models, unknownFile];
    const recording: FetchOf = (input, init) => {
      paths.push(new URL(input, "http://localhost").pathname);
      return daemon.fetch(input, init);
    };
    const user = userEvent.setup();
    await renderModels(daemon, recording);
    const row = await rowOf("invented-stats.gguf");
    expect(row).toHaveTextContent("Unknown type");
    expect(row).toHaveTextContent("Spork does not know this type of GGUF file, so it does not load it.");
    expect(row).toHaveTextContent("1 GB");
    expect(within(row).queryByRole("button", { name: "Load invented-stats.gguf" })).not.toBeInTheDocument();
    await user.click(within(row).getByRole("button", { name: "Files of invented-stats.gguf" }));
    const panel = await screen.findByRole("region", { name: "invented-stats.gguf" });
    expect(panel).toHaveTextContent("/models/main/invented-stats.gguf");
    expect(panel).toHaveTextContent("Type in the file");
    expect(panel).toHaveTextContent("seasoning");
    expect(paths.some((path) => path.includes(unknownFile.id))).toBe(false);
  });

  test("sums the storage by format", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    await openSection(user, "Disk space");
    const storage = await screen.findByRole("table", { name: "Models and their size on the disk, by format" });
    expect(within(storage).getByRole("row", { name: /GGUF/ })).toHaveTextContent("2");
    expect(within(storage).getByRole("row", { name: /GGUF/ })).toHaveTextContent("5.7 GB");
    expect(within(storage).getByRole("row", { name: /BASALT_PACK/ })).toHaveTextContent("2 GB");
    expect(within(storage).getByRole("row", { name: /All formats/ })).toHaveTextContent("7.7 GB");
  });

  test("shows the empty library", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.models = [];
    await renderModels(daemon);
    expect(await screen.findByText("No model is on this machine yet.")).toBeInTheDocument();
    expect(
      screen.getByText("Download a model from the catalog, or add a folder that already holds models."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("table", { name: LIST })).not.toBeInTheDocument();
    await openSection(user, "Model folders");
    expect(await screen.findByRole("textbox", { name: "Folder to add" })).toBeInTheDocument();
  });

  test("stays usable with 300 models", async () => {
    const daemon = new FakeDaemon();
    daemon.models = manyModels(300);
    await renderModels(daemon);
    const table = await screen.findByRole("table", { name: LIST });
    expect(within(table).getAllByRole("row")).toHaveLength(301);
    expect(screen.queryByText(/^Showing/)).not.toBeInTheDocument();

    fireEvent.change(screen.getByRole("searchbox", { name: "Search models" }), { target: { value: "sample 042" } });
    await waitFor(() => expect(within(table).getAllByRole("row")).toHaveLength(2));
    expect(within(table).getByText("Sample 042")).toBeInTheDocument();
    expect(screen.getByText("Showing 1 of 300")).toBeInTheDocument();

    fireEvent.change(screen.getByRole("searchbox", { name: "Search models" }), { target: { value: "basalt_pack" } });
    await waitFor(() => expect(within(table).getAllByRole("row")).toHaveLength(101));
    expect(screen.getByText("Showing 100 of 300")).toBeInTheDocument();
  });

  test("the search matches the name, the engine and the format, and clears when nothing matches", async () => {
    const user = userEvent.setup();
    await renderModels(libraryOfNine());
    const table = await screen.findByRole("table", { name: LIST });
    const search = screen.getByRole("searchbox", { name: "Search models" });

    await user.type(search, "plover");
    await waitFor(() => expect(within(table).getAllByRole("row")).toHaveLength(2));
    expect(within(table).getByText("Plover 3B")).toBeInTheDocument();

    await user.clear(search);
    await user.type(search, "basalt");
    expect(await screen.findByText("Showing 3 of 9")).toBeInTheDocument();

    await user.clear(search);
    await user.type(search, "nothing-like-this");
    expect(await screen.findByText("No model matches.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear the search" }));
    // The focus goes to the search field, not to the page.
    expect(screen.getByRole("searchbox", { name: "Search models" })).toHaveFocus();
    // The table leaves the page while nothing matches, so the table is read again.
    await waitFor(() => expect(within(screen.getByRole("table", { name: LIST })).getAllByRole("row")).toHaveLength(10));
  });

  test("the search is the only filter: no format or engine field", async () => {
    await renderModels(libraryOfNine());
    await screen.findByRole("table", { name: LIST });
    expect(screen.getAllByRole("searchbox")).toHaveLength(1);
    expect(screen.queryByRole("combobox", { name: "Format" })).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Engine" })).not.toBeInTheDocument();
  });

  test("opening the settings of a row shows the launch settings in the panel, and no dialog", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const panel = await openPanel(user, "Demo Chat 1B");
    expect(within(panel).getByRole("button", { name: /^Advanced settings/ })).toHaveAttribute("aria-expanded", "false");
    expect(within(panel).getByRole("button", { name: "Load" })).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Context length" })).not.toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Load settings of Demo Chat 1B" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );
  });

  test("the panel takes the focus on its heading, and Close gives the focus back to its row", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const settings = within(await rowOf("Tern 9B")).getByRole("button", { name: "Load settings of Tern 9B" });
    await user.click(settings);
    const panel = await screen.findByRole("region", { name: "Tern 9B" });
    await waitFor(() => expect(within(panel).getByRole("heading", { name: "Tern 9B" })).toHaveFocus());
    await user.click(within(panel).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("region", { name: "Tern 9B" })).not.toBeInTheDocument();
    expect(settings).toHaveFocus();
  });

  test("Escape on the heading closes the panel and gives the focus back to its row", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const settings = within(await rowOf("Tern 9B")).getByRole("button", { name: "Load settings of Tern 9B" });
    await user.click(settings);
    const panel = await screen.findByRole("region", { name: "Tern 9B" });
    await waitFor(() => expect(within(panel).getByRole("heading", { name: "Tern 9B" })).toHaveFocus());
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("region", { name: "Tern 9B" })).not.toBeInTheDocument();
    expect(settings).toHaveFocus();
  });

  test("Escape in a field leaves the panel open", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    const context = within(panel).getByRole("textbox", { name: "Context length" });
    await user.click(context);
    await user.type(context, "512");
    await user.keyboard("{Escape}");
    expect(screen.getByRole("region", { name: "Tern 9B" })).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Tern 9B" })).getByRole("textbox", { name: "Context length" })).toHaveValue("512");
  });

  test("says what happens while another model runs", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ state: "ready", id: "i-other", model: plover.id, model_name: plover.name })];
    await renderModels(daemon);
    expect(
      await screen.findByText(
        "Spork keeps one model loaded. Load on another model unloads the loaded one first, after its replies end.",
      ),
    ).toBeInTheDocument();
  });

  test("a load starts with one press, sends the model alone, and the row shows its state", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "gguf-tern-9b-0a1b2c3d" }]));
    expect(await screen.findByText("Tern 9B is loading.")).toBeInTheDocument();
    const row = await rowOf("Tern 9B");
    expect(row).toHaveTextContent("Starting");
    expect(within(row).getByRole("button", { name: "Unload Tern 9B" })).toBeInTheDocument();
    const id = daemon.instances[0]?.id ?? "";
    act(() => {
      daemon.updateInstance(id, { state: "ready" });
    });
    await waitFor(() => expect(screen.getByText("Loaded")).toBeInTheDocument());
    // The one line of the load says that the model is loaded, and the line of the start is gone.
    expect(screen.getByText("Tern 9B is loaded.")).toBeInTheDocument();
    expect(screen.queryByText("Tern 9B is loading.")).not.toBeInTheDocument();
  });

  test("the Load of a row sends the changes of its open panel", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    await user.type(within(panel).getByRole("textbox", { name: "Context length" }), "4096");
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() =>
      expect(daemon.starts).toEqual([{ model: "gguf-tern-9b-0a1b2c3d", options: { context: 4096 } }]),
    );
  });

  test("the Load of a row sends nothing for a field that is no number: the field shows its error and takes the focus", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    const field = within(panel).getByRole("textbox", { name: "Context length" });
    await user.type(field, "abc");
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    expect(await within(panel).findByText("Enter a number, or leave the field empty for the default.")).toBeInTheDocument();
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(field).toHaveFocus();
    expect(daemon.starts).toEqual([]);
    expect(screen.getByRole("region", { name: "Tern 9B" })).toBeInTheDocument();
  });

  test("a refused setting from the panel keeps the panel open with its edits and the field problem", async () => {
    const daemon = libraryDaemon();
    daemon.refuseStart = {
      status: 422, code: "invalid_settings", message: "A setting is refused.",
      detail: { problems: [{ key: "context", message: "The context is too long." }] },
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    await user.type(within(panel).getByRole("textbox", { name: "Context length" }), "4096");
    await user.click(within(panel).getByRole("button", { name: "Load" }));
    expect(await within(panel).findByText("The context is too long.")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Tern 9B" })).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Tern 9B" })).getByRole("textbox", { name: "Context length" })).toHaveValue("4096");
  });

  test("the Load of the panel sends the changed settings, and closes the panel", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    await user.type(within(panel).getByRole("textbox", { name: "Context length" }), "4096");
    await user.click(within(panel).getByRole("button", { name: "Load" }));
    await waitFor(() =>
      expect(daemon.starts).toEqual([{ model: "gguf-tern-9b-0a1b2c3d", options: { context: 4096 } }]),
    );
    expect(screen.queryByRole("region", { name: "Tern 9B" })).not.toBeInTheDocument();
    const ternRow = await rowOf("Tern 9B");
    await waitFor(() => expect(document.activeElement).toBe(within(ternRow).getAllByRole("button")[1]));
  });

  test("a load of another model sends one request that names the loaded instance, and the wait comes from the list", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 2 }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: tern.id, replace: "i-other" }]));
    expect(await rowOf("Tern 9B")).toHaveTextContent("Waits for 2 replies of Plover 3B");
    expect(daemon.stops).toEqual([]);

    act(() => {
      daemon.updateInstance("i-other", { in_flight: 0 });
    });
    await waitFor(async () => expect(await rowOf("Tern 9B")).toHaveTextContent("Unloads Plover 3B first"));
    expect(daemon.starts).toHaveLength(1);
  });

  test("Cancel while the load waits sends one DELETE for the queued load, and says the old model is still loaded", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    expect(await screen.findByText("Plover 3B is still loaded.")).toBeInTheDocument();
    // The queued load is the newest instance: one DELETE for it, and none for the old model.
    expect(daemon.stops).toEqual([daemon.instances[0]?.id]);
    // The DELETE is the stop limited to a queued load.
    expect(daemon.cancels).toEqual([daemon.instances[0]?.id]);
    expect(daemon.instances.find((instance) => instance.id === "i-other")?.state).toBe("ready");
    expect(await rowOf("Plover 3B")).toHaveTextContent("Loaded");
  });

  test("a cancel after the unload started says that the old model was unloaded and no model is loaded", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 0 }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    const queued = await waitFor(() => {
      const instance = daemon.instances.find((entry) => entry.state === "queued");
      if (instance === undefined) {
        throw new Error("no queued instance yet");
      }
      return instance;
    });
    // The unload began: the old model stops, and the queued load says so.
    act(() => {
      daemon.updateInstance("i-other", { state: "stopping" });
      daemon.updateInstance(queued.id, {
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "started" },
      });
    });
    // The row follows the list: once the unload started, Cancel is gone, and the row says the unload runs.
    await waitFor(() => expect(screen.queryByRole("button", { name: "Cancel the load of Tern 9B" })).not.toBeInTheDocument());
    expect(await rowOf("Tern 9B")).toHaveTextContent("Unloads Plover 3B first");
    expect(daemon.stops).toEqual([]);
  });

  test("while a model loads, Load in another row is disabled and says why", async () => {
    const daemon = libraryDaemon();
    const hold = holding(daemon, (input, init) => init.method === "POST" && input.endsWith("/fleet/instances"));
    const user = userEvent.setup();
    await renderModels(daemon, hold.fetch);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(within(screen.getByRole("table", { name: LIST })).getByRole("button", { name: "Load Plover 3B" })).toBeDisabled());
    expect(screen.getByText("Another model is loading or unloading. Wait until it ends.")).toBeInTheDocument();
    hold.release();
    expect(await screen.findByText("Tern 9B is loading.")).toBeInTheDocument();
  });

  test("Unload with a reply in flight asks first, and Keep it loaded has the focus", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-tern", model: tern.id, model_name: tern.name, state: "ready", in_flight: 1 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await within(await rowOf("Tern 9B")).findByRole("button", { name: "Unload Tern 9B" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Unload Tern 9B?" });
    expect(within(dialog).getByText("It answers 1 request now. An unload cuts the reply.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Keep it loaded" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Keep it loaded" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(daemon.stops).toEqual([]);
  });

  test("Unload with no reply in flight runs at once, with no question", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-tern", model: tern.id, model_name: tern.name, state: "ready", in_flight: 0 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    const unload = await within(await rowOf("Tern 9B")).findByRole("button", { name: "Unload Tern 9B" });
    await user.click(unload);
    await waitFor(() => expect(daemon.stops).toEqual(["i-tern"]));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  test("a failed load shows See why, which opens its reason in the panel, and Load again loads", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-bad", model: tern.id, model_name: tern.name, state: "failed",
        failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice: null },
      }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    const row = await rowOf("Tern 9B");
    expect(row).toHaveTextContent("Failed");
    await user.click(within(row).getByRole("button", { name: "See why Tern 9B did not load" }));
    const panel = await screen.findByRole("region", { name: "Why Tern 9B did not load" });
    await user.click(within(panel).getByRole("button", { name: "Load again" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: tern.id }]));
  });

  test("a refused load shows its reason above the table", async () => {
    const daemon = libraryDaemon();
    daemon.refuseStart = { status: 422, code: "launch_refused", message: "The engine refused a launch setting." };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The model did not load.");
    expect(alert).toHaveTextContent("The engine refused a launch setting.");
  });

  test("a refused load names no unload: the loaded model stays, and the page says nothing was unloaded", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 0 })];
    daemon.refuseStart = { status: 422, code: "launch_refused", message: "The engine refused a launch setting." };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The engine refused a launch setting.");
    expect(alert).not.toHaveTextContent("unloaded");
    expect(daemon.stops).toEqual([]);
    expect(await rowOf("Plover 3B")).toHaveTextContent("Loaded");
  });

  test("a load that an unconfirmed unload refuses says to unload that model", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-stuck",
        state: "stopped",
        failure: { class: "", code: FailureStopFailed, message: "The engine did not stop.", log_tail: [], advice: null },
        stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
      }),
    ];
    daemon.refuseStart = {
      status: 409,
      code: "busy",
      message: "Invented.",
      detail: { instance: "i-stuck" },
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    // The notice of the unload that is not confirmed is a group with a status line, so the text is found on its own.
    expect(
      await screen.findByText(
        "Spork could not confirm that Demo Chat 1B was unloaded. Select Unload again, then load Tern 9B again.",
      ),
    ).toBeInTheDocument();
    // The refusal and the notice have their own titles, one each.
    expect(screen.getAllByText("The unload is not confirmed.")).toHaveLength(1);
    expect(screen.getByText("The model did not load.")).toBeInTheDocument();
    expect(screen.queryByText(translate("serve.oneAtATime", false))).not.toBeInTheDocument();
  });

  test("a model that will not fit is refused before anything is unloaded", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    daemon.refuseStart = {
      status: 409,
      code: "model_wont_fit",
      message: "This model does not fit on this machine with these launch settings, so Spork did not unload the loaded model.",
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("does not fit on this machine");
    expect(daemon.stops).toEqual([]);
  });

  test("an older daemon refuses the unknown field replace, says what to do, and unloads nothing", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    // The answer of an older daemon: DecodeJSON refuses the unknown field before it reads the rest.
    daemon.refuseStart = {
      status: 400,
      code: "invalid_json",
      message: 'The body has the field "replace", which this route does not know.',
      detail: { field: "replace" },
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(
      "This Spork is older than its workbench and cannot replace a loaded model. Unload the loaded model, then load this one.",
    );
    expect(daemon.stops).toEqual([]);
    expect(await rowOf("Plover 3B")).toHaveTextContent("Loaded");
  });

  test("a load of a second model that another tab queued is busy, and the page shows the reason", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    // The page reads the list of before the other tab's load: its rows are not locked, so Load is on.
    // The list is read again after the refused request, as the page does when a request settles.
    const before = JSON.stringify({ instances: daemon.instances });
    let refreshed = false;
    const stale: FetchOf = async (input, init) => {
      const path = new URL(input, "http://localhost").pathname;
      if (path === "/api/v1/fleet" && (init.method ?? "GET") === "GET" && !refreshed) {
        return new Response(before, { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (path === "/api/v1/fleet/instances" && init.method === "POST") {
        const answer = await daemon.fetch(input, init);
        refreshed = true;
        return answer;
      }
      return daemon.fetch(input, init);
    };
    const user = userEvent.setup();
    await renderModels(daemon, stale);
    daemon.instances.unshift(
      fakeInstance({
        id: "i-queued-elsewhere", model: "mirepoix-9b", model_name: "Mirepoix 9B", state: "queued",
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "not_started" },
      }),
    );
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Another model is running.");
    await waitFor(() => expect(alert).toHaveTextContent("Spork already loads Mirepoix 9B. Wait for it, or cancel it."));
    // No instance ID is shown, and the daemon refused the second load: it started no unload of its own.
    expect(alert).not.toHaveTextContent("i-queued-elsewhere");
    expect(daemon.stops).toEqual([]);
    expect(daemon.starts).toEqual([{ model: tern.id, replace: "i-other" }]);
  });

  test("a model that a pending load is about to load cannot be deleted", async () => {
    const daemon = libraryDaemon();
    daemon.endStops = true;
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Actions for Tern 9B" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Delete Tern 9B?" });
    expect(dialog).toHaveTextContent("This model is loading. Wait until the load ends.");
    expect(within(dialog).queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Keep" }));
    await user.click(screen.getByRole("button", { name: "Cancel the load of Tern 9B" }));
    expect(daemon.deletes).toEqual([]);
  });

  test("the panel closes when its model leaves the list", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await openPanel(user, "Tern 9B");

    daemon.models = [fakeModel, plover];
    await current?.api.queries.invalidateQueries();
    await waitFor(() => expect(screen.queryByRole("region", { name: "Tern 9B" })).not.toBeInTheDocument());
  });

  test("a loaded model that leaves the list is not announced as loading", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const id = daemon.instances[0]?.id ?? "";
    act(() => {
      daemon.updateInstance(id, { state: "ready" });
    });
    await screen.findByText("Tern 9B is loaded.");
    act(() => {
      daemon.instances = [];
    });
    await refetchModels();
    await waitFor(() => expect(screen.queryByText("Tern 9B is loaded.")).not.toBeInTheDocument());
    expect(screen.queryByText("Tern 9B is loading.")).not.toBeInTheDocument();
  });

  test("Dismiss on a refused load gives the focus to the page title", async () => {
    const daemon = libraryDaemon();
    daemon.refuseStart = { status: 422, code: "launch_refused", message: "The engine refused a launch setting." };
    const user = userEvent.setup();
    await renderModels(daemon, undefined, true);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    const alert = await screen.findByRole("alert");
    await user.click(within(alert).getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1, name: "Models" })).toHaveFocus();
  });

  test("the settings button closes a panel whose failure is gone", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-bad", model: tern.id, model_name: tern.name, state: "failed",
        failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice: null },
      }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "See why Tern 9B did not load" }));
    expect(await screen.findByRole("region", { name: "Why Tern 9B did not load" })).toBeInTheDocument();
    daemon.instances = [];
    await refetchModels();
    const panel = await screen.findByRole("region", { name: "Tern 9B" });
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load settings of Tern 9B" }));
    await waitFor(() => expect(panel).not.toBeInTheDocument());
  });

  test("a reload during the wait shows the same wait and Cancel, and sends no request", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-queued", model: tern.id, model_name: tern.name, state: "queued",
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "not_started" },
      }),
      fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 }),
    ];
    // A page opened during the wait: it holds no state of its own, only the list.
    const { hook } = memoryLocation({ path: "/models" });
    current = await signedInApi(daemon);
    render(
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={current.api}>
            <Models />
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    expect(await rowOf("Tern 9B")).toHaveTextContent("Waits for 1 reply of Plover 3B");
    expect(within(await rowOf("Tern 9B")).getByRole("button", { name: "Cancel the load of Tern 9B" })).toBeInTheDocument();
    expect(daemon.starts).toEqual([]);
    expect(daemon.stops).toEqual([]);
  });

  test("Load keeps the focus on the row button when the press starts the wait", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    const row = await rowOf("Tern 9B");
    await user.click(within(row).getByRole("button", { name: "Load Tern 9B" }));
    // The first click makes the Load a Cancel, on the same button: the focus stays on it.
    await waitFor(() => expect(within(row).getByRole("button", { name: "Cancel the load of Tern 9B" })).toHaveFocus());
  });

  test("a load that replaces a pinned model asks first, and Keep it loaded has the focus and sends nothing more", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    daemon.policy = { ...daemon.policy, pinned: [plover.id] };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Replace Plover 3B?" });
    expect(within(dialog).getByText("It is pinned. Spork unloads it after its replies end.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Keep it loaded" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Keep it loaded" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(daemon.starts).toEqual([{ model: tern.id, replace: "i-other" }]);
    expect(daemon.instances.some((instance) => instance.state === "queued")).toBe(false);
    expect(daemon.stops).toEqual([]);
  });

  test("Unload and load sends the same load again, with the confirmation of the pin", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    daemon.policy = { ...daemon.policy, pinned: [plover.id] };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await user.click(await screen.findByRole("button", { name: "Unload and load" }));
    await waitFor(() =>
      expect(daemon.starts).toEqual([
        { model: tern.id, replace: "i-other" },
        { model: tern.id, replace: "i-other", replace_pinned: true },
      ]),
    );
    expect(await rowOf("Tern 9B")).toHaveTextContent("Unloads Plover 3B first");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    // The confirmed load has the same success path as the first press: its announcement is read.
    expect(await screen.findByText("Tern 9B is loading.")).toBeInTheDocument();
  });

  test("a recipe load of a pinned model asks first, and the confirmation keeps the recipe", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    daemon.policy = { ...daemon.policy, pinned: [plover.id] };
    daemon.modelSettings = { ...daemon.modelSettings, recipes: [{ name: "long", options: { "load-time": 0.5 } }] };
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    await user.click(await within(panel).findByRole("button", { name: /^Recipes/ }));
    await user.click(within(panel).getByRole("button", { name: "Load Tern 9B with the recipe long" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Replace Plover 3B?" });
    expect(daemon.starts).toEqual([{ model: tern.id, recipe: "long", replace: "i-other" }]);
    await user.click(within(dialog).getByRole("button", { name: "Unload and load" }));
    await waitFor(() =>
      expect(daemon.starts).toEqual([
        { model: tern.id, recipe: "long", replace: "i-other" },
        { model: tern.id, recipe: "long", replace: "i-other", replace_pinned: true },
      ]),
    );
  });

  test("Escape closes the pin question with nothing sent, and the focus goes back to the row button", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    daemon.policy = { ...daemon.policy, pinned: [plover.id] };
    const user = userEvent.setup();
    await renderModels(daemon);
    const load = within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" });
    await user.click(load);
    await screen.findByRole("alertdialog", { name: "Replace Plover 3B?" });
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(daemon.starts).toEqual([{ model: tern.id, replace: "i-other" }]);
    await waitFor(() => expect(load).toHaveFocus());
  });

  test("a dismissed pin question does not open again when the page is opened again", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    daemon.policy = { ...daemon.policy, pinned: [plover.id] };
    const user = userEvent.setup();
    const first = await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await screen.findByRole("alertdialog", { name: "Replace Plover 3B?" });
    await user.click(screen.getByRole("button", { name: "Keep it loaded" }));
    first.unmount();

    const { hook } = memoryLocation({ path: "/models" });
    render(
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={current?.api ?? (() => { throw new Error("no api"); })()}>
            <Models />
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    expect(await rowOf("Tern 9B")).toBeInTheDocument();
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  test("a manual unload of the old model during the wait, then Cancel: no note says it is still loaded", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await screen.findByRole("button", { name: "Cancel the load of Tern 9B" });
    act(() => {
      daemon.updateInstance("i-other", { state: "stopped" });
    });
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    await waitFor(() => expect(daemon.stops).toHaveLength(1));
    expect(screen.queryByText("Plover 3B is still loaded.")).not.toBeInTheDocument();
  });

  test("a cancel, then an unload of the old model: the note that it is still loaded goes", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    expect(await screen.findByText("Plover 3B is still loaded.")).toBeInTheDocument();
    act(() => {
      daemon.updateInstance("i-other", { state: "stopped" });
    });
    await waitFor(() => expect(screen.queryByText("Plover 3B is still loaded.")).not.toBeInTheDocument());
  });

  test("a cancel answer that says the unload started names the unload in progress, and never says it is still loaded", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    // The unload starts at the same moment as the cancel: the answer and the list both say so.
    const racing: FetchOf = async (input, init) => {
      const path = new URL(input, "http://localhost").pathname;
      if (init.method === "DELETE" && path.startsWith("/api/v1/fleet/instances/")) {
        const id = decodeURIComponent(path.split("/").pop() ?? "");
        daemon.updateInstance("i-other", { state: "stopping" });
        const answer = daemon.updateInstance(id, {
          state: "stopped",
          replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "started" },
        });
        return new Response(JSON.stringify(answer), { status: 202, headers: { "Content-Type": "application/json" } });
      }
      return daemon.fetch(input, init);
    };
    const user = userEvent.setup();
    await renderModels(daemon, racing);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    expect(await screen.findByText("Spork began to unload Plover 3B.")).toBeInTheDocument();
    expect(screen.queryByText(/still loaded/)).not.toBeInTheDocument();
    expect(screen.queryByText(/was unloaded for this load/)).not.toBeInTheDocument();
  });

  test("a failed load after an unload, with another model loaded again, does not say that no model is loaded", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-bad", model: tern.id, model_name: tern.name, state: "failed",
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "done" },
        failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice: null },
      }),
      fakeInstance({ id: "i-again", model: plover.id, model_name: plover.name, state: "ready" }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "See why Tern 9B did not load" }));
    const panel = await screen.findByRole("region", { name: "Why Tern 9B did not load" });
    expect(within(panel).getByText("The port was in use.")).toBeInTheDocument();
    expect(screen.queryByText(/no model is loaded/)).not.toBeInTheDocument();
  });

  test("a failed load after an unload with no model loaded says that no model is loaded", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-bad", model: tern.id, model_name: tern.name, state: "failed",
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "done" },
        failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice: null },
      }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "See why Tern 9B did not load" }));
    const panel = await screen.findByRole("region", { name: "Why Tern 9B did not load" });
    expect(within(panel).getByText("Plover 3B was unloaded for this load, so no model is loaded.")).toBeInTheDocument();
  });

  test("a request whose answer is lost shows the wait the daemon took, and no failure", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    // The daemon takes the request, and the answer never arrives.
    const lost: FetchOf = async (input, init) => {
      if (init.method === "POST" && new URL(input, "http://localhost").pathname === "/api/v1/fleet/instances") {
        await daemon.fetch(input, init);
        throw new TypeError("The answer was lost.");
      }
      return daemon.fetch(input, init);
    };
    const user = userEvent.setup();
    await renderModels(daemon, lost);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(async () => expect(await rowOf("Tern 9B")).toHaveTextContent("Waits for 1 reply of Plover 3B"));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByText("The model did not load.")).not.toBeInTheDocument();
    expect(daemon.starts).toHaveLength(1);
  });

  test("Running model shows the model that runs during a wait", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await openSection(user, "Running model");
    expect(screen.getByRole("group", { name: "Running model" })).toHaveTextContent("Plover 3B");
  });

  test("Running model still shows the model that runs after a cancel", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    await screen.findByText("Plover 3B is still loaded.");
    await openSection(user, "Running model");
    expect(screen.getByRole("group", { name: "Running model" })).toHaveTextContent("Plover 3B");
  });

  test("Running model still shows the model that runs after a replies_running failure", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-bad", model: tern.id, model_name: tern.name, state: "failed",
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "not_started" },
        failure: { class: "replies_running", code: "replies_running", message: "The loaded model still answered 2 requests after 30 minutes.", log_tail: [], advice: null },
      }),
      fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 2 }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    await openSection(user, "Running model");
    expect(screen.getByRole("group", { name: "Running model" })).toHaveTextContent("Plover 3B");
  });

  test("a queued load that the daemon refuses to cancel shows the failure and keeps the wait", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-queued", model: tern.id, model_name: tern.name, state: "queued",
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "not_started" },
      }),
      fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 }),
    ];
    daemon.refuseUnload = { status: 500, code: "internal", message: "The daemon could not cancel the load." };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The load did not cancel.");
    expect(alert).toHaveTextContent("The daemon could not cancel the load.");
    expect(await rowOf("Tern 9B")).toHaveTextContent("Waits for 1 reply of Plover 3B");
  });

  test("a queued load that failed names what the daemon says about the old model, in its panel", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-bad", model: tern.id, model_name: tern.name, state: "failed",
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "not_started" },
        failure: { class: "replies_running", code: "replies_running", message: "The loaded model still answered 2 requests after 30 minutes.", log_tail: [], advice: null },
      }),
      fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 2 }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "See why Tern 9B did not load" }));
    const panel = await screen.findByRole("region", { name: "Why Tern 9B did not load" });
    expect(within(panel).getByText("Plover 3B is still loaded.")).toBeInTheDocument();
    expect(within(panel).getByText("The loaded model still answered 2 requests after 30 minutes.")).toBeInTheDocument();
    expect(daemon.stops).toEqual([]);
  });

  test("the search keeps an open panel, and the count includes it", async () => {
    const user = userEvent.setup();
    await renderModels(libraryOfNine());
    await openPanel(user, "Tern 9B");
    await user.type(screen.getByRole("searchbox", { name: "Search models" }), "plover");
    expect(await screen.findByText("Showing 2 of 9")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Tern 9B" })).toBeInTheDocument();
  });

  test("the settings button of a row that is not loaded reads its settings with the panel", async () => {
    const user = userEvent.setup();
    await renderModels(libraryOfNine());
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    expect(within(panel).getByRole("textbox", { name: "Context length" })).toBeInTheDocument();
  });

  test("the page opens on the library, with Disk space, Prep and Model folders closed", async () => {
    await renderModels(libraryDaemon());
    await screen.findByRole("table", { name: LIST });
    for (const name of ["Disk space", "Prep", "Model folders"]) {
      expect(screen.getByRole("button", { name: new RegExp(`^${name}`) })).toHaveAttribute("aria-expanded", "false");
    }
    const library = screen.getByRole("heading", { name: "Library" });
    const disk = screen.getByRole("button", { name: /^Disk space/ });
    expect(library.compareDocumentPosition(disk) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test("each closed section opens to its controls", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    await openSection(user, "Disk space");
    expect(await screen.findByRole("table", { name: "Models and their size on the disk, by format" })).toBeInTheDocument();
    await openSection(user, "Prep");
    expect(await screen.findByText("Convert a GGUF model or a checkpoint into a Basalt pack.")).toBeInTheDocument();
    await openSection(user, "Model folders");
    expect(await screen.findByRole("textbox", { name: "Main folder" })).toHaveValue("/models/main");
  });

  test("with no main folder, Model folders is open and the empty state offers Choose a folder for models", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [];
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    await renderModels(daemon);
    expect(await screen.findByText("Choose a main folder first. Spork downloads models into it.")).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: /^Model folders/ })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("button", { name: "Choose a folder for models" })).toBeInTheDocument();
  });

  test("Choose a folder for models moves the focus to Main folder", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.models = [];
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    await renderModels(daemon);
    // The folders open by themselves with no main folder. Wait for the read, then close them to see the hand-off.
    await screen.findByText("Choose a main folder first. Spork downloads models into it.");
    await user.click(screen.getByRole("button", { name: /^Model folders/ }));
    expect(screen.getByRole("button", { name: /^Model folders/ })).toHaveAttribute("aria-expanded", "false");
    await user.click(screen.getByRole("button", { name: "Choose a folder for models" }));
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Main folder" })).toHaveFocus());
    expect(screen.getByRole("button", { name: /^Model folders/ })).toHaveAttribute("aria-expanded", "true");
  });

  test("the address with #folders opens Model folders", async () => {
    window.history.replaceState(null, "", "#folders");
    await renderModels(libraryDaemon());
    expect(await screen.findByRole("button", { name: /^Model folders/ })).toHaveAttribute("aria-expanded", "true");
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Main folder" })).toHaveFocus());
  });

  test("Prep opens while a prep job runs", async () => {
    const daemon = libraryDaemon();
    await renderModels(daemon, withPrep(daemon, [prepJob("running")]));
    await waitFor(() => expect(screen.getByRole("button", { name: /^Prep/ })).toHaveAttribute("aria-expanded", "true"));
  });

  test("a job event after mount opens Prep, which was closed", async () => {
    const daemon = libraryDaemon();
    await renderModels(daemon, withPrep(daemon, []));
    const prep = await screen.findByRole("button", { name: /^Prep/ });
    expect(prep).toHaveAttribute("aria-expanded", "false");
    // The overview may not be read yet when the event comes: the event repeats until it is.
    await waitFor(() => {
      act(() => daemon.publish(TopicPrepJob, prepJob("running")));
      expect(screen.getByRole("button", { name: /^Prep/ })).toHaveAttribute("aria-expanded", "true");
    });
  });

  test("closing Prep while a job runs and opening it again keeps its state", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    await renderModels(daemon, withPrep(daemon, [prepJob("running")]));
    const prep = await screen.findByRole("button", { name: /^Prep/ });
    await waitFor(() => expect(prep).toHaveAttribute("aria-expanded", "true"));
    const region = document.getElementById(prep.getAttribute("aria-controls") ?? "");
    if (region === null) {
      throw new Error("Prep has no region");
    }
    // The content of Prep is mounted while it is open. Its first element is the state to keep.
    const content = region.firstElementChild;
    expect(content).not.toBeNull();
    await user.click(prep);
    expect(prep).toHaveAttribute("aria-expanded", "false");
    expect(region.firstElementChild).toBe(content);
    await user.click(prep);
    expect(prep).toHaveAttribute("aria-expanded", "true");
    expect(region.firstElementChild).toBe(content);
  });

  test("a failed newest job counts on the Prep button, also when Prep is closed", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    await renderModels(daemon, withPrep(daemon, [prepJob("failed")]));
    const prep = await screen.findByRole("button", { name: /^Prep/ });
    await waitFor(() => expect(prep).toHaveAccessibleName(/1 to fix/));
    await user.click(prep);
    expect(prep).toHaveAttribute("aria-expanded", "false");
    expect(prep).toHaveAccessibleName(/1 to fix/);
  });

  test("a hash change on a mounted page opens Model folders and moves the focus", async () => {
    await renderModels(libraryDaemon());
    const folders = await screen.findByRole("button", { name: /^Model folders/ });
    expect(folders).toHaveAttribute("aria-expanded", "false");
    act(() => {
      window.history.replaceState(null, "", "#folders");
      window.dispatchEvent(new Event("hashchange"));
    });
    expect(folders).toHaveAttribute("aria-expanded", "true");
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Main folder" })).toHaveFocus());
  });

  test("a failed folder read with #folders takes no focus after a later retry", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "#folders");
    const daemon = libraryDaemon();
    await renderModels(daemon, failFolderRead(daemon));
    const retry = await screen.findByRole("button", { name: "Try again" });
    await user.click(retry);
    const main = await screen.findByRole("textbox", { name: "Main folder" });
    expect(main).toHaveValue("/models/main");
    expect(main).not.toHaveFocus();
  });

  test("the address with #prep opens Prep, scrolls to it, and moves the focus to its button", async () => {
    const scrolled = recordScrolls();
    try {
      window.history.replaceState(null, "", "#prep");
      await renderModels(libraryDaemon());
      const prep = await screen.findByRole("button", { name: /^Prep/ });
      expect(prep).toHaveAttribute("aria-expanded", "true");
      await waitFor(() => expect(prep).toHaveFocus());
      expect(scrolled()).toContain("prep");
    } finally {
      scrolled.restore();
    }
  });

  test("a page with no hash keeps Prep closed, takes no focus, and scrolls nowhere", async () => {
    const scrolled = recordScrolls();
    try {
      await renderModels(libraryDaemon());
      await screen.findByRole("table", { name: LIST });
      const prep = screen.getByRole("button", { name: /^Prep/ });
      expect(prep).toHaveAttribute("aria-expanded", "false");
      expect(prep).not.toHaveFocus();
      expect(scrolled()).toEqual([]);
    } finally {
      scrolled.restore();
    }
  });

  test("a hash change on a mounted page opens Prep again for each request, and closing it keeps it closed", async () => {
    const user = userEvent.setup();
    const scrolled = recordScrolls();
    try {
      await renderModels(libraryDaemon());
      const prep = await screen.findByRole("button", { name: /^Prep/ });
      expect(prep).toHaveAttribute("aria-expanded", "false");
      act(() => {
        window.history.replaceState(null, "", "#prep");
        window.dispatchEvent(new Event("pushState"));
      });
      expect(prep).toHaveAttribute("aria-expanded", "true");
      await waitFor(() => expect(prep).toHaveFocus());
      await user.click(prep);
      expect(prep).toHaveAttribute("aria-expanded", "false");
      expect(scrolled().filter((id) => id === "prep")).toHaveLength(1);
      act(() => window.dispatchEvent(new Event("pushState")));
      expect(prep).toHaveAttribute("aria-expanded", "true");
      await waitFor(() => expect(scrolled().filter((id) => id === "prep")).toHaveLength(2));
    } finally {
      scrolled.restore();
    }
  });

  test("a failed read of the models with #prep still opens Prep and moves the focus to it", async () => {
    window.history.replaceState(null, "", "#prep");
    const daemon = libraryDaemon();
    await renderModels(daemon, failModelsRead(daemon));
    const prep = await screen.findByRole("button", { name: /^Prep/ });
    expect(prep).toHaveAttribute("aria-expanded", "true");
    await waitFor(() => expect(prep).toHaveFocus());
  });

  test("a hash change with #prep and a popstate with #prep each open Prep and move the focus to it", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const prep = await screen.findByRole("button", { name: /^Prep/ });
    for (const event of ["hashchange", "popstate"]) {
      act(() => {
        window.history.replaceState(null, "", "#prep");
        window.dispatchEvent(new Event(event));
      });
      expect(prep).toHaveAttribute("aria-expanded", "true");
      await waitFor(() => expect(prep).toHaveFocus());
      // Close it, so that the next event has to open it again.
      await user.click(prep);
      expect(prep).toHaveAttribute("aria-expanded", "false");
    }
  });

  test("Prep does not move for #prep until both reads have ended", async () => {
    const scrolled = recordScrolls();
    try {
      window.history.replaceState(null, "", "#prep");
      const daemon = libraryDaemon();
      const hold = holding(daemon, (input) => /\/api\/v1\/prep$/.test(new URL(input, "http://localhost").pathname));
      await renderModels(daemon, hold.fetch);
      const prep = await screen.findByRole("button", { name: /^Prep/ });
      await screen.findByRole("table", { name: LIST });
      // The list has its read, but Prep has not: the page must not move yet.
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(scrolled()).not.toContain("prep");
      expect(prep).not.toHaveFocus();
      act(() => hold.release());
      await waitFor(() => expect(prep).toHaveFocus());
      expect(scrolled()).toContain("prep");
    } finally {
      scrolled.restore();
    }
  });

  test("a person who types while the reads are slow keeps the focus, and Prep does not scroll", async () => {
    const user = userEvent.setup();
    const scrolled = recordScrolls();
    try {
      window.history.replaceState(null, "", "#prep");
      const daemon = libraryDaemon();
      const hold = holding(daemon, (input) => /\/api\/v1\/prep$/.test(new URL(input, "http://localhost").pathname));
      await renderModels(daemon, hold.fetch);
      const search = await screen.findByRole("searchbox", { name: "Search models" });
      await user.click(search);
      await user.keyboard("tern");
      act(() => hold.release());
      await waitFor(() => expect(screen.getByRole("button", { name: /^Prep/ })).toHaveAttribute("aria-expanded", "true"));
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(search).toHaveFocus();
      expect(scrolled()).not.toContain("prep");
    } finally {
      scrolled.restore();
    }
  });

  test("a refresh of the prep data after Prep is closed keeps it closed, with no scroll and no focus", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    let prepReads = 0;
    const counting: FetchOf = async (input, init) => {
      if (/\/api\/v1\/prep$/.test(new URL(input, "http://localhost").pathname)) {
        prepReads += 1;
      }
      return daemon.fetch(input, init);
    };
    const scrolled = recordScrolls();
    try {
      window.history.replaceState(null, "", "#prep");
      await renderModels(daemon, counting);
      const prep = await screen.findByRole("button", { name: /^Prep/ });
      await waitFor(() => expect(prep).toHaveFocus());
      await user.click(prep);
      expect(prep).toHaveAttribute("aria-expanded", "false");
      act(() => prep.blur());
      const reads = prepReads;
      const scrolls = scrolled().length;
      act(() => daemon.publish(TopicPrepJobFinished, prepJob("done")));
      await waitFor(() => expect(prepReads).toBeGreaterThan(reads));
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(prep).toHaveAttribute("aria-expanded", "false");
      expect(scrolled()).toHaveLength(scrolls);
      expect(prep).not.toHaveFocus();
    } finally {
      scrolled.restore();
    }
  });

  test("the search field shows for a list of models, and no list has a format or engine filter", async () => {
    await renderModels(libraryDaemon());
    await screen.findByRole("table", { name: LIST });
    expect(screen.getByRole("searchbox", { name: "Search models" })).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Format" })).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Engine" })).not.toBeInTheDocument();
  });

  test("says when the daemon cannot serve models", async () => {
    const daemon = new FakeDaemon();
    daemon.fleet = "off";
    await renderModels(daemon);
    expect(await screen.findByText("Serving is not available")).toBeInTheDocument();
  });
});

describe("a Cancel and an Unload that find the state of the load", () => {
  /**
   * A fetch that records the query of each DELETE of an instance, and runs
   * change once, before the first DELETE reaches the daemon. The page keeps its
   * old list until its own read, so the state that change sets is the one it finds.
   */
  function recordingDeletes(daemon: FakeDaemon, change: (id: string) => void): { fetch: FetchOf; deletes: string[] } {
    const deletes: string[] = [];
    let changed = false;
    const fetch: FetchOf = async (input, init) => {
      const url = new URL(input, "http://localhost");
      if (init.method === "DELETE" && url.pathname.startsWith("/api/v1/fleet/instances/")) {
        deletes.push(url.search);
        if (!changed) {
          changed = true;
          change(decodeURIComponent(url.pathname.split("/").pop() ?? ""));
        }
      }
      return daemon.fetch(input, init);
    };
    return { fetch, deletes };
  }

  /** Renders the page with Tern 9B queued behind Plover 3B, which is ready. */
  async function queuedTern(daemon: FakeDaemon, fetch: FetchOf, user = userEvent.setup()) {
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    await renderModels(daemon, fetch);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    return user;
  }

  /** Makes the queued load ready, as the daemon does when the model loads before the cancel reaches it. */
  function turnReady(daemon: FakeDaemon, id: string): void {
    daemon.updateInstance("i-other", { state: "stopped" });
    daemon.updateInstance(id, {
      state: "ready",
      ready_at: "2026-01-01T00:05:00Z",
      replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "done" },
    });
  }

  afterEach(() => {
    vi.useRealTimers();
  });

  test("a Cancel that finds the model ready keeps it loaded, and says so", async () => {
    const daemon = libraryDaemon();
    const { fetch, deletes } = recordingDeletes(daemon, (id) => {
      daemon.updateInstance("i-other", { state: "stopped" });
      daemon.updateInstance(id, {
        state: "ready",
        ready_at: "2026-01-01T00:05:00Z",
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "done" },
      });
    });
    const user = await queuedTern(daemon, fetch);
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    expect(await screen.findByText("Tern 9B is loaded. The load was not canceled.")).toBeInTheDocument();
    expect(screen.queryByText("The load did not cancel.")).not.toBeInTheDocument();
    const id = daemon.instances.find((instance) => instance.model === tern.id)?.id;
    expect(daemon.instances.find((instance) => instance.model === tern.id)?.state).toBe("ready");
    expect(within(await rowOf("Tern 9B")).getByRole("button", { name: "Unload Tern 9B" })).toBeInTheDocument();
    // The query limits the stop to a queued load, so the ready model is kept.
    expect(deletes).toEqual(["?while=queued"]);
    expect(daemon.cancels).toEqual([id]);
  });

  test("a Cancel that finds the load started stops nothing, and Unload then stops it", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const daemon = libraryDaemon();
    const { fetch, deletes } = recordingDeletes(daemon, (id) => {
      daemon.updateInstance("i-other", { state: "stopped" });
      daemon.updateInstance(id, { state: "loading" });
    });
    const user = await queuedTern(daemon, fetch, userEvent.setup({ advanceTimers: vi.advanceTimersByTime }));
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    expect(
      await screen.findByText("Tern 9B is loading. The load was not canceled. To stop it, select Unload."),
    ).toBeInTheDocument();
    const id = daemon.instances.find((instance) => instance.model === tern.id)?.id;
    expect(daemon.cancels).toEqual([id]);
    // The row changed from Cancel to Unload just now. A press after the double-press time unloads.
    vi.advanceTimersByTime(600);
    await user.click(await within(await rowOf("Tern 9B")).findByRole("button", { name: "Unload Tern 9B" }));
    await waitFor(() => expect(daemon.stops).toHaveLength(2));
    // Unload sends the plain stop, with no query. The cancel stays the only limited one.
    expect(deletes).toEqual(["?while=queued", ""]);
    expect(daemon.cancels).toEqual([id]);
  });

  test("a Cancel that finds the unload started keeps the load, and says so", async () => {
    const daemon = libraryDaemon();
    const { fetch, deletes } = recordingDeletes(daemon, (id) => {
      daemon.updateInstance("i-other", { state: "stopping" });
      daemon.updateInstance(id, {
        replaces: { instance: "i-other", model: plover.id, model_name: plover.name, unload: "started" },
      });
    });
    const user = await queuedTern(daemon, fetch);
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    expect(
      await screen.findByText("Spork unloads Plover 3B, then loads Tern 9B. The load was not canceled."),
    ).toBeInTheDocument();
    // The query limits the stop to a queued load whose unload has not started. The daemon answers it and keeps the load.
    expect(deletes).toEqual(["?while=queued"]);
    const queued = daemon.instances.find((instance) => instance.model === tern.id);
    if (queued === undefined) {
      throw new Error("the fake daemon has no queued load of Tern 9B");
    }
    turnReady(daemon, queued.id);
    expect(await screen.findByText("Tern 9B is loaded. The load was not canceled.")).toBeInTheDocument();
    expect(screen.queryByText("The load did not cancel.")).not.toBeInTheDocument();
  });

  test("a Cancel that finds the load gone shows no failure, and the row offers Load again", async () => {
    const daemon = libraryDaemon();
    const { fetch } = recordingDeletes(daemon, (id) => {
      daemon.instances = daemon.instances.filter((instance) => instance.id !== id);
    });
    const user = await queuedTern(daemon, fetch);
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    await waitFor(async () =>
      expect(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" })).toBeInTheDocument(),
    );
    expect(screen.queryByText("The load did not cancel.")).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("an Unload of a ready model sends the plain stop, with no query and no cancel", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 0 })];
    const { fetch, deletes } = recordingDeletes(daemon, () => undefined);
    const user = userEvent.setup();
    await renderModels(daemon, fetch);
    await user.click(await within(await rowOf("Plover 3B")).findByRole("button", { name: "Unload Plover 3B" }));
    await waitFor(() => expect(daemon.stops).toEqual(["i-other"]));
    expect(deletes).toEqual([""]);
    expect(daemon.cancels).toEqual([]);
  });

  test("a second press on Cancel does not unload a model that turned ready", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const daemon = libraryDaemon();
    const { fetch } = recordingDeletes(daemon, (id) => turnReady(daemon, id));
    const user = await queuedTern(daemon, fetch, userEvent.setup({ advanceTimers: vi.advanceTimersByTime }));
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    const unload = await within(await rowOf("Tern 9B")).findByRole("button", { name: "Unload Tern 9B" });
    await user.click(unload);
    const id = daemon.instances.find((instance) => instance.model === tern.id)?.id;
    expect(daemon.stops).toEqual([id]);
    expect(daemon.cancels).toEqual([id]);
    expect(daemon.instances.find((instance) => instance.model === tern.id)?.state).toBe("ready");
  });

  test("a second press on Cancel by Enter does not unload a model that turned ready", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const daemon = libraryDaemon();
    const { fetch } = recordingDeletes(daemon, (id) => turnReady(daemon, id));
    const user = await queuedTern(daemon, fetch, userEvent.setup({ advanceTimers: vi.advanceTimersByTime }));
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    const unload = await within(await rowOf("Tern 9B")).findByRole("button", { name: "Unload Tern 9B" });
    unload.focus();
    await user.keyboard("{Enter}");
    const id = daemon.instances.find((instance) => instance.model === tern.id)?.id;
    expect(daemon.stops).toEqual([id]);
    expect(daemon.cancels).toEqual([id]);
    expect(daemon.instances.find((instance) => instance.model === tern.id)?.state).toBe("ready");
  });

  test("a repeated Enter on Unload does not unload, and the browser default is prevented", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const daemon = libraryDaemon();
    const { fetch } = recordingDeletes(daemon, (id) => turnReady(daemon, id));
    const user = await queuedTern(daemon, fetch, userEvent.setup({ advanceTimers: vi.advanceTimersByTime }));
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    const unload = await within(await rowOf("Tern 9B")).findByRole("button", { name: "Unload Tern 9B" });
    // fireEvent returns false when a handler called preventDefault.
    const dispatched = fireEvent.keyDown(unload, { key: "Enter", repeat: true });
    expect(dispatched).toBe(false);
    expect(daemon.stops).toHaveLength(1);
  });

  test("Unload works after the double-press time", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const daemon = libraryDaemon();
    const { fetch, deletes } = recordingDeletes(daemon, (id) => turnReady(daemon, id));
    const user = await queuedTern(daemon, fetch, userEvent.setup({ advanceTimers: vi.advanceTimersByTime }));
    await user.click(await screen.findByRole("button", { name: "Cancel the load of Tern 9B" }));
    const unload = await within(await rowOf("Tern 9B")).findByRole("button", { name: "Unload Tern 9B" });
    vi.advanceTimersByTime(600);
    await user.click(unload);
    await waitFor(() => expect(daemon.stops).toHaveLength(2));
    // The second DELETE is the plain stop, with no query, and the cancel is the only limited one.
    expect(deletes).toEqual(["?while=queued", ""]);
    expect(daemon.cancels).toHaveLength(1);
  });

  test("Unload of a row that never showed Cancel is not delayed", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 0 })];
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    await renderModels(daemon);
    await user.click(await within(await rowOf("Plover 3B")).findByRole("button", { name: "Unload Plover 3B" }));
    expect(daemon.stops).toEqual(["i-other"]);
    expect(daemon.cancels).toEqual([]);
  });
});

describe("the fit on the Models page", () => {
  test("the row shows the label of the list, and the open panel shows the fit", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    const fetch = withFit(daemon, (input, init) => {
      if (isListRequest(input, init)) return json(listOf("will_not_fit"));
      if (isVerdictRequest(input, init)) return json(verdictOf("will_not_fit", "smaller_model", "gpu_memory"));
      return null;
    });
    await renderModels(daemon, fetch);
    await waitFor(async () => expect(within(await rowOf("Demo Chat 1B")).getByText("Will not fit")).toBeInTheDocument());
    const panel = await openPanel(user, "Demo Chat 1B");
    expect(await within(panel).findByText("Spork expects this load to fail. You can still load it.")).toBeInTheDocument();
  });

  test("a changed setting updates the row label, and the row shows no stale label while it checks", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      const daemon = libraryDaemon();
      let release: () => void = () => undefined;
      const gate = new Promise<void>((resolve) => {
        release = resolve;
      });
      const fetch = withFit(daemon, async (input, init) => {
        if (isListRequest(input, init)) return json(listOf("fits"));
        if (isVerdictRequest(input, init)) {
          // The typed digits go into the saved context, so the new setting holds 2048.
          if (String(sentOptions(init).context).includes("2048")) {
            await gate;
            return json(verdictOf("will_not_fit", "smaller_model", "gpu_memory"));
          }
          return json(verdictOf("fits", null));
        }
        return null;
      });
      await renderModels(daemon, fetch);
      const row = await rowOf("Demo Chat 1B");
      await waitFor(() => expect(within(row).getByText("Fits")).toBeInTheDocument());
      const panel = await openPanel(user, "Demo Chat 1B");
      await openAdvanced(user, panel);
      // The verdict of the saved settings is on show: the row and the panel agree on it.
      await within(panel).findByText("Fits this machine with these settings.");
      const demoRow = await rowOf("Demo Chat 1B");
      await waitFor(() => expect(within(demoRow).getByText("Fits")).toBeInTheDocument());
      await user.type(within(panel).getByRole("textbox", { name: "Context length" }), "2048");
      // Inside the pause of the debounce: the old answer is still on show, and must not be the label.
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS / 2);
      expect(within(await rowOf("Demo Chat 1B")).queryByText("Fits")).not.toBeInTheDocument();
      expect(within(await rowOf("Demo Chat 1B")).queryByText("Will not fit")).not.toBeInTheDocument();
      // After the pause, the answer is on its way: still no label until it arrives.
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS * 2);
      expect(within(await rowOf("Demo Chat 1B")).queryByText("Fits")).not.toBeInTheDocument();
      release();
      await waitFor(() => expect(within(row).getByText("Will not fit")).toBeInTheDocument());
    } finally {
      vi.useRealTimers();
    }
  });
});


describe("the search and the page", () => {
  test("the search matches the name that the Engine column shows, as well as the identifier", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    daemon.engines = [
      { ...fakeEngine, id: "llamacpp", name: "llama.cpp" },
      { ...fakeEngine, id: "basalt", name: "Fake engine" },
    ];
    await renderModels(daemon);
    const table = await screen.findByRole("table", { name: LIST });
    const search = screen.getByRole("searchbox", { name: "Search models" });
    await user.type(search, "fake engine");
    await waitFor(() => expect(within(screen.getByRole("table", { name: LIST })).getAllByRole("row")).toHaveLength(2));
    expect(within(table).getByText("Plover 3B")).toBeInTheDocument();
    await user.clear(search);
    await user.type(search, "llama.cpp");
    expect(await screen.findByText("Showing 1 of 3")).toBeInTheDocument();
    expect(within(screen.getByRole("table", { name: LIST })).getByText("Tern 9B")).toBeInTheDocument();
  });

  test("a refused load of a model with an older failure gives the new reason, once, and points to no other place", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({ id: "i-bad", model: tern.id, model_name: tern.name, state: "failed",
        failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice: null } }),
    ];
    daemon.refuseStart = { status: 422, code: "launch_refused", message: "The engine refused a launch setting." };
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The engine refused a launch setting.");
    expect(alert).not.toHaveTextContent("The port was in use.");
    expect(alert).not.toHaveTextContent("The row has the cause");
    expect(within(alert).queryByRole("button", { name: "See why" })).not.toBeInTheDocument();
    expect(screen.getAllByRole("alert")).toHaveLength(1);
  });

  test("an opened panel scrolls to its top, at once, so its heading shows", async () => {
    const user = userEvent.setup();
    const spy = vi.fn();
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = spy;
    try {
      await renderModels(libraryDaemon());
      await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load settings of Tern 9B" }));
      const panel = await screen.findByRole("region", { name: "Tern 9B" });
      await waitFor(() => expect(spy).toHaveBeenCalledWith({ block: "start", behavior: "auto" }));
      expect(spy.mock.contexts).toContain(panel);
    } finally {
      Element.prototype.scrollIntoView = original;
    }
  });
});

describe("one place says why a load failed", () => {
  test("a refused load with the settings of the target open shows the reason in the panel, once", async () => {
    const daemon = libraryDaemon();
    daemon.endStops = true;
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    daemon.refuseStart = { status: 422, code: "launch_refused", message: "The engine refused a launch setting." };
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    await user.type(within(panel).getByRole("textbox", { name: "Context length" }), "4096");
    await user.click(within(panel).getByRole("button", { name: "Load" }));
    expect(await within(panel).findByText("The engine refused a launch setting.")).toBeInTheDocument();
    expect(screen.getAllByText(/The engine refused a launch setting\./)).toHaveLength(1);
    expect(daemon.stops).toEqual([]);
  });

  test("a refused Load again shows the reason once, in the panel, and unloads nothing", async () => {
    const daemon = libraryDaemon();
    daemon.endStops = true;
    daemon.instances = [
      fakeInstance({ id: "i-bad", model: tern.id, model_name: tern.name, state: "failed",
        failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice: null } }),
      fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" }),
    ];
    daemon.refuseStart = { status: 422, code: "launch_refused", message: "The engine refused a launch setting." };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "See why Tern 9B did not load" }));
    const panel = await screen.findByRole("region", { name: "Why Tern 9B did not load" });
    await user.click(within(panel).getByRole("button", { name: "Load again" }));
    const alert = await within(panel).findByRole("alert");
    expect(alert).toHaveTextContent("The engine refused a launch setting.");
    expect(screen.getAllByText(/The engine refused a launch setting\./)).toHaveLength(1);
    expect(daemon.stops).toEqual([]);
  });
});

describe("the one line of a load", () => {
  test("an unload after a load says nothing false", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const id = daemon.instances[0]?.id ?? "";
    act(() => {
      daemon.updateInstance(id, { state: "ready" });
    });
    await screen.findByText("Tern 9B is loaded.");
    act(() => {
      daemon.updateInstance(id, { state: "stopped", stopped_at: "2026-01-01T00:10:00Z", stop_reason: "idle" });
    });
    await waitFor(() => expect(screen.queryByText("Tern 9B is loaded.")).not.toBeInTheDocument());
    expect(screen.queryByText("Tern 9B did not load")).not.toBeInTheDocument();
  });

  test("a load that fails says the failure once", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const id = daemon.instances[0]?.id ?? "";
    act(() => {
      daemon.updateInstance(id, { state: "failed" });
    });
    expect(await screen.findByText("Tern 9B did not load")).toBeInTheDocument();
    expect(screen.getAllByText("Tern 9B did not load")).toHaveLength(1);
  });
});

describe("an accepted load", () => {
  test("closes only its own panel: another panel that is open keeps its text and the focus", async () => {
    const daemon = libraryDaemon();
    daemon.endStops = true;
    daemon.models = [...daemon.models, { ...tern, id: "gguf-heron-7b-5c6d7e8f", name: "Heron 7B", path: "/models/main/heron-7b.gguf" }];
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    const tern0 = await openPanel(user, "Tern 9B");
    await user.click(within(tern0).getByRole("button", { name: "Load" }));
    expect(await rowOf("Tern 9B")).toHaveTextContent("Waits for 1 reply of Plover 3B");

    const heron = await openPanel(user, "Heron 7B");
    await openAdvanced(user, heron);
    const context = within(heron).getByRole("textbox", { name: "Context length" });
    await user.type(context, "512");
    context.focus();

    // The daemon moves the queued load on. The panel of Heron keeps its text and its focus.
    act(() => {
      daemon.updateInstance(daemon.instances[0]?.id ?? "", { state: "starting" });
    });
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const still = screen.getByRole("region", { name: "Heron 7B" });
    expect(within(still).getByRole("textbox", { name: "Context length" })).toHaveValue("512");
    expect(within(still).getByRole("textbox", { name: "Context length" })).toHaveFocus();
  });

  test("keeps a panel of its own model that opened during the wait, with its text", async () => {
    const daemon = libraryDaemon();
    daemon.endStops = true;
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready", in_flight: 1 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    expect(await rowOf("Tern 9B")).toHaveTextContent("Waits for 1 reply of Plover 3B");

    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    await user.type(within(panel).getByRole("textbox", { name: "Context length" }), "512");

    // The daemon moves the queued load on: the panel keeps the edits that the person typed.
    act(() => {
      daemon.updateInstance(daemon.instances[0]?.id ?? "", { state: "starting" });
    });
    await waitFor(() => expect(within(screen.getByRole("region", { name: "Tern 9B" })).getByRole("textbox", { name: "Context length" })).toBeInTheDocument());
    const still = screen.getByRole("region", { name: "Tern 9B" });
    expect(within(still).getByRole("textbox", { name: "Context length" })).toHaveValue("512");
  });
});

describe("the row Load after a change of view", () => {
  test("the edits of a settings view that is no longer on screen are not sent", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({ id: "i-bad", model: tern.id, model_name: tern.name, state: "failed",
        failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice: null } }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    await user.type(within(panel).getByRole("textbox", { name: "Context length" }), "4096");
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "See why Tern 9B did not load" }));
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: tern.id }]));
  });
});

describe("the model folders", () => {
  test("shows the folders that Spork scans", async () => {
    const user = userEvent.setup();
    await renderModels();
    await openSection(user, "Model folders");
    expect(await screen.findByRole("textbox", { name: "Main folder" })).toHaveValue("/models/main");
    const list = screen.getByRole("list", { name: "Other folders" });
    expect(within(list).getByText("/models/more")).toBeInTheDocument();
  });

  test("adds a folder and reads the list of models again", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await openSection(user, "Model folders");
    await screen.findByRole("table", { name: LIST });
    const before = daemon.modelReads;
    await user.type(await screen.findByRole("textbox", { name: "Folder to add" }), " /models/new ");
    await user.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() =>
      expect(daemon.folderSaves).toEqual([{ dir: "/models/main", extra_dirs: ["/models/more", "/models/new"] }]),
    );
    expect(await within(screen.getByRole("list", { name: "Other folders" })).findByText("/models/new")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Folder to add" })).toHaveValue("");
    expect(await screen.findByText("Saved. Spork reads the new folders now.")).toBeInTheDocument();
    await waitFor(() => expect(daemon.modelReads).toBeGreaterThan(before));
  });

  test("removes a folder", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await openSection(user, "Model folders");
    await user.click(await screen.findByRole("button", { name: "Remove /models/more" }));
    await waitFor(() => expect(daemon.folderSaves).toEqual([{ dir: "/models/main", extra_dirs: [] }]));
    expect(await screen.findByText("No other folder is set.")).toBeInTheDocument();
  });

  test("shows a refused folder beside its field", async () => {
    const message = "Spork finds no folder at /models/nothing. Give the full path of a folder that exists on this machine.";
    const daemon = new FakeDaemon();
    daemon.refuseFolders = { status: 400, code: "folder_not_found", message, field: "extra_dirs" };
    const user = userEvent.setup();
    await renderModels(daemon);
    await openSection(user, "Model folders");
    const field = await screen.findByRole("textbox", { name: "Folder to add" });
    await user.type(field, "/models/nothing");
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(screen.queryByText("The model folders were not saved.")).not.toBeInTheDocument();
  });

  test("shows a refused main folder beside its field", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseFolders = { status: 400, code: "path_not_absolute", message: "models.dir is not a full path.", field: "dir" };
    const user = userEvent.setup();
    await renderModels(daemon);
    await openSection(user, "Model folders");
    const field = await screen.findByRole("textbox", { name: "Main folder" });
    await user.clear(field);
    await user.type(field, "models");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("models.dir is not a full path.")).toBeInTheDocument();
    expect(field).toHaveAttribute("aria-invalid", "true");
  });

  test("asks for a path before it sends an add", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await openSection(user, "Model folders");
    await screen.findByRole("textbox", { name: "Folder to add" });
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText("Type the full path of a folder.")).toBeInTheDocument();
    expect(daemon.folderSaves).toEqual([]);
  });

  test("scans again", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await openSection(user, "Model folders");
    await screen.findByRole("table", { name: LIST });
    const before = daemon.modelReads;
    await user.click(await screen.findByRole("button", { name: "Scan again" }));
    await waitFor(() => expect(daemon.modelReads).toBe(before + 1));
  });

  test("says when the daemon has no model folders", async () => {
    const daemon = new FakeDaemon();
    daemon.folderService = "off";
    await renderModels(daemon);
    expect(await screen.findByText("Model folders are not available")).toBeInTheDocument();
  });
});

describe("a JSON launch setting in a row", () => {
  test("a JSON setting works in the panel of a row, and an unchanged Load sends no options", async () => {
    const daemon = libraryDaemon();
    daemon.modelSettings = {
      ...daemon.modelSettings,
      settings: [
        ...daemon.modelSettings.settings,
        {
          key: "kernel-config", label: "Kernel config", help: "Kernel choices.", type: "json", group: "simple", unit: "",
          min: null, max: null, choices: [], default: null,
          json: {
            max_bytes: 1024, max_depth: 1, max_keys: 8, open: false, key_pattern: "", denied: [], scalars: false,
            value_pattern: "", value_no_double_dot: false,
            fields: [{ key: "mode", type: "choice", min: null, max: null, choices: ["fast", "safe"], max_len: 0, pattern: "" }],
          },
        },
      ],
      saved: { "kernel-config": '{"mode":"fast"}' },
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Tern 9B");
    await openAdvanced(user, panel);
    const area = within(panel).getByRole("textbox", { name: "Kernel config" });
    expect(area.tagName).toBe("TEXTAREA");
    expect(area).toHaveValue('{"mode":"fast"}');
    await user.click(within(panel).getByRole("button", { name: "Load" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "gguf-tern-9b-0a1b2c3d" }]));
    expect(daemon.starts[0]).not.toHaveProperty("options");
  });
});

describe("favorites, download rows, the disk line and Add a model", () => {
  test("a favorite is first, its star is pressed, and it keeps the focus after the press", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const star = await screen.findByRole("button", { name: "Favorite: Plover 3B" });
    await user.click(star);
    await waitFor(() => expect(screen.getByRole("button", { name: "Favorite: Plover 3B" })).toHaveFocus());
    expect(screen.getByRole("button", { name: "Favorite: Plover 3B" })).toHaveAttribute("aria-pressed", "true");
    const table = screen.getByRole("table", { name: LIST });
    expect(within(table).getAllByRole("rowheader")[0]).toHaveTextContent("Plover 3B");
    expect(JSON.parse(window.localStorage.getItem("spork.favorites") ?? "[]")).toEqual([plover.id]);
  });

  test("a download that runs is a row after the models, and its model in the same folder is not listed twice", async () => {
    const daemon = libraryDaemon();
    const folder = "/models/main/mapleworks--heron-7b-gguf--Q4_K_M";
    daemon.meta = { ...daemon.meta, features: [...daemon.meta.features, "hub", "downloads"] };
    daemon.hubDownloads = [
      fakeDownload({ id: "d-00000001", state: "running", folder, total_bytes: 4 * GB, done_bytes: GB }),
    ];
    daemon.models = [...daemon.models, { ...tern, id: "gguf-heron-partial", name: "Heron partial", path: `${folder}/heron.gguf` }];
    await renderModels(daemon);
    expect(await screen.findByRole("button", { name: "Pause mapleworks/heron-7b-gguf, Q4_K_M" })).toBeInTheDocument();
    expect(screen.queryByText("Heron partial")).not.toBeInTheDocument();
    expect(screen.getByText("Downloading")).toBeInTheDocument();
  });

  test("the disk line shows the size of the models, and the free space of the models disk when a sample has it", async () => {
    const daemon = libraryDaemon();
    daemon.vitals = [fakeVitals({ disks: [{ role: "models", free_bytes: 120 * GB, total_bytes: 500 * GB }] })];
    await renderModels(daemon);
    expect(await screen.findByText(/ of models\. .+ free\.$/)).toBeInTheDocument();
  });

  test("without a reading of the models disk, the disk line shows the size only", async () => {
    await renderModels(libraryDaemon());
    expect(await screen.findByText(/ of models\.$/)).toBeInTheDocument();
    expect(screen.queryByText(/free\./)).not.toBeInTheDocument();
  });

  test("Add a model is plain, and it is not in the empty library", async () => {
    await renderModels(libraryDaemon(), undefined, true);
    const add = await screen.findByRole("button", { name: "Add a model" });
    expect(add.className).not.toMatch(/primary/);
  });

  test("the empty library has no Add a model: its own action is there", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [];
    await renderModels(daemon, undefined, true);
    expect(await screen.findByText("No model is on this machine yet.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add a model" })).not.toBeInTheDocument();
  });
});

describe("the cancel question, the empty library with a download, the count and the finished download", () => {
  const HERON = "mapleworks/heron-7b-gguf, Q4_K_M";
  const HERON_FOLDER = "/models/main/mapleworks--heron-7b-gguf--Q4_K_M";

  function withDownloads(daemon: FakeDaemon, jobs: HubDownload[]): FakeDaemon {
    daemon.meta = { ...daemon.meta, features: [...daemon.meta.features, "hub", "downloads"] };
    daemon.hubDownloads = jobs;
    return daemon;
  }

  test("the cancel question is outside the table; keep gives the focus to the row menu; a cancel moves it to the search", async () => {
    const daemon = withDownloads(libraryDaemon(), [fakeDownload({ id: "d-00000001", state: "paused" })]);
    await renderModels(daemon);
    const user = userEvent.setup();
    const menu = await screen.findByRole("button", { name: "More actions for " + HERON });
    await user.click(menu);
    await user.click(await screen.findByRole("menuitem", { name: "Cancel download" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel this download?" });
    expect(dialog.closest("table")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "Keep the download" }));
    await waitFor(() => expect(menu).toHaveFocus());

    await user.click(menu);
    await user.click(await screen.findByRole("menuitem", { name: "Cancel download" }));
    const again = await screen.findByRole("alertdialog", { name: "Cancel this download?" });
    await user.click(within(again).getByRole("button", { name: "Cancel download" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "More actions for " + HERON })).not.toBeInTheDocument());
    await waitFor(() => expect(document.getElementById("models-search")).toHaveFocus());
    expect(daemon.downloadRequests.find((request) => request.route.endsWith("/cancel"))?.body).toEqual({ remove_files: false });
  });

  test("an empty library with a paused download keeps Add a model, and it leads to Discover", async () => {
    const daemon = withDownloads(new FakeDaemon(), [fakeDownload({ id: "d-00000001", state: "paused", folder: HERON_FOLDER })]);
    daemon.models = [];
    const { history } = await renderModels(daemon, undefined, true);
    expect(await screen.findByRole("button", { name: "More actions for " + HERON })).toBeInTheDocument();
    expect(screen.getByText("No model is on this machine yet.")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Add a model" }));
    expect(history.at(-1)).toBe("/models/discover");
  });

  test("a search that matches only a download counts that row on screen", async () => {
    const daemon = withDownloads(libraryDaemon(), [fakeDownload({ id: "d-00000001", state: "running", folder: HERON_FOLDER })]);
    await renderModels(daemon);
    const user = userEvent.setup();
    await user.type(await screen.findByRole("searchbox", { name: "Search models" }), "heron");
    expect(await screen.findByText("Showing 1 of 4")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "More actions for " + HERON })).toBeInTheDocument();
  });

  test("the search of downloads matches the repository and the choice with a space between them", async () => {
    const daemon = withDownloads(libraryDaemon(), [fakeDownload({ id: "d-00000005", state: "running", folder: HERON_FOLDER })]);
    await renderModels(daemon);
    const user = userEvent.setup();
    await user.type(await screen.findByRole("searchbox", { name: "Search models" }), "heron-7b-gguf q4_k_m");
    expect(await screen.findByRole("button", { name: "More actions for " + HERON })).toBeInTheDocument();
  });

  test("the search of downloads matches the name that the row shows, the word for a checkpoint", async () => {
    const daemon = withDownloads(libraryDaemon(), [
      fakeDownload({ id: "d-00000004", state: "running", kind: "checkpoint", label: "heron-7b", folder: "/models/main/mapleworks--heron-7b-gguf--checkpoint" }),
    ]);
    await renderModels(daemon);
    const user = userEvent.setup();
    await user.type(await screen.findByRole("searchbox", { name: "Search models" }), "whole checkpoint");
    expect(await screen.findByRole("button", { name: "More actions for mapleworks/heron-7b-gguf, Whole checkpoint" })).toBeInTheDocument();
  });

  test("a press that removes the first favorite moves its row down, and the focus stays on its star", async () => {
    // Two favorites: Plover, then Tern. Tern's press removes it, and its row moves to the end, after the other models.
    window.localStorage.setItem("spork.favorites", JSON.stringify([plover.id, tern.id]));
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const star = await screen.findByRole("button", { name: "Favorite: Tern 9B" });
    await user.click(star);
    await waitFor(() => expect(screen.getByRole("button", { name: "Favorite: Tern 9B" })).toHaveAttribute("aria-pressed", "false"));
    const table = screen.getByRole("table", { name: LIST });
    expect(within(table).getAllByRole("rowheader").at(-1)).toHaveTextContent("Tern 9B");
    await waitFor(() => expect(screen.getByRole("button", { name: "Favorite: Tern 9B" })).toHaveFocus());
  });

  test("while the list is read again after a download ends, an empty library shows the reading line, not its empty state", async () => {
    const daemon = withDownloads(new FakeDaemon(), [fakeDownload({ id: "d-00000001", state: "running", folder: HERON_FOLDER })]);
    daemon.models = [];
    let hold = false;
    const { fetch, release } = holding(daemon, (input) => hold && input.split("?")[0]?.endsWith("/api/v1/models") === true);
    await renderModels(daemon, fetch);
    expect(await screen.findByRole("button", { name: "More actions for " + HERON })).toBeInTheDocument();
    // The download ends: the model appears, and the list of models is held until the answer.
    hold = true;
    daemon.hubDownloads = [];
    daemon.models = [tern];
    act(() => {
      daemon.publish("hub.download.finished", { id: "d-00000001" });
    });
    await waitFor(() => expect(screen.queryByRole("button", { name: "More actions for " + HERON })).not.toBeInTheDocument());
    expect(screen.queryByText("No model is on this machine yet.")).not.toBeInTheDocument();
    expect(screen.getByText("Reading the list of models")).toBeInTheDocument();
    release();
    expect(await screen.findByRole("button", { name: "Load Tern 9B" })).toBeInTheDocument();
  });
});

/** Makes the page read the models again, as a refetch does. */
async function refetchModels() {
  await current?.api.queries.invalidateQueries();
}

/** The demo model's other sibling, listed beside it. Invented values. */
const otherDemo = { ...fakeModel, id: "demo-other", name: "Other Demo 3B", demo: false };

/** The advice of a failed load whose model is not in the list: no action, only the cause and the next step. */
const notListedAdvice = {
  code: "port_in_use", certain: true, cause: "Another program took the port.", next_step: "Load the model again.",
  action: "load_again", field_note: "", setting: "", harmless_lines: [],
};

describe("the running model, the unload rules and the notices of an instance", () => {
  test("the running model is a closed section, reads the engine log only while it is open, and shows Open Chat", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3,
        settings: { context: 4096 }, command_line: "fake-engine --context 4096",
      }),
    ];
    let logReads = 0;
    const fetch: FetchOf = (input, init) => {
      if (/\/log$/.test(new URL(input, "http://localhost").pathname)) {
        logReads += 1;
      }
      return daemon.fetch(input, init);
    };
    const user = userEvent.setup();
    await renderModels(daemon, fetch);
    const section = await screen.findByRole("button", { name: "Running model" });
    expect(section).toHaveAttribute("aria-expanded", "false");
    expect(logReads).toBe(0);

    await user.click(section);
    const region = screen.getByRole("group", { name: "Running model" });
    expect(await within(region).findByText("Launch settings")).toBeInTheDocument();
    expect(within(region).getByText("context")).toBeInTheDocument();
    expect(within(region).getByRole("link", { name: "Open Chat" })).toHaveAttribute("href", "/chat");
    expect(await within(region).findByRole("heading", { name: "Engine log" })).toBeInTheDocument();
    expect(logReads).toBeGreaterThan(0);
  });

  test("an empty running model says nothing is loaded", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    await user.click(await screen.findByRole("button", { name: "Running model" }));
    expect(await screen.findByText("Nothing is loaded.")).toBeInTheDocument();
  });

  test("a load of this page shows the ready notice above the table", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const id = daemon.instances[0]?.id ?? "";
    act(() => {
      daemon.updateInstance(id, { state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 });
    });
    expect(await screen.findByRole("status")).toHaveTextContent("Order up");
  });

  test("the ready notice has its literal twin with plain speech", async () => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const id = daemon.instances[0]?.id ?? "";
    act(() => {
      daemon.updateInstance(id, { state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 });
    });
    expect(await screen.findByRole("status")).toHaveTextContent("Model is ready");
  });

  test("an unload keeps the focus on the button of its row", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-tern", model: tern.id, model_name: tern.name, state: "ready", in_flight: 0 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    const row = await rowOf("Tern 9B");
    const unload = within(row).getByRole("button", { name: "Unload Tern 9B" });
    unload.focus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(daemon.stops).toEqual(["i-tern"]));
    daemon.updateInstance("i-tern", { state: "stopped" });
    await waitFor(() => expect(within(row).getByRole("button", { name: "Load Tern 9B" })).toHaveFocus());
  });

  test("the unload rules sit in a closed section, also with nothing loaded", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const rules = await screen.findByRole("button", { name: "When Spork unloads a model" });
    expect(rules).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("combobox", { name: "Unload when idle" })).not.toBeInTheDocument();
    await user.click(rules);
    expect(await screen.findByRole("combobox", { name: "Unload when idle" })).toBeVisible();
    const occurrences = (document.body.textContent ?? "").split("When Spork unloads a model").length - 1;
    expect(occurrences).toBe(1);
  });

  test("unload rules that cannot be read count one problem and open their section", async () => {
    const daemon = libraryDaemon();
    await renderModels(daemon, async (input, init) => {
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

  test("says what Spork unloaded by itself and why, above the rules", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        state: "stopped", stop_reason: "idle", ready_at: "2026-01-01T00:00:03Z", stopped_at: "2026-01-01T01:00:00Z",
      }),
    ];
    await renderModels(daemon);
    expect(
      await screen.findByText(/Spork unloaded Demo Chat 1B at .+ because no request reached it for the idle time\./),
    ).toBeInTheDocument();
  });

  test("says which model Spork loaded again after a failed load on demand", async () => {
    const daemon = libraryDaemon();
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
    await renderModels(daemon);
    expect(
      await screen.findByText(/Spork loaded Demo Chat 1B again at .+, because the load of Other Demo 3B on demand failed\./),
    ).toBeInTheDocument();
  });

  test("an unload that is not confirmed shows its notice above the table, and the row keeps Unload", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        state: "stopped",
        failure: { class: "", code: FailureStopFailed, message: "The engine did not stop.", log_tail: [], advice: null },
        stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
      }),
    ];
    await renderModels(daemon);
    expect(await screen.findByText("The unload is not confirmed.")).toBeInTheDocument();
    expect(screen.getByText("The engine did not stop.")).toBeInTheDocument();
    expect(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Unload Demo Chat 1B" })).toBeInTheDocument();
  });

  test("with no engine, the empty library points to Engines first", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [];
    daemon.engines = [];
    await renderModels(daemon);
    expect(await screen.findByText("No model is on this machine yet.")).toBeInTheDocument();
    expect(screen.getByText("Spork needs an engine first. Basalt is the recommended engine.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/models/engines");
  });

  test("with an engine and no model, the empty library points to Discover", async () => {
    const daemon = libraryDaemon();
    daemon.models = [];
    await renderModels(daemon);
    expect(await screen.findByText("No model is on this machine yet.")).toBeInTheDocument();
    expect(screen.getByText("Download a model from the catalog, or add a folder that already holds models.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Find a model" })).toHaveAttribute("href", "/models/discover");
  });

  test("a failed load whose model is not listed shows the cause and no action, above the table", async () => {
    const daemon = libraryDaemon();
    daemon.models = [otherDemo];
    daemon.instances = [
      fakeInstance({
        id: "i-test0009", state: "failed",
        failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice: notListedAdvice },
      }),
    ];
    await renderModels(daemon);
    expect(await screen.findByText("Another program took the port.")).toBeInTheDocument();
    expect(screen.getByText("Load the model again.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Load again/ })).not.toBeInTheDocument();

    daemon.models = [fakeModel, otherDemo];
    await refetchModels();
    expect(await screen.findByRole("button", { name: "See why Demo Chat 1B did not load" })).toBeInTheDocument();
    expect(screen.queryByText("Another program took the port.")).not.toBeInTheDocument();
  });

  test("saves the settings in the panel of a row, and the panel shows them when it opens again", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Demo Chat 1B");
    await openAdvanced(user, panel);
    const context = within(panel).getByRole("textbox", { name: "Context length" });
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(within(panel).getByRole("button", { name: "Save for this model" }));
    await waitFor(() => expect(daemon.settingsSaves).toEqual([{ model: "demo-chat", options: { context: 4096 } }]));
    expect(daemon.starts).toEqual([]);

    await user.click(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Load settings of Demo Chat 1B" }));
    const again = await openPanel(user, "Demo Chat 1B");
    await openAdvanced(user, again);
    expect(within(again).getByRole("textbox", { name: "Context length" })).toHaveValue("4096");
  });

  test("Advanced settings starts closed each time a panel opens", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const panel = await openPanel(user, "Demo Chat 1B");
    await openAdvanced(user, panel);
    await user.click(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Load settings of Demo Chat 1B" }));
    const again = await openPanel(user, "Demo Chat 1B");
    expect(await within(again).findByRole("button", { name: /^Advanced settings/ })).toHaveAttribute("aria-expanded", "false");
  });
});

describe("the fit and the panel of a row, ported from the Serve page", () => {
  /** The advice of a refused setting, as the daemon sends it. Invented values. */
  const settingAdvice = {
    code: "setting_refused", certain: true, cause: "The engine refused the launch setting context.",
    next_step: "Open the launch settings and load again.", action: "launch_settings", field_note: "FN-37",
    setting: "context", harmless_lines: [],
  } as FailureAdvice;

  /** A failed instance of the demo model, with the advice given. */
  function failedDemoWith(advice: FailureAdvice) {
    return fakeInstance({
      id: "i-test0009", state: "failed",
      failure: { class: "port_in_use", code: "load_failed", message: "The port was in use.", log_tail: [], advice },
    });
  }

  test("a late answer for older settings never replaces the answer for the newer settings", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      const daemon = libraryDaemon();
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
      await renderModels(daemon, fetch);
      const panel = await openPanel(user, "Demo Chat 1B");
      await openAdvanced(user, panel);
      const box = within(panel).getByRole("textbox", { name: "Context length" });
      await within(panel).findByText("Fits this machine with these settings.");

      await user.clear(box);
      await user.type(box, "2048");
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      await waitFor(() => expect(sent).toContain(JSON.stringify({ context: 2048 })));
      // The request for these settings is on its way: the page shows that it checks, not the old verdict.
      expect(within(panel).getByText("Checking…")).toBeInTheDocument();
      expect(await rowOf("Demo Chat 1B")).not.toHaveTextContent("Will not fit");

      await user.clear(box);
      await user.type(box, "4096");
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      await within(panel).findByText("This load may fail.");

      releaseOld();
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      expect(within(panel).getByText("This load may fail.")).toBeInTheDocument();
      expect(within(panel).queryByText("This load needs more memory than the machine has.")).not.toBeInTheDocument();
      expect(within(panel).queryByText("Checking…")).not.toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  test("saving or clearing the settings asks for the verdict and the list again", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      const daemon = libraryDaemon();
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
      await renderModels(daemon, fetch);
      const panel = await openPanel(user, "Demo Chat 1B");
      await openAdvanced(user, panel);
      const box = within(panel).getByRole("textbox", { name: "Context length" });
      await within(panel).findByText("Fits this machine with these settings.");

      await user.clear(box);
      await user.type(box, "4096");
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      await within(panel).findByText("This load needs more memory than the machine has.");

      // Save: the form now holds the saved settings, so it sends {} again. Its verdict must be asked again.
      nextLabel = "tight";
      const readsBeforeSave = listReads;
      await user.click(within(panel).getByRole("button", { name: "Save for this model" }));
      await waitFor(() => expect(sent.filter((options) => options === "{}")).toHaveLength(2));
      await within(panel).findByText("This load may fail.");
      expect(listReads).toBeGreaterThan(readsBeforeSave);

      // Clear: the form is back at the defaults, so it sends {} again, and the new verdict is asked again.
      nextLabel = "fits";
      const readsBeforeClear = listReads;
      await user.click(await within(panel).findByRole("button", { name: "Clear saved settings" }));
      await waitFor(() => expect(sent.filter((options) => options === "{}")).toHaveLength(3));
      await within(panel).findByText("Fits this machine with these settings.");
      expect(listReads).toBeGreaterThan(readsBeforeClear);
    } finally {
      vi.useRealTimers();
    }
  });

  test("a verdict that keeps settling is asked for at most six times", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      const daemon = libraryDaemon();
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
      await renderModels(daemon, fetch);
      const panel = await openPanel(user, "Demo Chat 1B");
      await vi.advanceTimersByTimeAsync(FIT_DEBOUNCE_MS);
      await waitFor(() => expect(verdictReads).toBe(1));
      // Each settling answer schedules the next ask, FIT_SETTLING_MS later, until the sixth answer.
      for (let step = 0; step < 10; step += 1) {
        await vi.advanceTimersByTimeAsync(FIT_SETTLING_MS);
      }
      expect(verdictReads).toBe(6);
      expect(within(panel).getByText("Spork has no fresh memory reading yet. Open this row again in a moment.")).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  test("a list that is unavailable for the model shows no label and no error", async () => {
    const daemon = libraryDaemon();
    const fetch = withFit(daemon, (input, init) =>
      isListRequest(input, init)
        ? json({ models: [{ model: "demo-chat", label: null, unavailable: "machine_settling" }], truncated: false, basis: null })
        : null,
    );
    await renderModels(daemon, fetch);
    const row = await rowOf("Demo Chat 1B");
    expect(row).not.toHaveTextContent(/Fits|Tight|Will not fit|Streams from disk/);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("one panel is open at a time, and a panel that closes drops its edits", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const panel = await openPanel(user, "Demo Chat 1B");
    await openAdvanced(user, panel);
    await user.type(within(panel).getByRole("textbox", { name: "Context length" }), "2048");
    await openPanel(user, "Tern 9B");
    expect(screen.queryByRole("region", { name: "Demo Chat 1B" })).not.toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "Tern 9B" })).toBeVisible();

    const again = await openPanel(user, "Demo Chat 1B");
    await openAdvanced(user, again);
    expect(within(again).getByRole("textbox", { name: "Context length" })).toHaveValue("");
  });

  test("a Load with Advanced settings closed opens them when the daemon refuses a field", async () => {
    const daemon = libraryDaemon();
    daemon.refuseStart = {
      status: 400,
      code: "option_value_invalid",
      message: "The engine cannot start with these launch settings.",
      detail: { key: "context", problems: [{ code: "option_value_invalid", key: "context", message: "Too small for this engine." }] },
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Demo Chat 1B");
    const advanced = within(panel).getByRole("button", { name: /^Advanced settings/ });
    expect(advanced).toHaveAttribute("aria-expanded", "false");
    await user.click(within(panel).getByRole("button", { name: "Load" }));
    await waitFor(() => expect(advanced).toHaveAttribute("aria-expanded", "true"));
    expect(advanced).toHaveTextContent("1 to fix");
    expect(within(panel).getByRole("textbox", { name: "Context length" })).toHaveAttribute("aria-invalid", "true");
  });

  test("a refusal with advice shows its next step in the panel", async () => {
    const daemon = libraryDaemon();
    daemon.refuseStart = {
      status: 422, code: "launch_refused", message: "The engine refused a launch setting.",
      detail: { advice: settingAdvice },
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Demo Chat 1B");
    await user.click(within(panel).getByRole("button", { name: "Load" }));
    const alert = await within(panel).findByRole("alert");
    expect(
      within(alert).getByText("The engine refused the launch setting context. Next step: Open the launch settings and load again."),
    ).toBeInTheDocument();
    expect(within(alert).queryByText("The engine refused a launch setting.")).not.toBeInTheDocument();
  });

  test("a malformed detail.advice gives today's refusal message", async () => {
    const daemon = libraryDaemon();
    daemon.refuseStart = {
      status: 422, code: "launch_refused", message: "The engine refused a launch setting.",
      detail: { advice: { code: 7 } },
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    const panel = await openPanel(user, "Demo Chat 1B");
    await user.click(within(panel).getByRole("button", { name: "Load" }));
    const alert = await within(panel).findByRole("alert");
    expect(within(alert).getByText("The engine refused a launch setting.")).toBeInTheDocument();
  });

  test("Open launch settings of a failed load opens the settings of its row", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [failedDemoWith(settingAdvice)];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "See why Demo Chat 1B did not load" }));
    const failure = await screen.findByRole("region", { name: "Why Demo Chat 1B did not load" });
    await user.click(within(failure).getByRole("button", { name: "Open launch settings" }));
    const settings = await screen.findByRole("region", { name: "Demo Chat 1B" });
    expect(await within(settings).findByRole("button", { name: /^Advanced settings/ })).toBeInTheDocument();
    // The focus goes to the heading of the panel, which stays: the control that was pressed has left the panel.
    await waitFor(() => expect(within(settings).getByRole("heading", { level: 2, name: "Demo Chat 1B" })).toHaveFocus());
  });
});

describe("the focus of a panel while its settings are read", () => {
  test("the Load of a panel keeps the focus when its settings arrive", async () => {
    const daemon = libraryDaemon();
    const hold = holding(daemon, (input, init) => (init.method ?? "GET") === "GET" && /\/models\/[^/]+\/settings$/.test(input));
    const user = userEvent.setup();
    await renderModels(daemon, hold.fetch);
    await user.click(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Load settings of Demo Chat 1B" }));
    const panel = await screen.findByRole("region", { name: "Demo Chat 1B" });
    const bare = await within(panel).findByRole("button", { name: "Load" });
    bare.focus();
    expect(bare).toHaveFocus();

    hold.release();
    expect(await within(panel).findByRole("button", { name: /^Advanced settings/ })).toBeInTheDocument();
    expect(within(panel).getByRole("button", { name: "Load" })).toHaveFocus();
  });
});

describe("the notices of the library and of an instance", () => {
  test("a library of only draft models says so above the table, and lists the drafts", async () => {
    const daemon = libraryDaemon();
    daemon.models = [kestrel];
    await renderModels(daemon);
    expect(
      await screen.findByText("Spork found only draft models. A draft model runs only beside another model, so it does not load alone."),
    ).toBeInTheDocument();
    expect(await rowOf("Kestrel Draft 0.5B")).toBeInTheDocument();
  });

  test("a stop that was not ordered and that did not fail says the model is not running", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        state: "stopped",
        failure: { class: "engine", code: "engine_exited", message: "The engine stopped by itself.", log_tail: [], advice: null },
      }),
    ];
    await renderModels(daemon);
    expect(await screen.findByText("The model is not running.")).toBeInTheDocument();
    expect(screen.getByText("The engine stopped by itself.")).toBeInTheDocument();
  });
});

describe("the fit of a row without a verdict route, and the verdict of the open panel", () => {
  test("a daemon without the fit route shows no label and no error", async () => {
    await renderModels(libraryDaemon());
    const row = await rowOf("Demo Chat 1B");
    expect(row).not.toHaveTextContent(/Fits|Tight|Will not fit|Streams from disk/);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("the open panel asks for its verdict with the form's settings, and Load stays enabled", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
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
    await renderModels(daemon, fetch);
    const panel = await openPanel(user, "Demo Chat 1B");
    await openAdvanced(user, panel);
    await within(panel).findByText(/Spork expects this load to fail/);
    expect(within(panel).getByRole("button", { name: "Load" })).toBeEnabled();
    expect(sent[0]).toEqual({});

    const box = within(panel).getByRole("textbox", { name: "Context length" });
    await user.clear(box);
    await user.type(box, "4096");
    await waitFor(() => expect(sent.at(-1)).toEqual({ context: 4096 }));
    expect(within(panel).getByRole("button", { name: "Load" })).toBeEnabled();
  });
});

describe("an unload that the daemon refuses", () => {
  test("shows its notice above the table, and the row keeps its Unload", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-tern", model: tern.id, model_name: tern.name, state: "ready", in_flight: 0 })];
    const fetch: FetchOf = async (input, init) => {
      if ((init.method ?? "GET") === "DELETE" && /\/fleet\/instances\//.test(input)) {
        const body = { error: { code: "internal", message: "The engine did not answer the stop.", detail: {} } };
        return new Response(JSON.stringify(body), { status: 500, headers: { "Content-Type": "application/json" } });
      }
      return daemon.fetch(input, init);
    };
    const user = userEvent.setup();
    await renderModels(daemon, fetch);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Unload Tern 9B" }));
    expect(await screen.findByText("The model did not unload.")).toBeInTheDocument();
    expect(screen.getByText("The engine did not answer the stop.")).toBeInTheDocument();
    expect(within(await rowOf("Tern 9B")).getByRole("button", { name: "Unload Tern 9B" })).toBeInTheDocument();
  });
});

describe("the unload and the reads of the running model", () => {
  test("a running model with no row keeps its Unload in view, and it still asks about a running request", async () => {
    const daemon = libraryDaemon();
    daemon.models = [tern, plover];
    daemon.instances = [fakeInstance({ state: "ready", in_flight: 0 })];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: "Unload" }));
    await waitFor(() => expect(daemon.stops).toEqual([daemon.instances[0]?.id]));
  });

  test("a failed read of the fleet shows its notice above the table, with Try again", async () => {
    const daemon = libraryDaemon();
    const fetch: FetchOf = async (input, init) => {
      if ((init.method ?? "GET") === "GET" && new URL(input, "http://localhost").pathname === "/api/v1/fleet") {
        const body = { error: { code: "internal", message: "The fleet could not be read.", detail: {} } };
        return new Response(JSON.stringify(body), { status: 500, headers: { "Content-Type": "application/json" } });
      }
      return daemon.fetch(input, init);
    };
    await renderModels(daemon, fetch);
    expect(await screen.findByText("The running model could not be read.")).toBeInTheDocument();
    expect(screen.getByText("The fleet could not be read.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  test("the engine log of a failed load dims its harmless lines, and the note names them", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-test0009",
        state: "failed",
        failure: {
          class: "out_of_memory", code: "load_failed", message: "The engine ran out of memory.",
          log_tail: ["expected start line", "cudamalloc failed"],
          advice: {
            code: "gpu_memory", certain: true, cause: "The model did not fit.", next_step: "Load a smaller variant.",
            action: "launch_settings", field_note: "", setting: "", harmless_lines: [0],
          },
        },
      }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "See why Demo Chat 1B did not load" }));
    await screen.findByRole("region", { name: "Why Demo Chat 1B did not load" });
    const dimmed = String(logStyles.dimmed);
    expect(screen.getByText("expected start line").className).toContain(dimmed);
    expect(screen.getByText("cudamalloc failed").className).not.toContain(dimmed);
    const note = screen.getByText("The dimmed lines are expected at the start of the engine. They are not the cause.");
    expect(screen.getByLabelText("Engine log")).toHaveAttribute("aria-describedby", note.id);
  });
});

describe("an engine process that Spork left running", () => {
  const title = "A process may still hold GPU memory.";
  // The messages are the wording of the fleet, with invented numbers. One for each reason.
  const unproven =
    "Spork left the process 5102 (python) running, because it has no proof that this is the engine that it started. It can still hold GPU memory. If it is the engine, end it with this command: kill 5102";
  const unchecked =
    "Spork left the process 5102 (python) running, because it could not check which program runs there. It can still hold GPU memory. If it is the engine, end it with this command: kill 5102";
  const otherProgram =
    "Spork left the process 5102 (python) running, because another program than the engine that it started runs there. It can still hold GPU memory. If it is the engine, end it with this command: kill 5102";
  const left = (overrides: Partial<Instance> = {}) =>
    fakeInstance({
      id: "i-left0001", state: "stopped", pid: 5101, port: 41999,
      failure: { class: "unknown", code: "left_running", message: unproven, log_tail: [], advice: null },
      ...overrides,
    });

  test("no left process shows no notice", async () => {
    await renderModels(libraryDaemon());
    expect(await rowOf("Demo Chat 1B")).toBeInTheDocument();
    expect(screen.queryByText(title)).not.toBeInTheDocument();
  });

  test("one left process names its model, engine and port, shows the message, and drops the old title", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [left()];
    await renderModels(daemon);
    const group = await screen.findByRole("group", { name: "Demo Chat 1B: a process may still hold GPU memory." });
    expect(within(group).getByText(title)).toBeInTheDocument();
    expect(within(group).getByText("Spork did not stop a process from an earlier run of this model.")).toBeInTheDocument();
    expect(within(group).getByText("Demo Chat 1B · Fake engine · port 41999")).toBeInTheDocument();
    expect(within(group).getByText(unproven)).toBeInTheDocument();
    expect(within(group).getByText(/The troubleshooting page has the full steps, under "A process was left running"./)).toBeInTheDocument();
    expect(screen.queryByText("The model is not running.")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unload" })).not.toBeInTheDocument();
    const row = await rowOf("Demo Chat 1B");
    expect(within(row).getByText("Load")).toBeInTheDocument();
    expect(within(row).queryByText("Unload")).not.toBeInTheDocument();
  });

  test("a left process shows while another model is ready", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({ id: "i-plover", model: plover.id, model_name: plover.name, state: "ready" }),
      left(),
    ];
    await renderModels(daemon);
    expect(await screen.findByRole("group", { name: "Demo Chat 1B: a process may still hold GPU memory." })).toBeInTheDocument();
    expect(screen.getByText("Demo Chat 1B · Fake engine · port 41999")).toBeInTheDocument();
  });

  test("two left processes of two models are both named, each group with its own name", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      left(),
      left({
        id: "i-left0002", model: plover.id, model_name: plover.name, pid: 5201, port: 42000,
        failure: { class: "unknown", code: "left_running", message: otherProgram, log_tail: [], advice: null },
      }),
    ];
    await renderModels(daemon);
    const first = await screen.findByRole("group", { name: "Demo Chat 1B: a process may still hold GPU memory." });
    const second = await screen.findByRole("group", { name: `${plover.name}: a process may still hold GPU memory.` });
    expect(first).not.toBe(second);
    expect(within(first).getByText(unproven)).toBeInTheDocument();
    expect(within(second).getByText(otherProgram)).toBeInTheDocument();
    expect(screen.getAllByRole("group", { name: /a process may still hold GPU memory/ })).toHaveLength(2);
  });

  test("the message names the process to end, not the process ID of the record", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      left({
        pid: 5101,
        failure: {
          class: "unknown", code: "left_running", log_tail: [], advice: null,
          message: "Spork left the processes 5102 (python), 5103 (python) running, because it has no proof that this is the engine that it started. They can still hold GPU memory. If they belong to the engine, end them with this command: kill 5102 5103",
        },
      }),
    ];
    await renderModels(daemon);
    const group = await screen.findByRole("group", { name: "Demo Chat 1B: a process may still hold GPU memory." });
    expect(within(group).getByText(/kill 5102 5103$/)).toBeInTheDocument();
    expect(within(group).queryByText(/Process ID 5101/)).not.toBeInTheDocument();
    expect(within(group).queryByText(/kill 5101/)).not.toBeInTheDocument();
  });

  test.each([
    ["no proof", () => unproven],
    ["the program could not be checked", () => unchecked],
    ["another program runs there", () => otherProgram],
  ])("the message of the case %s is shown word for word", async (_case, message) => {
    const daemon = libraryDaemon();
    daemon.instances = [left({ failure: { class: "unknown", code: "left_running", message: message(), log_tail: [], advice: null } })];
    await renderModels(daemon);
    const group = await screen.findByRole("group", { name: "Demo Chat 1B: a process may still hold GPU memory." });
    expect(within(group).getByText(message())).toBeInTheDocument();
  });

  test("an empty message shows the process ID of the record as a fallback", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [left({ failure: { class: "unknown", code: "left_running", message: "", log_tail: [], advice: null } })];
    await renderModels(daemon);
    const group = await screen.findByRole("group", { name: "Demo Chat 1B: a process may still hold GPU memory." });
    expect(within(group).getByText("Process ID 5101")).toBeInTheDocument();
    expect(within(group).queryByText(/kill /)).not.toBeInTheDocument();
  });

  test("the message is shown as text, so markup in it stays characters", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [left({ failure: { class: "unknown", code: "left_running", message: "Spork left <b>bold</b> running.", log_tail: [], advice: null } })];
    await renderModels(daemon);
    const group = await screen.findByRole("group", { name: "Demo Chat 1B: a process may still hold GPU memory." });
    expect(within(group).getByText("Spork left <b>bold</b> running.")).toBeInTheDocument();
    expect(group.querySelector("b")).toBeNull();
  });

  test("the notice goes when the record is gone", async () => {
    const daemon = libraryDaemon();
    const instance = left();
    daemon.instances = [instance];
    await renderModels(daemon);
    expect(await screen.findByRole("group", { name: "Demo Chat 1B: a process may still hold GPU memory." })).toBeInTheDocument();
    daemon.instances = [];
    act(() => {
      daemon.publish(TopicFleetInstance, instance);
    });
    await waitFor(() => expect(screen.queryByText(title)).not.toBeInTheDocument());
  });

  test("the notice is not a live region, so a refresh does not announce it again", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [left()];
    await renderModels(daemon);
    const group = await screen.findByRole("group", { name: "Demo Chat 1B: a process may still hold GPU memory." });
    expect(within(group).queryByRole("alert")).not.toBeInTheDocument();
    expect(within(group).queryByRole("status")).not.toBeInTheDocument();
    expect(group.closest("[aria-live]")).toBeNull();
  });
});

describe("the fit list waits for the fleet", () => {
  test("asks for the fit list once, after the fleet is read", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ state: "starting" })];
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    let lists = 0;
    const fetch: FetchOf = async (input, init) => {
      if (isListRequest(input, init)) {
        lists += 1;
        return json(listOf("will_not_fit"));
      }
      if (input.endsWith("/fleet")) {
        await gate;
      }
      return daemon.fetch(input, init);
    };
    await renderModels(daemon, fetch);
    const row = await rowOf("Demo Chat 1B");
    expect(lists).toBe(0);
    release();
    await waitFor(() => expect(within(row).getByText("Will not fit")).toBeInTheDocument());
    expect(lists).toBe(1);
  });

  test("a fleet that cannot be read still gives the labels", async () => {
    const daemon = libraryDaemon();
    const fetch: FetchOf = async (input, init) => {
      if (isListRequest(input, init)) {
        return json(listOf("will_not_fit"));
      }
      if (input.endsWith("/fleet")) {
        return new Response(JSON.stringify({ code: "internal_error", message: "The fleet could not be read." }), {
          status: 500,
          headers: { "Content-Type": "application/json" },
        });
      }
      return daemon.fetch(input, init);
    };
    await renderModels(daemon, fetch);
    const row = await rowOf("Demo Chat 1B");
    await waitFor(() => expect(within(row).getByText("Will not fit")).toBeInTheDocument());
  });
});

describe("the fit list after a failed fleet read", () => {
  test("a fleet read that is tried again keeps the labels and asks for no list while it is held", async () => {
    const daemon = libraryDaemon();
    let fleetReads = 0;
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    let lists = 0;
    const fetch: FetchOf = async (input, init) => {
      if (isListRequest(input, init)) {
        lists += 1;
        return json(listOf("will_not_fit"));
      }
      if (input.endsWith("/fleet")) {
        fleetReads += 1;
        if (fleetReads === 1) {
          return new Response(JSON.stringify({ code: "internal_error", message: "The fleet could not be read." }), {
            status: 500,
            headers: { "Content-Type": "application/json" },
          });
        }
        await gate;
      }
      return daemon.fetch(input, init);
    };
    await renderModels(daemon, fetch);
    const row = await rowOf("Demo Chat 1B");
    await waitFor(() => expect(within(row).getByText("Will not fit")).toBeInTheDocument());
    expect(lists).toBe(1);

    // Not awaited: the refetch waits for the held answer.
    act(() => {
      void current?.api.queries.invalidateQueries({ queryKey: queryKeys.fleet });
    });
    await waitFor(() => expect(fleetReads).toBe(2));
    expect(within(await rowOf("Demo Chat 1B")).getByText("Will not fit")).toBeInTheDocument();
    expect(lists).toBe(1);

    release();
    await waitFor(() => expect(fleetReads).toBe(2));
    expect(within(await rowOf("Demo Chat 1B")).getByText("Will not fit")).toBeInTheDocument();
    expect(lists).toBe(1);
  });
});

/** Confirms the stop of a stuck instance: the field goes, as the daemon does, and the page is told. */
function confirmStop(daemon: FakeDaemon, id: string): void {
  const index = daemon.instances.findIndex((instance) => instance.id === id);
  const old = daemon.instances[index];
  if (old === undefined) {
    throw new Error(`The fake daemon has no instance ${id}.`);
  }
  const cleared: Instance = { ...old, failure: null };
  delete cleared.stop_unconfirmed;
  daemon.instances[index] = cleared;
  daemon.updateInstance(id, {});
}

describe("an unload that is not confirmed, on the Models page", () => {
  const notice = "The unload is not confirmed.";
  const message = "Spork could not confirm that the engine has ended: the stop timed out.";
  const retry = "Unload Demo Chat 1B again";
  const stuckInstance = (state: "stopped" | "failed", retrying = false) =>
    fakeInstance({
      id: "i-stuck",
      state,
      failure: { class: "", code: FailureStopFailed, message, log_tail: [], advice: null },
      stop_unconfirmed: { retrying, message },
    });

  test("a stopped stuck model shows the notice once, and its row offers Unload", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    await renderModels(daemon);
    expect(await screen.findByText(notice)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: retry })).toBeInTheDocument();
    expect(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Unload Demo Chat 1B" })).toBeInTheDocument();
  });

  test("a failed stuck model gets Unload too", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("failed")];
    await renderModels(daemon);
    expect(await screen.findByText(notice)).toBeInTheDocument();
    expect(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Unload Demo Chat 1B" })).toBeInTheDocument();
  });

  test("the message shows once, though the failure of the instance has the same words", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    await renderModels(daemon);
    await screen.findByText(notice);
    expect(document.body.textContent?.split(message).length).toBe(2);
  });

  test("an unlisted model whose only failure is the stop shows the notice once", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-ghost",
        model: "ghost",
        model_name: "Ghost 1B",
        state: "failed",
        failure: { class: "", code: FailureStopFailed, message, log_tail: [], advice: null },
        stop_unconfirmed: { retrying: false, message },
      }),
    ];
    await renderModels(daemon);
    expect(await screen.findByText(notice)).toBeInTheDocument();
    expect(document.body.textContent?.split(message).length).toBe(2);
  });

  test("an unlisted model whose load failed keeps its advice beside the notice", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-ghost",
        model: "ghost",
        model_name: "Ghost 1B",
        state: "failed",
        failure: { class: "out_of_memory", code: "load_failed", message: "The pretend model does not fit.", log_tail: [], advice: null },
        stop_unconfirmed: { retrying: false, message },
      }),
    ];
    await renderModels(daemon);
    expect(await screen.findByText(notice)).toBeInTheDocument();
    expect(screen.getByText("The model did not load.")).toBeInTheDocument();
  });

  test("Unload again sends one DELETE for the instance", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: retry }));
    await waitFor(() => expect(daemon.stops).toEqual(["i-stuck"]));
  });

  test("while a try runs, the button is busy and sends no second request", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped", true)];
    const user = userEvent.setup();
    await renderModels(daemon);
    const button = await screen.findByRole("button", { name: retry });
    expect(button).toHaveAttribute("aria-busy", "true");
    await user.click(button);
    expect(daemon.stops).toEqual([]);
  });

  test("Load on the other rows stays on", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    await renderModels(daemon);
    expect(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" })).toBeEnabled();
  });

  test("after the stop is confirmed, the notice goes", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: retry }));
    await waitFor(() => expect(daemon.stops).toEqual(["i-stuck"]));
    act(() => confirmStop(daemon, "i-stuck"));
    await waitFor(() => expect(screen.queryByText(notice)).not.toBeInTheDocument());
  });

  test("a refusal that names the stuck model goes when that model's stop is confirmed", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    daemon.refuseStart = { status: 409, code: "busy", message: "Invented.", detail: { instance: "i-stuck", reason: "stop_unconfirmed" } };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    expect(await screen.findByText(/could not confirm that Demo Chat 1B was unloaded/)).toBeInTheDocument();
    act(() => {
      daemon.refuseStart = null;
      confirmStop(daemon, "i-stuck");
    });
    // The row offers Load again: the fleet update has arrived. Then no refusal is left.
    await waitFor(async () => expect(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Load Demo Chat 1B" })).toBeInTheDocument());
    expect(screen.queryByText("Invented.")).not.toBeInTheDocument();
    expect(screen.queryByText(translate("serve.failed.load", false))).not.toBeInTheDocument();
  });

  test("a refusal for a busy instance goes when that instance ends", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    daemon.refuseStart = { status: 409, code: "busy", message: "Invented.", detail: { instance: "i-other" } };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    expect(await screen.findByText(translate("serve.oneAtATime", false))).toBeInTheDocument();
    act(() => {
      daemon.refuseStart = null;
      daemon.updateInstance("i-other", { state: "stopped", failure: null, stopped_at: "2026-01-01T00:10:00Z" });
    });
    await waitFor(async () => expect(within(await rowOf("Plover 3B")).getByRole("button", { name: "Load Plover 3B" })).toBeInTheDocument());
    expect(screen.queryByText(translate("serve.oneAtATime", false))).not.toBeInTheDocument();
    expect(screen.queryByText("Invented.")).not.toBeInTheDocument();
    expect(screen.queryByText(translate("serve.failed.load", false))).not.toBeInTheDocument();
  });

  test("a refusal whose instance had ended before the answer stays", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-gone", model: plover.id, model_name: plover.name, state: "stopped", failure: null })];
    daemon.refuseStart = { status: 409, code: "busy", message: "Invented.", detail: { instance: "i-gone" } };
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    expect(await screen.findByText("Invented.")).toBeInTheDocument();
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.getByText("Invented.")).toBeInTheDocument();
  });

  test("a refusal left by a page that was closed goes once its stop is confirmed", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ id: "i-other", model: plover.id, model_name: plover.name, state: "ready" })];
    daemon.refuseStart = { status: 409, code: "busy", message: "Invented.", detail: { instance: "i-other" } };
    const user = userEvent.setup();
    const first = await renderModels(daemon);
    const api = current;
    if (api === null) {
      throw new Error("the API is not started");
    }
    await user.click(within(await rowOf("Tern 9B")).getByRole("button", { name: "Load Tern 9B" }));
    expect(await screen.findByText(translate("serve.oneAtATime", false))).toBeInTheDocument();
    first.unmount();
    act(() => {
      daemon.refuseStart = null;
      daemon.updateInstance("i-other", { state: "stopped", failure: null, stopped_at: "2026-01-01T00:10:00Z" });
    });
    // The fleet of the API now holds the stop: the page that mounts again reads it first.
    await api.api.queries.refetchQueries({ queryKey: queryKeys.fleet, type: "all" });
    // The same API and its mutation cache: the page mounts again and still has the refusal.
    const { hook } = memoryLocation({ path: "/models", record: true });
    render(
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={api.api}>
            <Models />
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    await waitFor(async () => expect(within(await rowOf("Plover 3B")).getByRole("button", { name: "Load Plover 3B" })).toBeInTheDocument());
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByText(translate("serve.oneAtATime", false))).not.toBeInTheDocument();
    expect(screen.queryByText("Invented.")).not.toBeInTheDocument();
  });

  test("Unload on a failed stuck row sends the DELETE of that instance", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("failed")];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Unload Demo Chat 1B" }));
    await waitFor(() => expect(daemon.stops).toEqual(["i-stuck"]));
  });

  test("a stuck row whose load failed offers See why, and the panel shows the cause of the load", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        id: "i-stuck",
        state: "stopped",
        failure: { class: "out_of_memory", code: "load_failed", message: "The pretend model does not fit.", log_tail: [], advice: null },
        stop_unconfirmed: { retrying: false, message: message },
      }),
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    const row = await rowOf("Demo Chat 1B");
    expect(within(row).getByRole("button", { name: "Unload Demo Chat 1B" })).toBeInTheDocument();
    await user.click(within(row).getByRole("button", { name: /See why/ }));
    expect(await screen.findByText("The pretend model does not fit.")).toBeInTheDocument();
  });

  test("a stuck row whose only failure is the stop has no See why", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    await renderModels(daemon);
    const row = await rowOf("Demo Chat 1B");
    expect(within(row).getByRole("button", { name: "Unload Demo Chat 1B" })).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: /See why/ })).not.toBeInTheDocument();
  });

  test("after the stop is confirmed the focus goes to the row's Load, and a status line says so", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: retry }));
    await waitFor(() => expect(daemon.stops).toEqual(["i-stuck"]));
    act(() => confirmStop(daemon, "i-stuck"));
    await waitFor(async () => expect(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Load Demo Chat 1B" })).toHaveFocus());
    expect(screen.getByRole("status")).toHaveTextContent("Demo Chat 1B is unloaded.");
  });

  test("the focus is not moved when the person has moved it elsewhere", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: retry }));
    await waitFor(() => expect(daemon.stops).toEqual(["i-stuck"]));
    const search = screen.getByRole("searchbox");
    search.focus();
    act(() => confirmStop(daemon, "i-stuck"));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Demo Chat 1B is unloaded."));
    expect(search).toHaveFocus();
  });

  test("the status line goes when the model loads again", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [stuckInstance("stopped")];
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: retry }));
    await waitFor(() => expect(daemon.stops).toEqual(["i-stuck"]));
    act(() => confirmStop(daemon, "i-stuck"));
    expect(await screen.findByText("Demo Chat 1B is unloaded.")).toBeInTheDocument();
    await user.click(within(await rowOf("Demo Chat 1B")).getByRole("button", { name: "Load Demo Chat 1B" }));
    await waitFor(() => expect(screen.queryByText("Demo Chat 1B is unloaded.")).not.toBeInTheDocument());
  });
});

describe("the notice of an engine that failed inside a request", () => {
  test("shows on the Models page for a ready model with the fault", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [
      fakeInstance({
        state: "ready", id: "i-tern", model: tern.id, model_name: tern.name,
        engine_fault: { phase: "stopped", count: 1, last_at: "2026-01-01T12:00:00Z", message: "" },
      }),
    ];
    await renderModels(daemon);
    expect(await screen.findByRole("group", { name: "The engine failed during a request" })).toBeInTheDocument();
  });
});
