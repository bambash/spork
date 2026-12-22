import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import type { LibraryStorage, Model } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeInstance } from "../../test/fakeDaemon";
import { Models } from "./Models";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  window.localStorage.clear();
});

/** Opens Disk space, the closed section of the page that holds the storage. */
async function openDiskSpace(): Promise<void> {
  const user = userEvent.setup();
  const button = await screen.findByRole("button", { name: "Disk space" });
  if (button.getAttribute("aria-expanded") === "false") {
    await user.click(button);
  }
}

async function renderModels(daemon: FakeDaemon) {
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

/** Three models in two folders. Invented values. */
const tern: Model = {
  id: "gguf-tern-9b-0a1b2c3d",
  name: "Tern 9B",
  engine: "llamacpp",
  format: "gguf",
  size_bytes: 5 * GB,
  context_length: 32768,
  vision: false,
  demo: false,
  path: "/models/main/mapleworks--tern-9b-gguf--Q4_K_M/tern-9b-Q4_K_M.gguf",
};
const wren: Model = {
  id: "gguf-tern-9b-q8-2b3c4d5e",
  name: "Tern 9B Q8_0",
  engine: "llamacpp",
  format: "gguf",
  size_bytes: 1 * GB,
  context_length: 32768,
  vision: false,
  demo: false,
  path: "/models/main/mapleworks--tern-9b-gguf--Q8_0/tern-9b-Q8_0.gguf",
};
const plover: Model = {
  id: "basalt-plover-3b-1a2b3c4d",
  name: "Plover 3B",
  engine: "basalt",
  format: "basalt_pack",
  size_bytes: 2 * GB,
  context_length: 0,
  vision: false,
  demo: false,
  path: "/models/more/plover-3b.basalt",
};

function storageDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.models = [tern, wren, plover];
  const storage: LibraryStorage = {
    folders: [
      {
        path: "/models/main",
        managed: true,
        model_bytes: 6 * GB,
        free_bytes: 40 * GB,
        total_bytes: 100 * GB,
        models: [
          {
            id: tern.id,
            name: tern.name,
            format: "gguf",
            engine: "llamacpp",
            path: tern.path,
            size_bytes: 5 * GB,
            partial: false,
            deletable: true,
            last_used_at: "2026-03-04T12:00:00Z",
          },
          {
            id: wren.id,
            name: wren.name,
            format: "gguf",
            engine: "llamacpp",
            path: wren.path,
            size_bytes: 1 * GB,
            partial: true,
            deletable: true,
            last_used_at: null,
          },
        ],
      },
      {
        path: "/models/more",
        managed: false,
        model_bytes: 2 * GB,
        free_bytes: null,
        total_bytes: null,
        models: [
          {
            id: plover.id,
            name: plover.name,
            format: "basalt_pack",
            engine: "basalt",
            path: plover.path,
            size_bytes: 2 * GB,
            partial: false,
            deletable: false,
            last_used_at: null,
          },
        ],
      },
    ],
    duplicates: [{ repo: "mapleworks/tern-9b-gguf", models: [tern.id, wren.id], total_bytes: 6 * GB }],
    partial: true,
    measured_at: "2026-03-04T12:00:00Z",
  };
  daemon.libraryStorage = storage;
  return daemon;
}

