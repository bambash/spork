import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import type { LibraryNotes, UnlistedEntry } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { LinuxWordsContext } from "../../strings";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeMeta } from "../../test/fakeDaemon";
import { Models } from "./Models";
import { NOTES_POLL_MS, notesPollMs } from "./library";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.useRealTimers();
  window.localStorage.clear();
});

/** A daemon that lists the notes route: the feature is in the meta. */
function notesDaemon(notes: Partial<LibraryNotes> = {}): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "model_notes"] };
  daemon.libraryNotes = { unlisted: [], unlisted_count: 0, counts: {}, slow_folders: [], ...notes };
  return daemon;
}

/** An item that the list leaves out. Invented names and folders. */
function item(overrides: Partial<UnlistedEntry>): UnlistedEntry {
  return { folder: "/models/main", name: "tern-9b-link", reason: "link", ...overrides };
}

/** Renders the page. With linux, the page reads the Linux words, as a daemon on Linux does. */
async function renderModels(daemon: FakeDaemon, linux = false) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/models" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <LinuxWordsContext.Provider value={linux}>
          <ApiProvider api={current.api}>
            <Models />
          </ApiProvider>
        </LinuxWordsContext.Provider>
      </PrefsProvider>
    </Router>,
  );
}

/** Opens a closed section of the page by its name, as a person does. */
async function openSection(name: string): Promise<void> {
  const user = userEvent.setup();
  const button = await screen.findByRole("button", { name: new RegExp(`^${name}`) });
  if (button.getAttribute("aria-expanded") === "false") {
    await user.click(button);
  }
}

