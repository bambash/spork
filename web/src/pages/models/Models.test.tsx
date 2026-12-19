import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import type { Model } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeInstance, fakeModel } from "../../test/fakeDaemon";
import { Models } from "./Models";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  window.localStorage.clear();
});

async function renderModels(daemon = new FakeDaemon()) {
  current = await signedInApi(daemon);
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

describe("Models", () => {
  test("lists every model with its facts and where its files are", async () => {
    await renderModels(libraryDaemon());
    const table = await screen.findByRole("table", { name: LIST });
    const row = within(table).getByRole("row", { name: /Tern 9B/ });
    expect(row).toHaveTextContent("GGUF");
    expect(row).toHaveTextContent("llamacpp");
    expect(row).toHaveTextContent("5 GB");
    expect(row).toHaveTextContent("32,768 tokens");
    expect(row).toHaveTextContent("/models/main/tern-9b.gguf");
    const demo = within(table).getByRole("row", { name: /Demo Chat 1B/ });
    expect(demo).toHaveTextContent("No files: a demo model");
    expect(screen.getByText("Showing 3 of 3")).toBeInTheDocument();
  });

  test("sums the storage by format", async () => {
    await renderModels(libraryDaemon());
    const storage = await screen.findByRole("table", { name: "Models and their size on the disk, by format" });
    expect(within(storage).getByRole("row", { name: /GGUF/ })).toHaveTextContent("2");
    expect(within(storage).getByRole("row", { name: /GGUF/ })).toHaveTextContent("5.7 GB");
    expect(within(storage).getByRole("row", { name: /BASALT_PACK/ })).toHaveTextContent("2 GB");
    expect(within(storage).getByRole("row", { name: /All formats/ })).toHaveTextContent("7.7 GB");
  });

  test("shows the empty library", async () => {
    const daemon = new FakeDaemon();
    daemon.models = [];
    await renderModels(daemon);
    expect(await screen.findByText("No model is on this machine yet.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Model folders" })).toBeInTheDocument();
    expect(await screen.findByRole("textbox", { name: "Folder to add" })).toBeInTheDocument();
  });

  test("stays usable with 300 models", async () => {
    const daemon = new FakeDaemon();
    daemon.models = manyModels(300);
    await renderModels(daemon);
    const table = await screen.findByRole("table", { name: LIST });
    expect(table.querySelectorAll("tbody tr")).toHaveLength(300);
    expect(screen.getByText("Showing 300 of 300")).toBeInTheDocument();

    fireEvent.change(screen.getByRole("searchbox", { name: "Search" }), { target: { value: "sample 042" } });
    await waitFor(() => expect(table.querySelectorAll("tbody tr")).toHaveLength(1));
    expect(within(table).getByText("Sample 042")).toBeInTheDocument();

    fireEvent.change(screen.getByRole("searchbox", { name: "Search" }), { target: { value: "" } });
    fireEvent.change(screen.getByRole("combobox", { name: "Format" }), { target: { value: "basalt_pack" } });
    await waitFor(() => expect(table.querySelectorAll("tbody tr")).toHaveLength(100));
    expect(screen.getByText("Showing 100 of 300")).toBeInTheDocument();
  });

  test("filters by engine, and clears the filters when nothing matches", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const table = await screen.findByRole("table", { name: LIST });
    await user.selectOptions(screen.getByRole("combobox", { name: "Engine" }), "basalt");
    await waitFor(() => expect(within(table).queryByRole("row", { name: /Tern 9B/ })).not.toBeInTheDocument());
    expect(within(table).getByRole("row", { name: /Plover 3B/ })).toBeInTheDocument();

    await user.type(screen.getByRole("searchbox", { name: "Search" }), "nothing-like-this");
    expect(await screen.findByText("No model matches.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(await screen.findByText("Showing 3 of 3")).toBeInTheDocument();
  });

  test("loads a model and points to Serve", async () => {
    const daemon = libraryDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: "Load Tern 9B" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "gguf-tern-9b-0a1b2c3d" }]));
    const status = await screen.findByRole("status");
    expect(status).toHaveTextContent("Tern 9B is loading.");
    expect(within(status).getByRole("link", { name: "Open Serve" })).toHaveAttribute("href", "/serve");
  });

  test("opens the launch settings of a model", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    await user.click(await screen.findByRole("button", { name: "Load Demo Chat 1B with settings" }));
    expect(await screen.findByRole("dialog", { name: "Launch settings for Demo Chat 1B" })).toBeInTheDocument();
  });

  test("says what happens while another model runs", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ state: "ready", id: "i-other" })];
    const user = userEvent.setup();
    await renderModels(daemon);
    expect(
      await screen.findByText("Spork serves one model at a time. Unload the running model to load another."),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Load Tern 9B" }));
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("Another model is running.")).toBeInTheDocument();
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
    await renderModels();
    expect(await screen.findByRole("textbox", { name: "Main folder" })).toHaveValue("/models/main");
    const list = screen.getByRole("list", { name: "Other folders" });
    expect(within(list).getByText("/models/more")).toBeInTheDocument();
  });

  test("adds a folder and reads the list of models again", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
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
    await screen.findByRole("textbox", { name: "Folder to add" });
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText("Type the full path of a folder.")).toBeInTheDocument();
    expect(daemon.folderSaves).toEqual([]);
  });

  test("scans again", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderModels(daemon);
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
