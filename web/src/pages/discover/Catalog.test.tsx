import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeCatalog, fakeHubRepo, fakeMeta } from "../../test/fakeDaemon";
import { Discover } from "./Discover";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** A daemon whose meta lists these features after those of fakeMeta. */
function daemonWith(...features: string[]): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, ...features] };
  return daemon;
}

/** Renders the Discover tab signed in to a fake daemon. */
async function renderDiscover(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/discover" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Discover />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

const text = (node: HTMLElement) => (node.textContent ?? "").replaceAll("\u00a0", " ");

/** Waits for the catalog to show its family, and returns the catalog section. */
async function findCatalog(): Promise<HTMLElement> {
  const catalog = await screen.findByRole("region", { name: "Verified models" });
  await within(catalog).findByRole("heading", { name: "Heron 7B", level: 3 });
  return catalog;
}

/** Opens the measured speeds of each variant of the catalog, which sit in closed disclosures. */
async function openSpeeds(catalog: HTMLElement): Promise<void> {
  const user = userEvent.setup();
  for (const button of within(catalog).queryAllByRole("button", { name: /^Measured speeds/ })) {
    if (button.getAttribute("aria-expanded") === "false") {
      await user.click(button);
    }
  }
}

/** Returns the rows of the body of a table: the row header and the cells of each, as text. */
function bodyRows(table: HTMLElement): { header: string; cells: string[] }[] {
  return within(table)
    .getAllByRole("row")
    .slice(1)
    .map((row) => ({
      header: text(within(row).getByRole("rowheader")),
      cells: within(row).getAllByRole("cell").map(text),
    }));
}

/**
 * A catalog of the fake family with a second variant that also has a download
 * source: another invented choice of the same repo, so each variant asks for
 * its own download.
 */
function catalogWithTwoDownloads() {
  const family = fakeCatalog.families[0];
  const first = family?.variants[0];
  if (!family || !first || !first.download) {
    throw new Error("the fake catalog has no variant with a download source");
  }
  const second = {
    ...first,
    id: "heron-7b-q8-0",
    quant: "Q8_0",
    download: { ...first.download, choice: "gguf:heron-7b-Q8_0.gguf", size_bytes: 8_000_000_000 },
  };
  return {
    ...fakeCatalog,
    families: [{ ...family, variants: [first, second] }],
  };
}

describe("the catalog on the Discover tab", () => {
  test("keeps the busy state of a download while another variant starts one", async () => {
    const daemon = daemonWith("hub", "catalog", "downloads");
    daemon.catalog = catalogWithTwoDownloads();
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    const user = userEvent.setup();
    expect(await screen.findByText("No downloads yet")).toBeInTheDocument();

    let release: () => void = () => undefined;
    daemon.downloadHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const first = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    const second = within(catalog).getByRole("article", { name: "Q8_0, GGUF" });
    const firstButton = within(first).getByRole("button", { name: "Download Heron 7B, Q4_K_M, GGUF" });
    const secondButton = within(second).getByRole("button", { name: "Download Heron 7B, Q8_0, GGUF" });

    await user.click(firstButton);
    await waitFor(() => expect(firstButton).toHaveAttribute("aria-busy", "true"));
    await user.click(secondButton);
    await waitFor(() => expect(secondButton).toHaveAttribute("aria-busy", "true"));
    expect(firstButton).toHaveAttribute("aria-busy", "true");

    // The first variant is busy, so a press on it sends nothing.
    await user.click(firstButton);
    expect(firstButton).toHaveAttribute("aria-busy", "true");
    expect(daemon.downloadRequests.filter((request) => request.route === "POST /api/v1/hub/downloads")).toHaveLength(2);

    release();
    expect(await within(first).findByText("Added to the download list")).toBeInTheDocument();
    expect(await within(second).findByText("Added to the download list")).toBeInTheDocument();
    const adds = daemon.downloadRequests.filter((request) => request.route === "POST /api/v1/hub/downloads");
    expect(adds.map((request) => request.body)).toEqual([
      { repo: fakeHubRepo.id, revision: fakeHubRepo.commit, choice: "gguf:heron-7b-Q4_K_M.gguf" },
      { repo: fakeHubRepo.id, revision: fakeHubRepo.commit, choice: "gguf:heron-7b-Q8_0.gguf" },
    ]);
  });

  test("shows a refusal only at the variant that was refused", async () => {
    const daemon = daemonWith("hub", "catalog", "downloads");
    daemon.catalog = catalogWithTwoDownloads();
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    const user = userEvent.setup();

    // The refusal is for the next request to a download route, so it is set
    // after the page has read the download list.
    expect(await screen.findByText("No downloads yet")).toBeInTheDocument();
    daemon.refuseDownload = {
      status: 409,
      code: "models_dir_missing",
      message: "No main models folder is set. Set it on the Models page.",
    };
    const first = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    const second = within(catalog).getByRole("article", { name: "Q8_0, GGUF" });
    await user.click(within(first).getByRole("button", { name: "Download Heron 7B, Q4_K_M, GGUF" }));
    expect(await within(first).findByText("The download did not start.")).toBeInTheDocument();

    await user.click(within(second).getByRole("button", { name: "Download Heron 7B, Q8_0, GGUF" }));
    expect(await within(second).findByText("Added to the download list")).toBeInTheDocument();
    expect(within(first).getByText("No main models folder is set. Set it on the Models page.")).toBeInTheDocument();
    expect(within(second).queryByText("The download did not start.")).not.toBeInTheDocument();
    expect(within(second).queryByText("No main models folder is set. Set it on the Models page.")).not.toBeInTheDocument();
  });

  test("shows first, with a family, its variants, and speeds that name the machine and the engine", async () => {
    const daemon = daemonWith("hub", "catalog");
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    await openSpeeds(catalog);

    const search = screen.getByRole("search", { name: "Search the Hub" });
    expect(catalog.compareDocumentPosition(search) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(catalog).getByText("Short answers to plain questions.")).toBeInTheDocument();

    const variant = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    expect(within(variant).getByRole("heading", { name: "Q4_K_M, GGUF", level: 4 })).toBeInTheDocument();
    expect(within(variant).getByText("Verified with llamacpp")).toBeInTheDocument();

    const speeds = within(variant).getByRole("table", {
      name: "Measured speeds in tokens per second: Heron 7B, Q4_K_M, GGUF",
    });
    expect(within(speeds).getAllByRole("columnheader").map(text)).toEqual([
      "Measured on",
      "Conversation",
      "Structured",
      "Prose",
      "Prompt processing",
      "Source",
    ]);
    expect(bodyRows(speeds)).toEqual([
      { header: "Testbook 14, llamacpp b1234", cells: ["42.5", "80", "38", "1,500 to 1,800", "Test bench notes"] },
    ]);
    expect(within(catalog).getByRole("article", { name: "NVFP4, Pack" })).toBeInTheDocument();
    expect(daemon.hubRequests).toEqual([]);
  });

  test("Measured speeds is closed and opens to the table", async () => {
    const user = userEvent.setup();
    await renderDiscover(daemonWith("hub", "catalog"));
    const catalog = await findCatalog();
    const variant = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    const button = within(variant).getByRole("button", { name: "Measured speeds for Heron 7B, Q4_K_M, GGUF" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(within(variant).queryByRole("table", { hidden: false })).not.toBeInTheDocument();
    await user.click(button);
    expect(within(variant).getByRole("table", { name: /^Measured speeds in tokens per second/ })).toBeInTheDocument();
  });

  test("with no main folder, each Download is off and says why", async () => {
    const daemon = daemonWith("hub", "catalog", "downloads");
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    const variant = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    expect(within(variant).getByRole("button", { name: /^Download/ })).toBeDisabled();
    expect(within(variant).getByRole("button", { name: /^Download/ })).toHaveAccessibleDescription(
      "Choose a main folder for models first. Choose a folder for models",
    );
    expect(within(variant).getByText("Choose a main folder for models first.")).toBeInTheDocument();
    expect(within(variant).getByRole("link", { name: "Choose a folder for models" })).toHaveAttribute("href", "/models#folders");
  });

  test("shows a range as low to high, and a workload without a speed as no reading", async () => {
    await renderDiscover(daemonWith("hub", "catalog"));
    const catalog = await findCatalog();
    await openSpeeds(catalog);

    const variant = within(catalog).getByRole("article", { name: "NVFP4, Pack" });
    const speeds = within(variant).getByRole("table");
    expect(bodyRows(speeds)).toEqual([
      {
        header: "Testbook 14, basalt, version not recorded",
        cells: ["61", "No reading yet", "No reading yet", "2,400", "FN-92"],
      },
    ]);
    const ranged = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    expect(within(ranged).getByRole("cell", { name: "1,500 to 1,800" })).toBeInTheDocument();
  });

  test("shows the caveat note of a variant with its source", async () => {
    await renderDiscover(daemonWith("hub", "catalog"));
    const catalog = await findCatalog();

    const noted = within(catalog).getByRole("article", { name: "NVFP4, Pack" });
    expect(within(noted).getByText("Note: Needs the newest graphics driver.")).toBeInTheDocument();
    expect(within(noted).getByText("Source: FN-93")).toBeInTheDocument();
    const plain = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    expect(within(plain).queryByText(/^Note:/)).not.toBeInTheDocument();
  });

  test("names the source of each claim as text, with no link", async () => {
    await renderDiscover(daemonWith("hub", "catalog"));
    const catalog = await findCatalog();
    await openSpeeds(catalog);

    expect(within(catalog).getByText("Source: FN-90")).toBeInTheDocument();
    const variant = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    expect(within(variant).getByText("Source: FN-91")).toBeInTheDocument();
    expect(within(variant).getByText("Source: Test bench notes")).toBeInTheDocument();
    expect(within(variant).getByRole("cell", { name: "Test bench notes" })).toBeInTheDocument();
    expect(catalog.querySelector("a")).toBeNull();
  });

  test("says that a variant without a download source has none, and offers no Download", async () => {
    await renderDiscover(daemonWith("hub", "catalog", "downloads"));
    const catalog = await findCatalog();

    const variant = within(catalog).getByRole("article", { name: "NVFP4, Pack" });
    expect(within(variant).getByText("Spork has no download source for this variant yet.")).toBeInTheDocument();
    expect(within(variant).queryByRole("button", { name: /download/i })).not.toBeInTheDocument();
    expect(within(variant).queryByRole("alert")).not.toBeInTheDocument();
  });

  test("downloads a variant with a source with the request of the repo view, and marks it as listed", async () => {
    const daemon = daemonWith("hub", "catalog", "downloads");
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    const user = userEvent.setup();

    const variant = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    expect(text(variant)).toContain("Download size: 4.7 GB");
    const button = within(variant).getByRole("button", { name: "Download Heron 7B, Q4_K_M, GGUF" });
    await user.click(button);

    expect(await within(variant).findByText("Added to the download list")).toBeInTheDocument();
    const add = daemon.downloadRequests.find((request) => request.route === "POST /api/v1/hub/downloads");
    expect(add?.body).toEqual({
      repo: fakeHubRepo.id,
      revision: fakeHubRepo.commit,
      choice: "gguf:heron-7b-Q4_K_M.gguf",
    });
    expect(await within(variant).findByText("In the download list")).toBeInTheDocument();
    await waitFor(() => expect(button).toBeDisabled());
  });

  test("shows the reason when the daemon refuses the download", async () => {
    const daemon = daemonWith("hub", "catalog", "downloads");
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    const user = userEvent.setup();

    // The refusal is for the next request to a download route, so it is set
    // after the page has read the download list.
    expect(await screen.findByText("No downloads yet")).toBeInTheDocument();
    daemon.refuseDownload = {
      status: 409,
      code: "models_dir_missing",
      message: "No main models folder is set. Set it on the Models page.",
    };
    const variant = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    await user.click(within(variant).getByRole("button", { name: "Download Heron 7B, Q4_K_M, GGUF" }));

    expect(await within(variant).findByText("The download did not start.")).toBeInTheDocument();
    expect(within(variant).getByText("No main models folder is set. Set it on the Models page.")).toBeInTheDocument();
  });

  test("shows the size but no Download without the download manager, and the Hub notice without the Hub", async () => {
    const daemon = daemonWith("catalog");
    await renderDiscover(daemon);
    const catalog = await findCatalog();

    const variant = within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
    expect(text(variant)).toContain("Download size: 4.7 GB");
    expect(within(variant).getByText("Downloads are unavailable. Demo mode includes no download client.")).toBeInTheDocument();
    expect(within(variant).queryByRole("button", { name: /download/i })).not.toBeInTheDocument();
    expect(screen.getByText("Hub search is not available")).toBeInTheDocument();
    expect(screen.queryByRole("search", { name: "Search the Hub" })).not.toBeInTheDocument();
    expect(daemon.hubRequests).toEqual([]);
  });

  test("shows only the Hub search without the catalog feature", async () => {
    const daemon = daemonWith("hub", "downloads");
    await renderDiscover(daemon);

    // The empty download list shows once the meta is read.
    expect(await screen.findByText("No downloads yet")).toBeInTheDocument();
    expect(screen.getByRole("search", { name: "Search the Hub" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Verified models" })).not.toBeInTheDocument();
    expect(daemon.catalogReads).toBe(0);
  });

  test("shows no catalog block for an empty catalog", async () => {
    const daemon = daemonWith("hub", "catalog", "downloads");
    daemon.catalog = { ...fakeCatalog, families: [] };
    await renderDiscover(daemon);

    expect(await screen.findByText("No downloads yet")).toBeInTheDocument();
    await waitFor(() => expect(daemon.catalogReads).toBe(1));
    await waitFor(() => expect(screen.queryByRole("region", { name: "Verified models" })).not.toBeInTheDocument());
    expect(screen.getByRole("search", { name: "Search the Hub" })).toBeInTheDocument();
  });

  test("shows no catalog block when the catalog route is not available", async () => {
    const daemon = daemonWith("hub", "catalog", "downloads");
    daemon.catalogService = "off";
    await renderDiscover(daemon);

    expect(await screen.findByText("No downloads yet")).toBeInTheDocument();
    await waitFor(() => expect(daemon.catalogReads).toBe(1));
    await waitFor(() => expect(screen.queryByRole("region", { name: "Verified models" })).not.toBeInTheDocument());
    expect(screen.getByRole("search", { name: "Search the Hub" })).toBeInTheDocument();
  });

  test("keeps the Hub search usable when the catalog cannot be read", async () => {
    const daemon = daemonWith("hub", "catalog");
    daemon.refuseCatalog = { status: 500, code: "internal_error", message: "The catalog broke in a test." };
    await renderDiscover(daemon);

    expect(await screen.findByText("The catalog could not be read.")).toBeInTheDocument();
    expect(screen.getByText("The catalog broke in a test.")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Search" }));
    expect(await screen.findByRole("button", { name: "mapleworks/heron-7b-gguf" })).toBeInTheDocument();
  });
});
