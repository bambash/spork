import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { SESSION_KEY } from "../../api/session";
import { PrefsProvider } from "../../app/prefs";
import { testApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeDownload, fakeMeta } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { Downloads } from "./Downloads";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

const GB = 2 ** 30;
const MB = 2 ** 20;

/** A daemon whose meta lists the Hub client and the download manager. */
function downloadDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "hub", "downloads"] };
  return daemon;
}

/**
 * Renders the download list signed in to a fake daemon. A fetch of the test
 * stands between the page and the daemon when one is given.
 */
async function renderDownloads(daemon = downloadDaemon(), handler?: FakeDaemon["fetch"]) {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon, handler === undefined ? {} : { fetch: handler });
  current = made;
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  const { hook } = memoryLocation({ path: "/discover" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Downloads />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/**
 * Lets the pause of the first download reach the daemon at once, and holds
 * its answer until the test calls `release`. With `announce`, the daemon also
 * sends the paused download on the event stream while the answer is held.
 */
function holdPauseAnswer(daemon: FakeDaemon, announce: boolean): { handler: FakeDaemon["fetch"]; release: () => void } {
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => {
    release = () => resolve();
  });
  const handler: FakeDaemon["fetch"] = async (input, init) => {
    if (init.method === "POST" && input.endsWith("/pause")) {
      const answer = await daemon.fetch(input, init);
      if (announce) {
        daemon.publish("hub.download", daemon.hubDownloads[0]);
      }
      await held;
      return answer;
    }
    return daemon.fetch(input, init);
  };
  return { handler, release };
}

const text = (node: HTMLElement) => (node.textContent ?? "").replaceAll("\u00a0", " ");

describe("Download list", () => {
  test("shows each state of the queue with its actions", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [
      fakeDownload({ id: "d-00000001", label: "Q2_K", state: "running", total_bytes: 4 * GB, done_bytes: GB, bytes_per_second: 10 * MB }),
      fakeDownload({ id: "d-00000002", label: "Q3_K", state: "queued" }),
      fakeDownload({ id: "d-00000003", label: "Q4_K", state: "paused" }),
      fakeDownload({
        id: "d-00000004", label: "Q5_K", state: "failed",
        failure: { code: "hash_mismatch", message: "A file did not match the Hub." },
      }),
      fakeDownload({ id: "d-00000005", label: "Q6_K", state: "done" }),
      fakeDownload({ id: "d-00000006", label: "Q8_0", state: "cancelled" }),
    ];
    await renderDownloads(daemon);
    const table = await screen.findByRole("table", { name: "Downloads from the Hugging Face Hub" });
    const row = (label: string) => within(table).getByRole("row", { name: new RegExp(label) });
    const buttons = (label: string) => within(row(label)).queryAllByRole("button").map((button) => button.textContent);

    expect(text(row("Q2_K"))).toContain("Downloading");
    expect(text(row("Q2_K"))).toContain("1 GB of 4 GB (25%)");
    expect(text(row("Q2_K"))).toContain("10 MB/s");
    expect(text(row("Q2_K"))).toContain("About 5 min left");
    expect(buttons("Q2_K")).toEqual(["Pause", "Cancel download"]);
    expect(text(row("Q3_K"))).toContain("Waiting");
    expect(buttons("Q3_K")).toEqual(["Pause", "Cancel download"]);
    expect(text(row("Q4_K"))).toContain("Paused");
    expect(buttons("Q4_K")).toEqual(["Resume", "Cancel download"]);
    expect(text(row("Q5_K"))).toContain("A file did not match the Hub.");
    expect(buttons("Q5_K")).toEqual(["Retry", "Cancel download"]);
    expect(text(row("Q6_K"))).toContain("Done");
    expect(buttons("Q6_K")).toEqual([]);
    expect(text(row("Q8_0"))).toContain("Cancelled");
    expect(buttons("Q8_0")).toEqual(["Retry"]);
  });

  test("the table is stacked, and its actions keep their names", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [fakeDownload({ state: "running", bytes_per_second: 10 * MB })];
    await renderDownloads(daemon);
    const table = await screen.findByRole("table", { name: "Downloads from the Hugging Face Hub" });
    const row = within(table).getByRole("row", { name: /Q4_K_M/ });
    const labels = Array.from(row.children, (cell) => cell.querySelector('[aria-hidden="true"]')?.textContent);
    expect(labels).toEqual(["Model", "State", "Progress", "Speed and time left", "Actions"]);
    expect(within(row).getByRole("button", { name: "Pause mapleworks/heron-7b-gguf, Q4_K_M" })).toBeInTheDocument();
  });

  test("pauses a download that runs", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [fakeDownload({ state: "running" })];
    await renderDownloads(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Pause mapleworks/heron-7b-gguf, Q4_K_M" }));

    expect(await screen.findByText("Paused")).toBeInTheDocument();
    expect(daemon.downloadRequests.map((request) => request.route)).toContain(
      "POST /api/v1/hub/downloads/d-0a0b0c0d/pause",
    );
  });

  test("asks before a cancel, and removes the files when the box is ticked", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [fakeDownload({ state: "running" })];
    await renderDownloads(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Cancel mapleworks/heron-7b-gguf, Q4_K_M" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel this download?" });
    expect(
      within(dialog).getByText("Spork stops the download of mapleworks/heron-7b-gguf, Q4_K_M. The files that arrived stay in the folder for a later retry, unless you remove them now."),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole("checkbox", { name: "Remove the downloaded files" }));
    await user.click(within(dialog).getByRole("button", { name: "Cancel download" }));

    expect(await screen.findByText("Cancelled")).toBeInTheDocument();
    const cancel = daemon.downloadRequests.find((request) => request.route.endsWith("/cancel"));
    expect(cancel?.body).toEqual({ remove_files: true });
  });

  test("sends nothing when the user keeps the download", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [fakeDownload({ state: "paused" })];
    await renderDownloads(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Cancel mapleworks/heron-7b-gguf, Q4_K_M" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel this download?" });
    await user.click(within(dialog).getByRole("button", { name: "Keep the download" }));

    expect(daemon.downloadRequests.some((request) => request.route.endsWith("/cancel"))).toBe(false);
  });

  test("shows the message of the daemon when an action fails", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [fakeDownload({ state: "failed", failure: { code: "hub_failed", message: "The Hub stopped." } })];
    await renderDownloads(daemon);
    const user = userEvent.setup();
    const retry = await screen.findByRole("button", { name: "Retry mapleworks/heron-7b-gguf, Q4_K_M" });
    daemon.refuseDownload = { status: 409, code: "hub_download_state", message: "Spork cannot retry a download that is done." };
    await user.click(retry);

    expect(await screen.findByText("The download did not change.")).toBeInTheDocument();
    expect(screen.getByText("Spork cannot retry a download that is done.")).toBeInTheDocument();
  });

  test("disables the actions of the other rows while one action runs", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [
      fakeDownload({ id: "d-00000001", label: "Q2_K", state: "running" }),
      fakeDownload({ id: "d-00000002", label: "Q3_K", state: "paused" }),
    ];
    // The pause of the first row waits until the test lets it go.
    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = () => resolve();
    });
    await renderDownloads(daemon, async (input, init) => {
      if (init.method === "POST" && input.endsWith("/d-00000001/pause")) {
        await held;
      }
      return daemon.fetch(input, init);
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Pause mapleworks/heron-7b-gguf, Q2_K" }));

    // The pressed button stays enabled, so it keeps the focus. A press on it does nothing while it is busy.
    const pressed = await screen.findByRole("button", { name: "Pause mapleworks/heron-7b-gguf, Q2_K" });
    expect(pressed).not.toBeDisabled();
    expect(pressed).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("button", { name: "Resume mapleworks/heron-7b-gguf, Q3_K" })).toBeDisabled();
    release();
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Resume mapleworks/heron-7b-gguf, Q3_K" })).toBeEnabled(),
    );
  });

  test("a new state that comes before the answer keeps the busy button", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [fakeDownload({ state: "running" })];
    const hold = holdPauseAnswer(daemon, true);
    await renderDownloads(daemon, hold.handler);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Pause mapleworks/heron-7b-gguf, Q4_K_M" }));

    // The list shows the paused download while the answer to the pause is still held.
    const resume = await screen.findByRole("button", { name: "Resume mapleworks/heron-7b-gguf, Q4_K_M" });
    expect(resume).not.toBeDisabled();
    expect(resume).toHaveAttribute("aria-busy", "true");
    expect(resume).toHaveFocus();
    hold.release();
    await waitFor(() => expect(screen.getByRole("button", { name: "Resume mapleworks/heron-7b-gguf, Q4_K_M" })).toBeEnabled());
    expect(screen.getByText("Paused")).toBeInTheDocument();
  });

  test("a second press of the busy button sends no second request", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [fakeDownload({ state: "running" })];
    const hold = holdPauseAnswer(daemon, false);
    await renderDownloads(daemon, hold.handler);
    const user = userEvent.setup();
    const pause = await screen.findByRole("button", { name: "Pause mapleworks/heron-7b-gguf, Q4_K_M" });
    await user.click(pause);
    await user.click(pause);

    hold.release();
    await waitFor(() => expect(screen.getByRole("button", { name: "Resume mapleworks/heron-7b-gguf, Q4_K_M" })).toBeEnabled());
    const pauses = daemon.downloadRequests.filter((request) => request.route.endsWith("/pause"));
    expect(pauses).toHaveLength(1);
  });

  test("a pause keeps the focus on the button, which then says Resume", async () => {
    const daemon = downloadDaemon();
    daemon.hubDownloads = [fakeDownload({ state: "running" })];
    await renderDownloads(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Pause mapleworks/heron-7b-gguf, Q4_K_M" }));

    const resume = await screen.findByRole("button", { name: "Resume mapleworks/heron-7b-gguf, Q4_K_M" });
    expect(resume).toHaveFocus();
  });

  test("says when the list is empty", async () => {
    await renderDownloads();
    expect(await screen.findByText("No downloads yet")).toBeInTheDocument();
  });

  test("shows nothing without the download manager", async () => {
    const daemon = new FakeDaemon();
    await renderDownloads(daemon);
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(daemon.downloadRequests).toEqual([]);
  });
});
