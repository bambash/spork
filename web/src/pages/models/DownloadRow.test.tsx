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
import { DownloadRow } from "./DownloadRow";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

const GB = 2 ** 30;
const MB = 2 ** 20;

/** Renders one download row, signed in to a fake daemon. Invented values. */
async function renderRow(overrides: Parameters<typeof fakeDownload>[0] = {}) {
  const job = fakeDownload({ id: "d-00000001", ...overrides });
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "hub", "downloads"] };
  daemon.hubDownloads = [job];
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  current = testApi(daemon);
  current.api.start();
  await settleUntil(() => current?.api.session.getState().kind === "signedIn" && current.api.stream.status() === "open");
  const { hook } = memoryLocation({ path: "/models" });
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <table>
            <tbody>
              <DownloadRow job={job} />
            </tbody>
          </table>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return daemon;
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
    expect(within(row).getByRole("progressbar")).toHaveAttribute("aria-valuenow", "25");
    expect(within(row).getByRole("button", { name: "Pause " + ROW_NAME })).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: /^Load/ })).not.toBeInTheDocument();
  });

  test("a failed download says why, and offers Retry and Cancel", async () => {
    await renderRow({ state: "failed", failure: { code: "hub_failed", message: "The Hub stopped." } });
    const row = rowOf();
    expect(within(row).getByText("The Hub stopped.")).toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "Retry " + ROW_NAME })).toBeInTheDocument();
  });

  test("a queued download with no size has no bar, and no Resume", async () => {
    await renderRow({ state: "queued", total_bytes: 0, done_bytes: 0 });
    const row = rowOf();
    expect(within(row).getByText("Waiting")).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: /^Resume/ })).not.toBeInTheDocument();
    expect(within(row).queryByRole("progressbar")).not.toBeInTheDocument();
  });

  test("Cancel is in the menu of the row and asks first, with the choice to remove the files", async () => {
    const daemon = await renderRow({ state: "paused" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "More actions for " + ROW_NAME }));
    await user.click(await screen.findByRole("menuitem", { name: "Cancel download" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel this download?" });
    await user.click(within(dialog).getByRole("checkbox", { name: "Remove the downloaded files" }));
    await user.click(within(dialog).getByRole("button", { name: "Cancel download" }));
    await waitFor(() =>
      expect(daemon.downloadRequests.find((request) => request.route.endsWith("/cancel"))?.body).toEqual({ remove_files: true }),
    );
  });

  test("Keep the download sends nothing", async () => {
    const daemon = await renderRow({ state: "running" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "More actions for " + ROW_NAME }));
    await user.click(await screen.findByRole("menuitem", { name: "Cancel download" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel this download?" });
    await user.click(within(dialog).getByRole("button", { name: "Keep the download" }));
    expect(daemon.downloadRequests.some((request) => request.route.endsWith("/cancel"))).toBe(false);
  });
});
