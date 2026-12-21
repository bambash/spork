import { focusManager } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import {
  EngineChecksumSigned,
  EngineRepoNotAccepted,
  type Engine,
  type EngineInstallFacts,
  type EngineInstallation,
  type EngineRelease,
  type EngineReleases,
} from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeMeta } from "../../test/fakeDaemon";
import { openParts } from "../../test/openParts";
import { Engines } from "./Engines";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  focusManager.setFocused(undefined);
});

/** Renders the page with every closed part opened. */
async function renderEngines(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/engines" });
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Engines />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  await waitFor(() => expect(screen.queryByText("Looking for the engine copies")).not.toBeInTheDocument());
  await openParts();
}

/** Sends the window a focus change, as a return to the window does. */
function focusWindow(): void {
  act(() => {
    focusManager.setFocused(false);
  });
  act(() => {
    focusManager.setFocused(true);
  });
}

/** The copy of Basalt that is the default. Invented values. */
const defaultCopy: EngineInstallation = {
  id: "c-1a1b1c1d1e1f2021", folder: "/engines/basalt", program: "/engines/basalt/bin/basalt", version: "0.8.0",
  adopted: true, health: "ok", problems: [], default: true,
};

/** Basalt with one copy, which is the default. Invented values. */
const basaltWithCopy: Engine = {
  id: "basalt", name: "Basalt", formats: ["basalt_pack"], state: "working", folder: "/engines/basalt",
  program: "/engines/basalt/bin/basalt", version: "0.8.0", problem: "",
  installations: [defaultCopy],
};

/** The facts of an engine that needs a confirmation. Invented values. */
const confirmFacts: EngineInstallFacts = {
  advanced: true, needs_confirm: true, download_bytes: 5 * 1024 ** 3, disk_bytes: 10 * 1024 ** 3, minutes: 30,
  hosts: ["files.example.test"], unpinned_packages: false,
};

/** The releases of Basalt. Invented values. */
function releasesOf(releases: EngineRelease[], extra: Partial<EngineReleases> = {}): EngineReleases {
  return {
    channel: "", engine: "basalt", platform: "windows-arm64", checked_at: "2026-01-01T00:00:00Z", check_error: "",
    default_version: "0.8.0", repository: "example/basalt", trust: "verified", default_comparable: true,
    latest: "", can_install: true,
    install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
    releases,
    ...extra,
  };
}

const newer: EngineRelease = {
  checksum: EngineChecksumSigned,
  version: "0.10.0", tag: "v0.10.0", published_at: "2026-01-01T00:00:00Z", prerelease: false,
  notes: "", notes_cut: false, signed: true, archive_bytes: 97_051_989,
  installed: false, newer: true, verified: true, installable: true, blocked: "",
};
const older: EngineRelease = { ...newer, version: "0.9.0", tag: "v0.9.0", newer: false };

/** A daemon with the install routes, Basalt with its copy, and the given releases saved. */
function installDaemon(saved: EngineReleases): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.engines = [basaltWithCopy];
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
  daemon.engineReleases.basalt = saved;
  return daemon;
}

/** The label of the install button of the newest release. */
const updateButton = "Update Basalt to 0.10.0";

/** Invented saved repositories. */
const firstFork = "someone/first-fork";
const secondFork = "someone/second-fork";
const thirdFork = "someone/third-fork";

