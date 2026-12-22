import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { SESSION_KEY } from "../../api/session";
import { ApiProvider } from "../../api/provider";
import { ModelKindDraft, ModelKindOther, TopicPrepJob, type Model, type PrepJob } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, testApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeInstance, fakeModel } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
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

async function renderModels(daemon = new FakeDaemon(), fetch?: FetchOf) {
  current = fetch === undefined ? await signedInApi(daemon) : await signedInWith(daemon, fetch);
  const { hook } = memoryLocation({ path: "/models" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Models />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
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
  return daemon;
}

const LIST = "Models that Spork found on this machine";

type User = ReturnType<typeof userEvent.setup>;

/** The row button of a model. The name is matched whole, so "Tern 9B" never matches "Tern 9B Q8_0". */
async function rowButton(name: string): Promise<HTMLButtonElement> {
  const span = await screen.findByText(name, { selector: "button span" });
  const button = span.closest("button");
  if (button === null) {
    throw new Error(`no row for ${name}`);
  }
  return button;
}

/** Opens the row of the model, and returns its region once the settings are read. */
async function refetchModels() {
  await current?.api.queries.invalidateQueries();
}

/** Opens Advanced settings in a row, where the launch settings are, when it is closed. */
async function openAdvanced(user: User, scope: HTMLElement): Promise<void> {
  const button = await within(scope).findByRole("button", { name: /^Advanced settings/ });
  if (button.getAttribute("aria-expanded") === "false") {
    await user.click(button);
  }
}

async function openRow(user: User, name: string): Promise<HTMLElement> {
  await user.click(await rowButton(name));
  const region = document.getElementById((await rowButton(name)).getAttribute("aria-controls") ?? "");
  if (region === null) {
    throw new Error(`no region for ${name}`);
  }
  await openAdvanced(user, region);
  await within(region).findByRole("textbox", { name: "Context length" });
  return region;
}

/** The demo library and six more models: nine, so the Search filter shows. Invented values. */
function libraryOfNine(): FakeDaemon {
  const daemon = libraryDaemon();
  daemon.models = [...daemon.models, ...manyModels(6)];
  return daemon;
}

/** Opens a closed section of the page by the start of its button name, when it is closed. */
async function openSection(user: User, name: string): Promise<void> {
  const button = await screen.findByRole("button", { name: new RegExp(`^${name}`) });
  if (button.getAttribute("aria-expanded") === "false") {
    await user.click(button);
  }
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
  test("lists every model as a row, and shows where its files are in the open row", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const list = await screen.findByRole("list", { name: LIST });
    const row = await rowButton("Tern 9B");
    expect(row).toHaveTextContent("GGUF");
    expect(row).toHaveTextContent("llamacpp");
    expect(row).toHaveTextContent("5 GB");
    expect(row).toHaveTextContent("32,768 tokens");
    expect(row).not.toHaveTextContent("/models/main/tern-9b.gguf");
    expect(within(list).getByRole("button", { name: /Demo Chat 1B/ })).toBeInTheDocument();
    const region = await openRow(user, "Tern 9B");
    expect(region).toHaveTextContent("Files");
    expect(region).toHaveTextContent("/models/main/tern-9b.gguf");
    await user.click(await rowButton("Demo Chat 1B"));
    const demo = document.getElementById((await rowButton("Demo Chat 1B")).getAttribute("aria-controls") ?? "");
    expect(demo).toHaveTextContent("No files: a demo model");
    expect(screen.getByText("Showing 3 of 3")).toBeInTheDocument();
  });

  test("a draft row shows the draft badge, its size, its files and Delete, and no Load or settings, after the models", async () => {
    const daemon = libraryDaemon();
    daemon.models = [kestrel, fakeModel, tern, plover];
    const user = userEvent.setup();
    await renderModels(daemon);
    const list = await screen.findByRole("list", { name: LIST });
    const row = await rowButton("Kestrel Draft 0.5B");
    expect(row).toHaveTextContent("Draft model");
    expect(row).toHaveTextContent("Runs only beside another model, for speculative decoding.");
    expect(row).toHaveTextContent("3 GB");
    const names = Array.from(list.querySelectorAll(":scope > li > button")).map((button) => button.textContent ?? "");
    expect(names).toHaveLength(4);
    expect(names[3]).toContain("Kestrel Draft 0.5B");
    await user.click(row);
    const region = document.getElementById(row.getAttribute("aria-controls") ?? "");
    if (region === null) {
      throw new Error("no region for the draft");
    }
    expect(region).toHaveTextContent("/models/main/kestrel-draft-0.5b.gguf");
    expect(await within(region).findByRole("button", { name: "Delete Kestrel Draft 0.5B" })).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Load" })).not.toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: /^Advanced settings/ })).not.toBeInTheDocument();
    expect(screen.getByText("Showing 4 of 4")).toBeInTheDocument();
  });

  test("a file of an unknown type shows its badge, its type, its files and Delete, and no Load or settings", async () => {
    const paths: string[] = [];
    const daemon = libraryDaemon();
    daemon.models = [...daemon.models, unknownFile];
    const recording: FetchOf = (input, init) => {
      paths.push(new URL(input, "http://localhost").pathname);
      return daemon.fetch(input, init);
    };
    const user = userEvent.setup();
    await renderModels(daemon, recording);
    const row = await rowButton("invented-stats.gguf");
    expect(row).toHaveTextContent("Unknown type");
    expect(row).toHaveTextContent("Spork does not know this type of GGUF file, so it does not load it.");
    expect(row).toHaveTextContent("1 GB");
    await user.click(row);
    const region = document.getElementById(row.getAttribute("aria-controls") ?? "");
    if (region === null) {
      throw new Error("no region for the file of an unknown type");
    }
    expect(region).toHaveTextContent("/models/main/invented-stats.gguf");
    expect(region).toHaveTextContent("Type in the file");
    expect(region).toHaveTextContent("seasoning");
    expect(await within(region).findByRole("button", { name: "Delete invented-stats.gguf" })).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Load" })).not.toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: /^Advanced settings/ })).not.toBeInTheDocument();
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
    expect(screen.queryByRole("list", { name: LIST })).not.toBeInTheDocument();
    await openSection(user, "Model folders");
    expect(await screen.findByRole("textbox", { name: "Folder to add" })).toBeInTheDocument();
  });

  test("stays usable with 300 models", async () => {
    const daemon = new FakeDaemon();
    daemon.models = manyModels(300);
    await renderModels(daemon);
    const list = await screen.findByRole("list", { name: LIST });
    expect(within(list).getAllByRole("listitem")).toHaveLength(300);
    expect(screen.getByText("Showing 300 of 300")).toBeInTheDocument();

    fireEvent.change(screen.getByRole("searchbox", { name: "Search" }), { target: { value: "sample 042" } });
    await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(1));
    expect(within(list).getByText("Sample 042")).toBeInTheDocument();

    fireEvent.change(screen.getByRole("searchbox", { name: "Search" }), { target: { value: "" } });
    fireEvent.change(screen.getByRole("combobox", { name: "Format" }), { target: { value: "basalt_pack" } });
    await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(100));
    expect(screen.getByText("Showing 100 of 300")).toBeInTheDocument();
  });

  test("filters by engine, and clears the filters when nothing matches", async () => {
    const user = userEvent.setup();
    await renderModels(libraryOfNine());
    const list = await screen.findByRole("list", { name: LIST });
    await user.selectOptions(screen.getByRole("combobox", { name: "Engine" }), "basalt");
    await waitFor(() => expect(within(list).queryByRole("button", { name: /Tern 9B/ })).not.toBeInTheDocument());
    expect(within(list).getByRole("button", { name: /Plover 3B/ })).toBeInTheDocument();

    await user.type(screen.getByRole("searchbox", { name: "Search" }), "nothing-like-this");
    expect(await screen.findByText("No model matches.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(await screen.findByText("Showing 9 of 9")).toBeInTheDocument();
  });

  test("a closed row holds only its row button", async () => {
    await renderModels(libraryDaemon());
    const list = await screen.findByRole("list", { name: LIST });
    // Hidden elements count too: a closed row must not keep a Load or a Delete in the DOM.
    expect(within(list).getAllByRole("button", { hidden: true })).toHaveLength(3);
    expect(within(list).queryByRole("button", { name: "Delete Tern 9B", hidden: true })).not.toBeInTheDocument();
    expect(within(list).queryByRole("button", { name: "Load", hidden: true })).not.toBeInTheDocument();
  });

  test("the filters of the page drive the list, and the list has no filter of its own", async () => {
    const daemon = new FakeDaemon();
    daemon.models = manyModels(12);
    await renderModels(daemon);
    await screen.findByRole("list", { name: LIST });
    expect(screen.getAllByRole("searchbox")).toHaveLength(1);
    expect(screen.getByRole("searchbox", { name: "Search" })).toBeInTheDocument();
    expect(screen.queryByRole("searchbox", { name: "Filter models" })).not.toBeInTheDocument();
  });

  test("opens a row in place with its launch settings, and no dialog", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const row = await rowButton("Demo Chat 1B");
    await user.click(row);
    // The default view: Load and the closed disclosure, and no field.
    expect(await screen.findByRole("button", { name: "Load" })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: /^Advanced settings/ })).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("textbox", { name: "Context length" })).not.toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(row).toHaveAttribute("aria-expanded", "true");
    expect(screen.queryByRole("button", { name: "Load Demo Chat 1B with settings" })).not.toBeInTheDocument();
  });

  test("says what happens while another model runs", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ state: "ready", id: "i-other" })];
    const user = userEvent.setup();
    await renderModels(daemon);
    expect(
      await screen.findByText("Spork serves one model at a time. Unload the running model to load another."),
    ).toBeInTheDocument();
    const region = await openRow(user, "Tern 9B");
    await user.click(within(region).getByRole("button", { name: "Load" }));
    const alert = await within(region).findByRole("alert");
    expect(within(alert).getByText("Another model is running.")).toBeInTheDocument();
  });

  test("loads a model and points to Serve", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    const region = await openRow(user, "Tern 9B");
    await user.click(within(region).getByRole("button", { name: "Load" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "gguf-tern-9b-0a1b2c3d" }]));
    const status = await screen.findByRole("status");
    expect(status).toHaveTextContent("Tern 9B is loading.");
    expect(within(status).getByRole("link", { name: "Open Serve" })).toHaveAttribute("href", "/serve");
    await waitFor(() => expect(screen.getByRole("button", { name: /Tern 9B/ })).toHaveAttribute("aria-expanded", "false"));
    expect(screen.getByRole("button", { name: /Tern 9B/ })).toHaveFocus();
  });

  test("a load sends options only after a change", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    const region = await openRow(user, "Tern 9B");
    await user.type(within(region).getByRole("textbox", { name: "Context length" }), "4096");
    await user.click(within(region).getByRole("button", { name: "Load" }));
    await waitFor(() =>
      expect(daemon.starts).toEqual([{ model: "gguf-tern-9b-0a1b2c3d", options: { context: 4096 } }]),
    );
  });

  test("Delete is last in the open row, apart from Load", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const region = await openRow(user, "Tern 9B");
    const names = within(region)
      .getAllByRole("button")
      .map((button) => button.getAttribute("aria-label") ?? button.textContent ?? "")
      .filter((name) => name === "Load" || name.startsWith("Delete"));
    // Save and Clear sit inside Advanced settings, which is closed here.
    expect(names).toEqual(["Load", "Delete Tern 9B"]);
    const load = within(region).getByRole("button", { name: "Load" });
    const remove = within(region).getByRole("button", { name: "Delete Tern 9B" });
    expect(remove.closest("[data-row-actions]")).toBe(load.closest("[data-row-actions]"));
    expect(load.closest("[data-row-actions]")).not.toBeNull();
  });

  test("an open row stays while the search does not match it", async () => {
    const user = userEvent.setup();
    await renderModels(libraryOfNine());
    const region = await openRow(user, "Tern 9B");
    await user.type(screen.getByRole("searchbox", { name: "Search" }), "plover");
    // Demo Chat 1B does not match, so its row leaves the list: the filter has applied.
    await waitFor(() => expect(screen.queryByText("Demo Chat 1B", { selector: "button span" })).not.toBeInTheDocument());
    expect(await rowButton("Tern 9B")).toHaveAttribute("aria-expanded", "true");
    expect(within(region).getByRole("textbox", { name: "Context length" })).toBeInTheDocument();
    expect(screen.getByText("Showing 2 of 9")).toBeInTheDocument();
  });

  test("the count includes an open row that the filters do not match", async () => {
    const user = userEvent.setup();
    await renderModels(libraryOfNine());
    await openRow(user, "Tern 9B");
    await user.type(screen.getByRole("searchbox", { name: "Search" }), "plover");
    expect(await screen.findByText("Showing 2 of 9")).toBeInTheDocument();
  });

  test("with no match and an open row, the page shows the row and its count", async () => {
    const user = userEvent.setup();
    await renderModels(libraryOfNine());
    await openRow(user, "Tern 9B");
    await user.type(screen.getByRole("searchbox", { name: "Search" }), "nothing-like-this");
    expect(await screen.findByText("Showing 1 of 9")).toBeInTheDocument();
    expect(screen.queryByText("No model matches.")).not.toBeInTheDocument();
    expect(await rowButton("Tern 9B")).toHaveAttribute("aria-expanded", "true");
  });

  test("with no match and no open row, the page offers to clear the filters", async () => {
    const user = userEvent.setup();
    await renderModels(libraryOfNine());
    await screen.findByRole("list", { name: LIST });
    await user.type(screen.getByRole("searchbox", { name: "Search" }), "nothing-like-this");
    expect(await screen.findByText("No model matches.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(await screen.findByText("Showing 9 of 9")).toBeInTheDocument();
  });

  test("the page opens on the library, with Disk space, Prep and Model folders closed", async () => {
    await renderModels(libraryDaemon());
    const list = await screen.findByRole("list", { name: LIST });
    for (const name of ["Disk space", "Prep", "Model folders"]) {
      expect(screen.getByRole("button", { name: new RegExp(`^${name}`) })).toHaveAttribute("aria-expanded", "false");
    }
    const library = screen.getByRole("heading", { name: "Library" });
    const disk = screen.getByRole("button", { name: /^Disk space/ });
    expect(library.compareDocumentPosition(disk) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(list).toBeInTheDocument();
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

  test("a short list has no filters; a long list has Search; Format and Engine show with two values or more", async () => {
    await renderModels(libraryDaemon());
    await screen.findByRole("list", { name: LIST });
    expect(screen.queryByRole("searchbox", { name: "Search" })).not.toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Format" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Engine" })).toBeInTheDocument();
    current?.api.stop();
    current = null;
    await renderModels(libraryOfNine());
    expect(await screen.findByRole("searchbox", { name: "Search" })).toBeInTheDocument();
  });

  test("a list of one format and one engine shows no filter row", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [tern, { ...tern, id: "gguf-tern-9b-second", name: "Tern 9B Second", path: "/models/main/tern-second.gguf" }];
    await renderModels(daemon);
    await screen.findByRole("list", { name: LIST });
    expect(screen.queryByRole("searchbox", { name: "Search" })).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Format" })).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Engine" })).not.toBeInTheDocument();
  });

  test("Escape on the row button closes the row and returns the focus to it", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const row = await rowButton("Tern 9B");
    await user.click(row);
    await screen.findByRole("button", { name: /^Advanced settings/ });
    expect(row).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(row).toHaveAttribute("aria-expanded", "false");
    expect(row).toHaveFocus();
  });

  test("Escape in a field leaves the row open", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const region = await openRow(user, "Tern 9B");
    const context = within(region).getByRole("textbox", { name: "Context length" });
    await user.click(context);
    await user.type(context, "512");
    await user.keyboard("{Escape}");
    expect(await rowButton("Tern 9B")).toHaveAttribute("aria-expanded", "true");
    expect(within(region).getByRole("textbox", { name: "Context length" })).toHaveValue("512");
  });

  test("a load that ends leaves another open row open", async () => {
    const daemon = libraryDaemon();
    const hold = holding(daemon, (input, init) => init.method === "POST" && input.endsWith("/fleet/instances"));
    const user = userEvent.setup();
    await renderModels(daemon, hold.fetch);
    const region = await openRow(user, "Tern 9B");
    await user.click(within(region).getByRole("button", { name: "Load" }));
    await waitFor(() => expect(region.querySelector('button[aria-busy="true"]')).not.toBeNull());

    const other = await openRow(user, "Plover 3B");
    await user.type(within(other).getByRole("textbox", { name: "Context length" }), "2048");
    hold.release();
    expect(await screen.findByRole("status")).toHaveTextContent("Tern 9B is loading.");
    expect(await rowButton("Plover 3B")).toHaveAttribute("aria-expanded", "true");
    expect(within(other).getByRole("textbox", { name: "Context length" })).toHaveValue("2048");
  });

  test("while a model loads, Load in another row is disabled and says why", async () => {
    const daemon = libraryDaemon();
    const hold = holding(daemon, (input, init) => init.method === "POST" && input.endsWith("/fleet/instances"));
    const user = userEvent.setup();
    await renderModels(daemon, hold.fetch);
    const region = await openRow(user, "Tern 9B");
    await user.click(within(region).getByRole("button", { name: "Load" }));
    await waitFor(() => expect(region.querySelector('button[aria-busy="true"]')).not.toBeNull());

    const other = await openRow(user, "Plover 3B");
    expect(within(other).getByRole("button", { name: "Load" })).toBeDisabled();
    expect(
      within(other).getByText("Spork serves one model at a time. Unload the running model to load another."),
    ).toBeInTheDocument();
    hold.release();
    expect(await screen.findByRole("status")).toHaveTextContent("Tern 9B is loading.");
  });

  test("the open row closes when its model leaves the list", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await openRow(user, "Tern 9B");

    daemon.models = [fakeModel, plover];
    await refetchModels();
    await waitFor(() => expect(screen.queryByText("Tern 9B", { selector: "button span" })).not.toBeInTheDocument());

    daemon.models = [fakeModel, tern, plover];
    await refetchModels();
    expect(await rowButton("Tern 9B")).toHaveAttribute("aria-expanded", "false");
  });

  test("a load failure of a closed row shows at the page level", async () => {
    const daemon = libraryDaemon();
    daemon.refuseStart = { status: 422, code: "launch_refused", message: "The engine refused a launch setting." };
    const user = userEvent.setup();
    await renderModels(daemon);
    const region = await openRow(user, "Tern 9B");
    await user.click(within(region).getByRole("button", { name: "Load" }));
    expect(await within(region).findByRole("alert")).toHaveTextContent("The engine refused a launch setting.");

    // Escape closes the row: its failure is no longer in the row, so it shows on the page.
    await user.keyboard("{Escape}");
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The model did not load.");
    expect(alert).toHaveTextContent("The engine refused a launch setting.");
  });

  test("says when the daemon cannot serve models", async () => {
    const daemon = new FakeDaemon();
    daemon.fleet = "off";
    await renderModels(daemon);
    expect(await screen.findByText("Serving is not available")).toBeInTheDocument();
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
    await screen.findByRole("list", { name: LIST });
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
    await screen.findByRole("list", { name: LIST });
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
  test("a JSON setting works in a row of the Models page, and an unchanged Load sends no options", async () => {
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
    const region = await openRow(user, "Tern 9B");
    const area = within(region).getByRole("textbox", { name: "Kernel config" });
    expect(area.tagName).toBe("TEXTAREA");
    expect(area).toHaveValue('{"mode":"fast"}');
    await user.click(within(region).getByRole("button", { name: "Load" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "gguf-tern-9b-0a1b2c3d" }]));
    expect(daemon.starts[0]).not.toHaveProperty("options");
  });
});
