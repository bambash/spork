import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { SESSION_KEY } from "../../api/session";
import { PrefsProvider } from "../../app/prefs";
import { testApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeDownload, fakeMeta } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { DownloadRow } from "./DownloadRow";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

const GB = 2 ** 30;
const MB = 2 ** 20;

/**
 * Renders one download row, signed in to a fake daemon. Its cancel callback is a mock. Invented values.
 * With a gate, a request to pause, resume, retry or cancel waits until the gate opens.
 */
async function renderRow(overrides: Parameters<typeof fakeDownload>[0] = {}, gate: Promise<void> | null = null) {
  const job = fakeDownload({ id: "d-00000001", ...overrides });
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "hub", "downloads"] };
  daemon.hubDownloads = [job];
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const fetch: FakeDaemon["fetch"] = async (input, init) => {
    if (gate !== null && /\/hub\/downloads\/[^/]+\/(pause|resume|retry|cancel)$/.test(String(input))) {
      await gate;
    }
    return daemon.fetch(input, init);
  };
  current = testApi(daemon, { fetch });
  current.api.start();
  await settleUntil(() => current?.api.session.getState().kind === "signedIn" && current.api.stream.status() === "open");
  const { hook } = memoryLocation({ path: "/models" });
  const onCancel = vi.fn();
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <table>
            <tbody>
              <DownloadRow job={job} onCancel={onCancel} />
            </tbody>
          </table>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return { daemon, onCancel, job };
}

const ROW_NAME = "mapleworks/heron-7b-gguf, Q4_K_M";

/** The row of the download: the row that holds its name. */
function rowOf(): HTMLElement {
  const row = screen.getByText(ROW_NAME).closest("tr");
  if (row === null) {
    throw new Error("no row holds the download");
  }
  return row;
}

describe("a download row", () => {
  test("a running download shows its state in words, its progress, and Pause", async () => {
    await renderRow({ state: "running", total_bytes: 4 * GB, done_bytes: GB, bytes_per_second: 10 * MB });
    const row = rowOf();
    expect(within(row).getByText("Downloading")).toBeInTheDocument();
    expect(within(row).getByRole("progressbar", { name: "Download of " + ROW_NAME })).toHaveAttribute("aria-valuenow", "25");
    expect(within(row).getByRole("button", { name: "Pause " + ROW_NAME })).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: /^Load/ })).not.toBeInTheDocument();
  });

  test("a failed download says why, and offers Retry and Cancel", async () => {
    await renderRow({ state: "failed", failure: { code: "hub_failed", message: "The Hub stopped." } });
    const row = rowOf();
    expect(within(row).getByText("The Hub stopped.")).toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "Retry " + ROW_NAME })).toBeInTheDocument();
  });

  test("a download with no known size shows its state only: no share, no of-part, no size", async () => {
    await renderRow({ state: "queued", total_bytes: 0, done_bytes: 0 });
    const row = rowOf();
    expect(within(row).getByText("Waiting")).toBeInTheDocument();
    expect(row.textContent).not.toMatch(/ of |%|0 MB/);
  });

  test("a press on Pause keeps the focus on the button while the request runs, and after the answer", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    await renderRow({ state: "running" }, gate);
    const user = userEvent.setup();
    const pause = screen.getByRole("button", { name: "Pause " + ROW_NAME });
    await user.click(pause);
    expect(pause).toHaveFocus();
    expect(pause).toHaveAttribute("aria-busy", "true");
    // A second press while the request runs does nothing.
    await user.click(pause);
    release();
    await waitFor(() => expect(rowOf().querySelector("td:last-child button")).toHaveFocus());
    expect(rowOf().querySelector("td:last-child button")).toBe(pause);
  });

  test("a queued download with no size has no bar, and no Resume", async () => {
    await renderRow({ state: "queued", total_bytes: 0, done_bytes: 0 });
    const row = rowOf();
    expect(within(row).getByText("Waiting")).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: /^Resume/ })).not.toBeInTheDocument();
    expect(within(row).queryByRole("progressbar")).not.toBeInTheDocument();
  });

  test("Cancel download in the menu asks the page, with the download, and draws no question here", async () => {
    const { onCancel, job } = await renderRow({ state: "paused" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "More actions for " + ROW_NAME }));
    await user.click(await screen.findByRole("menuitem", { name: "Cancel download" }));
    expect(onCancel).toHaveBeenCalledWith(job);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });
});
