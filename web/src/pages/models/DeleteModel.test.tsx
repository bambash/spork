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

async function openDelete(user: ReturnType<typeof userEvent.setup>): Promise<HTMLElement> {
  await user.click(await screen.findByRole("button", { name: "Delete Tern 9B" }));
  return screen.findByRole("alertdialog", { name: "Delete Tern 9B?" });
}

describe("Delete a model", () => {
  test("is offered only for a model of the main folder", async () => {
    await renderModels(libraryDaemon());
    expect(await screen.findByRole("button", { name: "Delete Tern 9B" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Delete Plover 3B" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete Demo Chat 1B" })).not.toBeInTheDocument();
  });

  test("is turned off for a loaded model, with the reason", async () => {
    const daemon = libraryDaemon();
    daemon.instances = [fakeInstance({ model: tern.id, model_name: tern.name, state: "ready" })];
    await renderModels(daemon);
    const button = await screen.findByRole("button", { name: "Delete Tern 9B" });
    await waitFor(() => expect(button).toBeDisabled());
    expect(screen.getByText("Unload this model before you delete it.")).toBeInTheDocument();
  });

  test("is not offered when the daemon has no model library", async () => {
    const daemon = libraryDaemon();
    daemon.folderService = "off";
    await renderModels(daemon);
    await screen.findByRole("table", { name: LIST });
    expect(screen.queryByRole("button", { name: "Delete Tern 9B" })).not.toBeInTheDocument();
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
    const table = screen.getByRole("table", { name: LIST });
    await waitFor(() => expect(within(table).queryByRole("row", { name: /Tern 9B/ })).not.toBeInTheDocument());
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
    expect(within(dialog).getByRole("list", { name: "Still on the disk" })).toHaveTextContent(
      "/models/main/tern-9b-part2.gguf",
    );
    await waitFor(() => expect(daemon.modelReads).toBeGreaterThan(reads));
  });
});