describe("the notes under the library", () => {
  test("shows nothing when there is nothing to say", async () => {
    const daemon = notesDaemon();
    await renderModels(daemon);
    await waitFor(() => expect(daemon.notesReads).toBe(1));
    expect(screen.queryByText(/not listed/)).not.toBeInTheDocument();
    expect(screen.queryByText(/WSL2/)).not.toBeInTheDocument();
  });

  test("shows nothing, and logs nothing, when the route is not there", async () => {
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    const warnings = vi.spyOn(console, "warn").mockImplementation(() => {});
    try {
      const daemon = notesDaemon({ unlisted_count: 1, unlisted: [item({})] });
      daemon.notesService = "off";
      await renderModels(daemon);
      await waitFor(() => expect(daemon.modelReads).toBeGreaterThan(0));
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(screen.queryByText(/not listed/)).not.toBeInTheDocument();
      expect(errors).not.toHaveBeenCalled();
      expect(warnings).not.toHaveBeenCalled();
    } finally {
      errors.mockRestore();
      warnings.mockRestore();
    }
  });

  test("does not read the notes of a daemon without the feature", async () => {
    const daemon = new FakeDaemon();
    daemon.libraryNotes = { unlisted: [item({})], unlisted_count: 1, counts: { link: 1 }, slow_folders: [] };
    await renderModels(daemon);
    await waitFor(() => expect(daemon.modelReads).toBeGreaterThan(0));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(daemon.notesReads).toBe(0);
    expect(screen.queryByText(/not listed/)).not.toBeInTheDocument();
  });

  test("closes to one line with the count, and opens to the names and the reasons", async () => {
    const daemon = notesDaemon({
      unlisted_count: 3,
      unlisted: [
        item({ name: "tern-9b-link", reason: "link" }),
        item({ name: "wren.part", reason: "incomplete" }),
        item({ name: "plover-3b", reason: "unreadable" }),
      ],
      counts: { link: 1, incomplete: 1, unreadable: 1 },
    });
    const user = userEvent.setup();
    await renderModels(daemon);
    const button = await screen.findByRole("button", { name: "3 items in the model folders are not listed" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    await user.click(button);
    const list = screen.getByRole("list", { name: "Items that are not listed" });
    const rows = within(list).getAllByRole("listitem");
    expect(rows).toHaveLength(3);
    expect(within(rows[0]!).getByText("tern-9b-link")).toBeInTheDocument();
    expect(within(rows[0]!).getByText(/This is a link/)).toBeInTheDocument();
    expect(within(rows[1]!).getByText(/A part of this model is missing/)).toBeInTheDocument();
    expect(within(rows[2]!).getByText(/Spork cannot read this file/)).toBeInTheDocument();
  });

  test("uses the singular for one item", async () => {
    const daemon = notesDaemon({ unlisted_count: 1, unlisted: [item({})], counts: { link: 1 } });
    await renderModels(daemon);
    expect(await screen.findByRole("button", { name: "1 item in the model folders is not listed" })).toBeInTheDocument();
  });

  test("names the reason that this page does not know with the general text", async () => {
    const daemon = notesDaemon({
      unlisted_count: 1,
      unlisted: [item({ name: "future.gguf", reason: "something_new" })],
      counts: { something_new: 1 },
    });
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: "1 item in the model folders is not listed" }));
    expect(screen.getByText("Spork does not list this item.")).toBeInTheDocument();
  });

  test("says how many more items there are than the names it holds", async () => {
    const names = Array.from({ length: 50 }, (_, i) => item({ name: `linked-${i}`, reason: "link" }));
    const daemon = notesDaemon({ unlisted_count: 60, unlisted: names, counts: { link: 60 } });
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: "60 items in the model folders are not listed" }));
    expect(screen.getByText("10 more items are not shown.")).toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "Items that are not listed" })).getAllByRole("listitem")).toHaveLength(50);
  });

  test("names the folder of each item only when the items come from more than one folder", async () => {
    const daemon = notesDaemon({
      unlisted_count: 2,
      unlisted: [item({ folder: "/models/main", name: "a-link" }), item({ folder: "/models/more", name: "b-link" })],
      counts: { link: 2 },
    });
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: "2 items in the model folders are not listed" }));
    expect(screen.getByText("In /models/main")).toBeInTheDocument();
    expect(screen.getByText("In /models/more")).toBeInTheDocument();
  });

  test("shows the names as text, never as markup", async () => {
    const daemon = notesDaemon({
      unlisted_count: 1,
      unlisted: [item({ name: "<img src=x>", folder: "/models/<b>main</b>" })],
      counts: { link: 1 },
    });
    const user = userEvent.setup();
    await renderModels(daemon);
    await user.click(await screen.findByRole("button", { name: "1 item in the model folders is not listed" }));
    expect(screen.getByText("<img src=x>")).toBeInTheDocument();
    expect(document.querySelector("img[src='x']")).toBeNull();
    expect(document.querySelector("b")).toBeNull();
  });

  test("shows its line beside the empty library, when the only item is a link", async () => {
    const daemon = notesDaemon({ unlisted_count: 1, unlisted: [item({})], counts: { link: 1 } });
    daemon.models = [];
    await renderModels(daemon);
    expect(await screen.findByText("No model is on this machine yet.")).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "1 item in the model folders is not listed" })).toBeInTheDocument();
  });

  test("Scan again reads the notes again", async () => {
    const daemon = notesDaemon();
    await renderModels(daemon);
    await openSection("Model folders");
    await screen.findByRole("textbox", { name: "Folder to add" });
    await waitFor(() => expect(daemon.notesReads).toBe(1));
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Scan again" }));
    await waitFor(() => expect(daemon.notesReads).toBe(2));
  });

  test("a slow folder shows a line on the page and a notice in Model folders with the path, with the Linux words on", async () => {
    // Under WSL2 the daemon is a Linux build, so the Linux words are the ones a person reads.
    const daemon = notesDaemon({ slow_folders: ["/mnt/c/models"] });
    await renderModels(daemon, true);
    expect(
      await screen.findByText(
        "A model folder is on a Windows drive. Loads from it are slow under WSL2. Keep the model folder on the Linux disk.",
      ),
    ).toBeInTheDocument();
    await openSection("Model folders");
    expect(await screen.findByText("Loads from a Windows drive are slow under WSL2")).toBeInTheDocument();
    expect(screen.getByText("Keep the model folder on the Linux disk. On a Windows drive now:")).toBeInTheDocument();
    expect(screen.getByText("/mnt/c/models")).toBeInTheDocument();
  });

  test("a changing item polls every 10 seconds, reads the models when it ends, and a rest does not poll", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const daemon = notesDaemon({
      unlisted_count: 1,
      unlisted: [item({ name: "copy.gguf", reason: "changing" })],
      counts: { changing: 1 },
    });
    await renderModels(daemon);
    await screen.findByRole("button", { name: "1 item in the model folders is not listed" });
    expect(daemon.notesReads).toBe(1);
    const modelsBefore = daemon.modelReads;

    daemon.libraryNotes = { unlisted: [], unlisted_count: 0, counts: {}, slow_folders: [] };
    await vi.advanceTimersByTimeAsync(NOTES_POLL_MS);
    await waitFor(() => expect(daemon.notesReads).toBe(2));
    await waitFor(() => expect(daemon.modelReads).toBeGreaterThan(modelsBefore));
    expect(screen.queryByRole("button", { name: /not listed/ })).not.toBeInTheDocument();

    // One interval is enough to prove that nothing polls. Three would pass the
    // 35 s silence of the event stream, which then reads every query again.
    await vi.advanceTimersByTimeAsync(NOTES_POLL_MS);
    expect(daemon.notesReads).toBe(2);
  });

  test("Scan again does not turn busy while a notes read is held back", async () => {
    const daemon = notesDaemon();
    let release: () => void = () => {};
    daemon.notesHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    await renderModels(daemon);
    await openSection("Model folders");
    const button = await screen.findByRole("button", { name: "Scan again" });
    // The models were read, and the notes read waits: the button must not count it as a scan.
    await waitFor(() => expect(daemon.modelReads).toBeGreaterThan(0));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(button).not.toHaveAttribute("aria-busy", "true");
    release();
    daemon.notesHold = null;
  });

  test("an item at rest does not poll", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const daemon = notesDaemon({ unlisted_count: 1, unlisted: [item({})], counts: { link: 1 } });
    await renderModels(daemon);
    await screen.findByRole("button", { name: "1 item in the model folders is not listed" });
    await vi.advanceTimersByTimeAsync(NOTES_POLL_MS);
    expect(daemon.notesReads).toBe(1);
  });
});

describe("the polling rule", () => {
  beforeEach(() => vi.useRealTimers());

  test("polls for a changing item past the cut of the names, from the count", () => {
    // The route names at most 50 items; a changing item past them is counted all the same.
    const names = Array.from({ length: 50 }, (_, i) => item({ name: `linked-${i}`, reason: "link" }));
    expect(
      notesPollMs({ unlisted: names, unlisted_count: 51, counts: { link: 50, changing: 1 }, slow_folders: [] }),
    ).toBe(NOTES_POLL_MS);
  });

  test("polls only while an entry is changing", () => {
    expect(notesPollMs(undefined)).toBe(false);
    expect(notesPollMs({ unlisted: [], unlisted_count: 0, counts: {}, slow_folders: [] })).toBe(false);
    expect(
      notesPollMs({ unlisted: [item({ reason: "link" })], unlisted_count: 1, counts: { link: 1 }, slow_folders: [] }),
    ).toBe(false);
    expect(
      notesPollMs({ unlisted: [item({ reason: "changing" })], unlisted_count: 1, counts: { changing: 1 }, slow_folders: [] }),
    ).toBe(NOTES_POLL_MS);
  });
});