describe("the install names the repository that the page showed", () => {
  test("an accept dialog sends the repository it opened with, after the saved one changed", async () => {
    const daemon = new FakeDaemon();
    daemon.engines = [basaltWithCopy];
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineRepositories.basalt = {
      ...daemon.engineRepositories.basalt!, saved: firstFork, effective: firstFork, trust: EngineRepoNotAccepted,
    };
    const user = userEvent.setup();
    await renderEngines(daemon);
    const card = await screen.findByRole("group", { name: (name: string) => name.startsWith("Basalt") });
    const region = await within(card).findByRole("region", { name: "Repository" });

    const field = await within(region).findByRole("textbox", { name: "Repository to follow" });
    await user.click(within(region).getByRole("button", { name: "Accept unverified installs" }));
    const dialog = await screen.findByRole("alertdialog", { name: `Accept installs from ${firstFork}?` });

    const reads = daemon.repositoryReads.basalt ?? 0;
    daemon.engineRepositories.basalt = { ...daemon.engineRepositories.basalt!, saved: secondFork, effective: secondFork };
    focusWindow();
    // The field sits under the dialog, but its value still shows the read that the focus started.
    await waitFor(() => expect(daemon.repositoryReads.basalt ?? 0).toBeGreaterThan(reads));
    await waitFor(() => expect(field).toHaveValue(secondFork));

    await user.click(within(dialog).getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(daemon.repositorySaves).toEqual([{ repo: firstFork, accept: true }]));
  });

  test("an install confirmation sends the repository it opened with, after the releases changed", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });

    daemon.engineReleases.basalt = { ...daemon.engineReleases.basalt!, repository: "someone/other-build" };
    const reads = daemon.releaseReads.length;
    focusWindow();
    await waitFor(() => expect(daemon.releaseReads.length).toBeGreaterThan(reads));

    await user.click(within(dialog).getByRole("button", { name: "Install" }));
    await waitFor(() =>
      expect(daemon.installRequests).toEqual([{ version: "0.10.0", make_default: true, repository: "example/basalt", confirm: true }]),
    );
  });

  test("a refusal for another repository reads the page again, shows one notice and installs nothing", async () => {
    const daemon = installDaemon(releasesOf([newer, older]));
    daemon.refuseInstall = {
      status: 409, code: "repository_changed", message: "The repository of Basalt changed since this page read it. Read the page again.",
    };
    const user = userEvent.setup();
    await renderEngines(daemon);
    const reads = daemon.releaseReads.length;
    await user.click(await screen.findByRole("button", { name: updateButton }));

    expect(await screen.findByText("The repository of Basalt changed since this page read it. Read the page again.")).toBeVisible();
    await waitFor(() => expect(daemon.releaseReads.length).toBeGreaterThan(reads));
    expect(daemon.installRequests).toEqual([{ version: "0.10.0", make_default: true, repository: "example/basalt" }]);
    expect(daemon.engineInstalls.basalt ?? []).toEqual([]);
    expect(screen.getAllByText("The repository of Basalt changed since this page read it. Read the page again.")).toHaveLength(1);
  });

  test("the releases and the repository are read again when the window gets focus", async () => {
    const daemon = installDaemon(releasesOf([newer, older]));
    await renderEngines(daemon);
    await screen.findByRole("button", { name: updateButton });
    const reads = daemon.releaseReads.length;
    focusWindow();
    await waitFor(() => expect(daemon.releaseReads.length).toBeGreaterThan(reads));
  });
});

describe("the repository form follows the saved text", () => {
  /** A daemon whose Basalt repository is the given saved text. */
  function forkDaemon(saved: string): FakeDaemon {
    const daemon = installDaemon(releasesOf([newer, older]));
    daemon.engineRepositories.basalt = { ...daemon.engineRepositories.basalt!, saved, effective: saved };
    return daemon;
  }

  /** The repository field of Basalt. */
  async function fieldOf(): Promise<HTMLElement> {
    const card = await screen.findByRole("group", { name: (name: string) => name.startsWith("Basalt") });
    const region = await within(card).findByRole("region", { name: "Repository" });
    return within(region).findByRole("textbox", { name: "Repository to follow" });
  }

  test("shows the new saved text when the owner has typed nothing", async () => {
    const daemon = forkDaemon(firstFork);
    await renderEngines(daemon);
    const field = await fieldOf();
    expect(field).toHaveValue(firstFork);

    daemon.engineRepositories.basalt = { ...daemon.engineRepositories.basalt!, saved: secondFork, effective: secondFork };
    focusWindow();
    await waitFor(() => expect(field).toHaveValue(secondFork));
  });

  test("keeps the text that the owner typed when the saved text changes", async () => {
    const daemon = forkDaemon(firstFork);
    const user = userEvent.setup();
    await renderEngines(daemon);
    const field = await fieldOf();
    await user.clear(field);
    await user.type(field, thirdFork);

    const reads = daemon.repositoryReads.basalt ?? 0;
    daemon.engineRepositories.basalt = { ...daemon.engineRepositories.basalt!, saved: secondFork, effective: secondFork };
    focusWindow();
    await waitFor(() => expect(daemon.repositoryReads.basalt ?? 0).toBeGreaterThan(reads));
    expect(field).toHaveValue(thirdFork);
  });
});