describe("Storage view", () => {
  test("shows each folder with the space of its disk and its models by size", async () => {
    await renderModels(storageDaemon());
    await openDiskSpace();
    const main = await screen.findByRole("table", { name: "Models in /models/main, largest first" });
    const rows = within(main).getAllByRole("row");
    expect(rows[1]).toHaveTextContent("Tern 9B");
    expect(rows[1]).toHaveTextContent("5 GB");
    expect(rows[1]).toHaveTextContent("March 4, 2026");
    expect(rows[2]).toHaveTextContent("Tern 9B Q8_0");
    expect(rows[2]).toHaveTextContent("at least 1 GB");
    expect(rows[2]).toHaveTextContent("Not used yet");
    expect(screen.getByRole("meter", { name: "Main models folder /models/main" })).toBeInTheDocument();
    expect(screen.getByText("Its models take at least 6 GB. 40 GB is free on this disk.")).toBeInTheDocument();
    expect(screen.getByText("Its models take 2 GB.")).toBeInTheDocument();
    expect(screen.getByText("Some sizes are lower bounds")).toBeInTheDocument();
  });

  test("the table is stacked, and its actions keep their names", async () => {
    await renderModels(storageDaemon());
    await openDiskSpace();
    const more = await screen.findByRole("table", { name: "Models in /models/more, largest first" });
    const row = within(more).getByRole("row", { name: /Plover 3B/ });
    const labels = Array.from(row.children, (cell) => cell.querySelector('[aria-hidden="true"]')?.textContent);
    expect(labels).toEqual(["Model", "Format", "Size", "Last used", "Action"]);
    // The size is written with a no-break space, so the pattern takes any space.
    expect(within(row).getByRole("cell", { name: /^2\sGB$/ })).toBeInTheDocument();
  });

  test("offers Delete only for a model of the main folder", async () => {
    await renderModels(storageDaemon());
    await openDiskSpace();
    expect(await screen.findByRole("button", { name: "Delete Tern 9B from this folder" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Delete Plover 3B from this folder" })).not.toBeInTheDocument();
  });

  test("says why a model of a read-only folder has no Delete", async () => {
    await renderModels(storageDaemon());
    await openDiskSpace();
    const more = await screen.findByRole("table", { name: "Models in /models/more, largest first" });
    const row = within(more).getByRole("row", { name: /Plover 3B/ });
    expect(row).toHaveTextContent("Spork deletes only in the main models folder.");
    expect(within(row).queryByRole("button")).not.toBeInTheDocument();
  });

  test("opens the delete dialog and reads the storage again after the delete", async () => {
    const user = userEvent.setup();
    const daemon = storageDaemon();
    await renderModels(daemon);
    await openDiskSpace();
    await user.click(await screen.findByRole("button", { name: "Delete Tern 9B from this folder" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Delete Tern 9B?" });
    const reads = daemon.storageReads;
    await user.click(await within(dialog).findByRole("button", { name: "Delete" }));
    await waitFor(() => expect(daemon.storageReads).toBeGreaterThan(reads));
  });

  test("names the models downloaded more than once from one repo", async () => {
    await renderModels(storageDaemon());
    await openDiskSpace();
    const table = await screen.findByRole("table", {
      name: "Models that Spork downloaded more than once from the same repo",
    });
    const row = within(table).getByRole("row", { name: /mapleworks\/tern-9b-gguf/ });
    expect(row).toHaveTextContent("Tern 9B");
    expect(row).toHaveTextContent("Tern 9B Q8_0");
    expect(row).toHaveTextContent("6 GB");
  });

  test("shows nothing of the storage when the daemon has no storage view", async () => {
    const daemon = storageDaemon();
    daemon.storageService = "off";
    await renderModels(daemon);
    await openDiskSpace();
    await screen.findByRole("table", { name: "Models that Spork found on this machine" });
    expect(screen.queryByText("Spork could not measure the model folders.")).not.toBeInTheDocument();
    expect(screen.queryByRole("table", { name: "Models in /models/main, largest first" })).not.toBeInTheDocument();
  });

  test("disables Delete for a loaded model", async () => {
    const daemon = storageDaemon();
    daemon.instances = [fakeInstance({ state: "ready", id: "i-tern", model: tern.id })];
    await renderModels(daemon);
    await openDiskSpace();
    expect(await screen.findByRole("button", { name: "Delete Tern 9B from this folder" })).toBeDisabled();
  });

  test("reads the storage again on each visit of the page", async () => {
    const daemon = storageDaemon();
    const first = await renderModels(daemon);
    await openDiskSpace();
    await screen.findByRole("table", { name: "Models in /models/main, largest first" });
    const reads = daemon.storageReads;
    const api = current?.api;
    if (api === undefined) {
      throw new Error("the api of the first visit is missing");
    }
    first.unmount();
    visit(api);
    await openDiskSpace();
    await screen.findByRole("table", { name: "Models in /models/main, largest first" });
    await waitFor(() => expect(daemon.storageReads).toBeGreaterThan(reads));
  });
});

/** Renders the Models page again with the api of an earlier visit, as a second visit does. */
function visit(api: TestApi["api"]) {
  const { hook } = memoryLocation({ path: "/models" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={api}>
          <Models />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}
