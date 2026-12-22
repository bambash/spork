import { render, screen, waitFor, within } from "@testing-library/react";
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

function libraryDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.models = [fakeModel, tern, plover];
  return daemon;
}

const LIST = "Models that Spork found on this machine";

/** The row of a model: the row whose name cell holds the name. The name is matched whole, so "Tern 9B" never matches "Tern 9B Q8_0". */
async function rowOf(name: string): Promise<HTMLElement> {
  const span = await screen.findByText(name, { selector: "th span" });
  const row = span.closest("tr");
  if (row === null) {
    throw new Error(`no row for ${name}`);
  }
  return row;
}

/** Opens the actions menu of a row and chooses Delete. Returns the dialog of the delete. */
async function chooseDelete(user: ReturnType<typeof userEvent.setup>, name: string): Promise<HTMLElement> {
  await user.click(within(await rowOf(name)).getByRole("button", { name: `Actions for ${name}` }));
  await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
  return screen.findByRole("alertdialog", { name: `Delete ${name}?` });
}

async function openDelete(user: ReturnType<typeof userEvent.setup>): Promise<HTMLElement> {
  return chooseDelete(user, "Tern 9B");
}

describe("Delete a model", () => {
  test("is offered only for a model of the main folder", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    expect(within(await rowOf("Tern 9B")).getByRole("button", { name: "Actions for Tern 9B" })).toBeInTheDocument();
    expect(within(await rowOf("Demo Chat 1B")).queryByRole("button", { name: /^Actions for/ })).not.toBeInTheDocument();
    const dialog = await chooseDelete(user, "Plover 3B");
    expect(dialog).toHaveTextContent("Spork deletes only in the main models folder.");
    expect(within(dialog).queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
  });

  test("is turned off for a loaded model, with the reason", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ model: tern.id, model_name: tern.name, state: "ready" })];
    await renderModels(daemon);
    const dialog = await chooseDelete(user, "Tern 9B");
    expect(within(dialog).getByText("Unload this model before you delete it.")).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
  });

  test("is not offered when the daemon has no model library", async () => {
    const daemon = libraryDaemon();
    daemon.folderService = "off";
    await renderModels(daemon);
    await screen.findByRole("table", { name: LIST });
    expect(within(await rowOf("Tern 9B")).queryByRole("button", { name: /^Actions for/ })).not.toBeInTheDocument();
  });

  test("Escape closes the menu and gives the focus back, and Escape in the dialog closes only the dialog", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const menu = within(await rowOf("Tern 9B")).getByRole("button", { name: "Actions for Tern 9B" });
    await user.click(menu);
    await user.keyboard("{Escape}");
    expect(menu).toHaveFocus();

    await chooseDelete(user, "Tern 9B");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(await rowOf("Tern 9B")).toBeInTheDocument();
  });

  test("previews every path and the size, and deletes the model", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    await renderModels(daemon);
    const dialog = await openDelete(user);
    expect(await within(dialog).findByText("/models/main/tern-9b.gguf")).toBeInTheDocument();
    expect(dialog).toHaveTextContent("Tern 9B takes 5 GB on the disk.");
    expect(dialog).toHaveTextContent("A delete is final: there is no recycle bin and no undo.");
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText("Tern 9B was deleted.")).toBeInTheDocument();
    expect(screen.getByText("5 GB of disk space is free again.")).toBeInTheDocument();
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(daemon.deletes).toEqual([{ token: expect.any(String) }]);
    const list = screen.getByRole("table", { name: LIST });
    await waitFor(() => expect(within(list).queryByText("Tern 9B", { selector: "button span" })).not.toBeInTheDocument());
  });

  test("after a delete, the focus moves to its result", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const dialog = await openDelete(user);
    await within(dialog).findByText("/models/main/tern-9b.gguf");
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    const notice = await screen.findByText("Tern 9B was deleted.");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    const list = screen.getByRole("table", { name: LIST });
    await waitFor(() => expect(within(list).queryByText("Tern 9B", { selector: "button span" })).not.toBeInTheDocument());
    // The focus rests on the container of the result, the element with tabIndex -1.
    const container = notice.closest<HTMLElement>('[tabindex="-1"]');
    if (container === null) {
      throw new Error("the result has no focus container");
    }
    await waitFor(() => expect(container).toHaveFocus());
  });

  test("Keep closes the dialog and deletes nothing", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    await renderModels(daemon);
    const dialog = await openDelete(user);
    await within(dialog).findByText("/models/main/tern-9b.gguf");
    await user.click(within(dialog).getByRole("button", { name: "Keep" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(daemon.deletes).toHaveLength(0);
  });

  test.each([
    ["model_not_managed", "Spork only reads this folder"],
    ["model_in_use", "This model is loaded"],
    ["model_downloading", "A download writes to this model"],
    ["model_path_link", "A path of this model is a link"],
    ["model_path_outside", "A path of this model is outside the main models folder"],
    ["model_delete_too_large", "This model has too many files to list"],
    ["model_not_found", "Spork no longer finds this model"],
    [
      "model_holds_another",
      "This folder also holds another model. Spork deletes one model at a time. Move the other model out of the folder, or delete it first.",
    ],
  ])("shows the refusal %s of the preview", async (code, title) => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    daemon.refuseDeletePreview = { status: 409, code, message: "Example message from the daemon." };
    await renderModels(daemon);
    const dialog = await openDelete(user);
    expect(await within(dialog).findByText(title)).toBeInTheDocument();
    expect(within(dialog).getByText("Example message from the daemon.")).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
    expect(daemon.deletes).toHaveLength(0);
  });

  test("refuses a list that changed since the preview, and previews again", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    daemon.refuseDelete = {
      status: 409,
      code: "model_delete_stale",
      message: "Spork deleted nothing. Preview the delete again.",
    };
    await renderModels(daemon);
    const dialog = await openDelete(user);
    await within(dialog).findByText("/models/main/tern-9b.gguf");
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await within(dialog).findByText("The files of this model changed since the preview")).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Preview again" }));
    await user.click(await within(dialog).findByRole("button", { name: "Delete" }));
    expect(await screen.findByText("Tern 9B was deleted.")).toBeInTheDocument();
    expect(daemon.deletePreviews).toBe(2);
    expect(daemon.deletes).toHaveLength(2);
  });

  test("lists the paths that a delete left on the disk, and reads the list again", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    daemon.refuseDelete = {
      status: 500,
      code: "model_delete_incomplete",
      message: "Spork deleted 1 of the 2 paths of this model.",
      detail: { remaining: ["/models/main/tern-9b-part2.gguf"] },
    };
    await renderModels(daemon);
    const dialog = await openDelete(user);
    await within(dialog).findByText("/models/main/tern-9b.gguf");
    const reads = daemon.modelReads;
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await within(dialog).findByText("The delete stopped part way")).toBeInTheDocument();
    const remaining = within(dialog).getByRole("list", { name: "Still on the disk" });
    expect(remaining).toHaveTextContent("/models/main/tern-9b-part2.gguf");
    expect(remaining).toHaveAttribute("tabindex", "0");
    await waitFor(() => expect(daemon.modelReads).toBeGreaterThan(reads));
  });

  test("says that the delete removes the whole download", async () => {
    const daemon = libraryDaemon();
    daemon.deleteDownload = {
      folder: "/models/main/mapleworks--tern-9b-gguf--Q4_K_M",
      repo: "mapleworks/tern-9b-gguf",
      label: "Q4_K_M",
      stays: [],
      stays_count: 0,
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    const dialog = await openDelete(user);
    expect(
      await within(dialog).findByText(
        "This model came from the download of mapleworks/tern-9b-gguf, Q4_K_M. Spork deletes the whole download: every file of it, its record file and its folder.",
      ),
    ).toBeInTheDocument();
    expect(within(dialog).queryByRole("list", { name: "Entries that stay" })).not.toBeInTheDocument();
  });

  test("lists the entries that stay in the folder of the download", async () => {
    const daemon = libraryDaemon();
    daemon.deleteDownload = {
      folder: "/models/main/mapleworks--tern-9b-gguf--Q4_K_M",
      repo: "mapleworks/tern-9b-gguf",
      label: "Q4_K_M",
      stays: ["/models/main/mapleworks--tern-9b-gguf--Q4_K_M/notes.txt"],
      stays_count: 3,
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    const dialog = await openDelete(user);
    const stays = await within(dialog).findByRole("list", { name: "Entries that stay" });
    expect(within(stays).getByText("/models/main/mapleworks--tern-9b-gguf--Q4_K_M/notes.txt")).toBeInTheDocument();
    expect(within(stays).getByText("More entries stay: 2.")).toBeInTheDocument();
  });

  test("lists 50 entries that stay and counts the rest", async () => {
    const daemon = libraryDaemon();
    const folder = "/models/main/mapleworks--tern-9b-gguf--Q4_K_M";
    daemon.deleteDownload = {
      folder,
      repo: "mapleworks/tern-9b-gguf",
      label: "Q4_K_M",
      stays: Array.from({ length: 50 }, (_, i) => `${folder}/extra-${String(i + 1).padStart(2, "0")}.txt`),
      stays_count: 51,
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    const dialog = await openDelete(user);
    const stays = await within(dialog).findByRole("list", { name: "Entries that stay" });
    expect(within(stays).getAllByText(/\/extra-\d{2}\.txt$/)).toHaveLength(50);
    expect(within(stays).getByText("More entries stay: 1.")).toBeInTheDocument();
  });

  test("names the whole download and the other models in one dialog", async () => {
    const daemon = libraryDaemon();
    daemon.deleteDownload = {
      folder: "/models/main/mapleworks--tern-9b-gguf--Q4_K_M",
      repo: "mapleworks/tern-9b-gguf",
      label: "Q4_K_M",
      stays: [],
      stays_count: 0,
    };
    daemon.deleteOthers = [
      { id: "gguf-tern-9b-q8-0a1b2c3d", name: "Tern 9B Q8_0" },
      { id: "gguf-tern-9b-f16-4e5f6a7b", name: "Tern 9B F16" },
    ];
    const user = userEvent.setup();
    await renderModels(daemon);
    const dialog = await openDelete(user);
    expect(
      await within(dialog).findByText(
        "This model came from the download of mapleworks/tern-9b-gguf, Q4_K_M. Spork deletes the whole download: every file of it, its record file and its folder.",
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByText("The download holds other models too. Spork deletes them with this one:")).toBeInTheDocument();
    const others = within(dialog).getByRole("list", { name: "Other models that Spork deletes" });
    expect(within(others).getByText("Tern 9B Q8_0")).toBeInTheDocument();
    expect(within(others).getByText("Tern 9B F16")).toBeInTheDocument();
  });

  test("shows a visible heading over each list, the deleted paths first", async () => {
    const daemon = libraryDaemon();
    const folder = "/models/main/mapleworks--tern-9b-gguf--Q4_K_M";
    daemon.deleteDownload = {
      folder,
      repo: "mapleworks/tern-9b-gguf",
      label: "Q4_K_M",
      stays: [`${folder}/notes.txt`],
      stays_count: 1,
    };
    const user = userEvent.setup();
    await renderModels(daemon);
    const dialog = await openDelete(user);
    const deleted = await within(dialog).findByRole("heading", { name: "Files and folders that Spork deletes" });
    const stays = within(dialog).getByRole("heading", { name: "Entries that stay" });
    expect(deleted.compareDocumentPosition(stays) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
    expect(within(dialog).getByRole("list", { name: "Files and folders that Spork deletes" })).toBeInTheDocument();
    expect(within(dialog).getByRole("list", { name: "Entries that stay" })).toBeInTheDocument();
  });

  test("names the other models of the download", async () => {
    const daemon = libraryDaemon();
    daemon.deleteOthers = [{ id: "gguf-tern-9b-q8-0a1b2c3d", name: "Tern 9B Q8_0" }];
    const user = userEvent.setup();
    await renderModels(daemon);
    const dialog = await openDelete(user);
    const others = await within(dialog).findByRole("list", { name: "Other models that Spork deletes" });
    expect(within(others).getByText("Tern 9B Q8_0")).toBeInTheDocument();
  });

  test("shows the result on the page when the dialog closes during the delete", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    let release = (): void => {};
    daemon.deleteHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    await renderModels(daemon);
    const dialog = await openDelete(user);
    await within(dialog).findByText("/models/main/tern-9b.gguf");
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await user.click(within(dialog).getByRole("button", { name: "Keep" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    release();
    const title = await screen.findByText("Tern 9B was deleted.");
    expect(title.closest('[role="status"]')).not.toBeNull();
    expect(screen.getByText("5 GB of disk space is free again.")).toBeInTheDocument();
    expect(daemon.deletes).toHaveLength(1);
  });

  test("dismisses the result notice of a delete", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    const dialog = await openDelete(user);
    await within(dialog).findByText("/models/main/tern-9b.gguf");
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    const title = await screen.findByText("Tern 9B was deleted.");
    const notice = title.closest<HTMLElement>('[role="status"]');
    if (notice === null) {
      throw new Error("the result notice has no status role");
    }
    await user.click(within(notice).getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByText("Tern 9B was deleted.")).not.toBeInTheDocument();
  });

  test("says why a model of a read-only folder has no Delete", async () => {
    const user = userEvent.setup();
    await renderModels(libraryDaemon());
    await screen.findByRole("table", { name: LIST });
    const dialog = await chooseDelete(user, "Plover 3B");
    expect(dialog).toHaveTextContent("Spork deletes only in the main models folder.");
    expect(within(dialog).queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
  });

  test("says that no main models folder is set, and where to set it", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    daemon.modelFolders = { dir: "", extra_dirs: ["/models/main", "/models/more"] };
    await renderModels(daemon);
    const dialog = await chooseDelete(user, "Tern 9B");
    expect(dialog).toHaveTextContent(
      "Spork deletes only in the main models folder, and none is set. Set it in Main folder, under Model folders.",
    );
    expect(within(dialog).queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
  });

  test("previews again after a delete that stopped part way", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    daemon.refuseDelete = {
      status: 500,
      code: "model_delete_incomplete",
      message: "Spork deleted 1 of the 2 paths of this model.",
      detail: { remaining: ["/models/main/tern-9b-part2.gguf"] },
    };
    await renderModels(daemon);
    const dialog = await openDelete(user);
    await within(dialog).findByText("/models/main/tern-9b.gguf");
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await within(dialog).findByText("The delete stopped part way")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Preview again" }));
    expect(await within(dialog).findByRole("button", { name: "Delete" })).toBeInTheDocument();
    expect(within(dialog).queryByText("The delete stopped part way")).not.toBeInTheDocument();
    expect(within(dialog).getByText("/models/main/tern-9b.gguf")).toBeInTheDocument();
    expect(daemon.deletePreviews).toBe(2);
  });

  test("offers no new preview when a delete that stopped part way took the model out of the list", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    daemon.refuseDelete = {
      status: 500,
      code: "model_delete_incomplete",
      message: "Spork deleted 1 of the 2 paths of this model.",
      detail: { remaining: ["/models/main/tern-9b-part2.gguf"] },
    };
    daemon.refuseDeleteDropsModel = true;
    await renderModels(daemon);
    const dialog = await openDelete(user);
    await within(dialog).findByText("/models/main/tern-9b.gguf");
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await within(dialog).findByText("The delete stopped part way")).toBeInTheDocument();
    const list = screen.getByRole("table", { name: LIST });
    await waitFor(() => expect(within(list).queryByText("Tern 9B", { selector: "button span" })).not.toBeInTheDocument());
    expect(within(dialog).queryByRole("button", { name: "Preview again" })).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Keep" }));
    const title = await screen.findByText("Tern 9B was deleted only in part.");
    const notice = title.closest<HTMLElement>('[role="alert"]');
    if (notice === null) {
      throw new Error("the result notice has no alert role");
    }
    expect(within(notice).getByRole("list", { name: "Still on the disk" })).toHaveTextContent(
      "/models/main/tern-9b-part2.gguf",
    );
  });

  test("keeps the failure of one model on the page when the dialog of another model opens", async () => {
    const user = userEvent.setup();
    const daemon = libraryDaemon();
    const heron: Model = {
      ...tern,
      id: "gguf-heron-7b-5c6d7e8f",
      name: "Heron 7B",
      size_bytes: 3 * GB,
      path: "/models/main/heron-7b.gguf",
    };
    daemon.models = [fakeModel, tern, plover, heron];
    daemon.refuseDelete = {
      status: 409,
      code: "model_delete_stale",
      message: "Spork deleted nothing. Preview the delete again.",
    };
    await renderModels(daemon);
    const dialog = await openDelete(user);
    await within(dialog).findByText("/models/main/tern-9b.gguf");
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await within(dialog).findByText("The files of this model changed since the preview")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Keep" }));
    expect(await screen.findByText("Tern 9B was not deleted.")).toBeInTheDocument();

    const other = await chooseDelete(user, "Heron 7B");
    expect(await within(other).findByText("/models/main/heron-7b.gguf")).toBeInTheDocument();
    expect(within(other).queryByText("The files of this model changed since the preview")).not.toBeInTheDocument();
    expect(screen.getByText("Tern 9B was not deleted.")).toBeInTheDocument();

    await user.click(within(other).getByRole("button", { name: "Keep" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(screen.getByText("Tern 9B was not deleted.")).toBeInTheDocument();
  });
});
