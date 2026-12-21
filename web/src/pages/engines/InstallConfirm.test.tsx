import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import {
  EngineChecksumPublisher,
  EngineChecksumSigned,
  type Engine,
  type EngineInstallFacts,
  type EngineInstallation,
  type EngineRelease,
  type EngineReleases,
} from "../../api/types.gen";
import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeMeta } from "../../test/fakeDaemon";
import { Engines } from "./Engines";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

async function renderEngines(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/engines" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Engines />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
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

/** The facts of an engine that needs a confirmation. Invented values; the hosts are example names. */
const confirmFacts: EngineInstallFacts = {
  advanced: true,
  needs_confirm: true,
  download_bytes: 5 * 1024 ** 3,
  disk_bytes: 10 * 1024 ** 3,
  minutes: 30,
  hosts: ["files.example.invalid", "packages.example.invalid"],
  unpinned_packages: true,
};

const plainFacts: EngineInstallFacts = {
  advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false,
};

/** The releases of Basalt. Invented values. */
function releasesOf(
  releases: EngineRelease[],
  extra: Partial<EngineReleases> = {},
): EngineReleases {
  return {
    channel: "",
    engine: "basalt", platform: "windows-arm64", checked_at: "2026-01-01T00:00:00Z", check_error: "",
    default_version: "0.8.0", repository: "example/basalt", trust: "verified", default_comparable: true,
    latest: "", can_install: true,
    install: plainFacts,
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

/** The button that updates Basalt to 0.10.0, which is the newest release of the list. */
const updateButton = "Update Basalt to 0.10.0";

describe("the confirmation of an install that needs one", () => {
  test("opens the confirmation before the install request", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    expect(dialog).toBeInTheDocument();
    expect(daemon.installRequests).toEqual([]);
  });

  test("sends confirm true only from the dialog", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    await user.click(within(dialog).getByRole("button", { name: "Install" }));
    await waitFor(() =>
      expect(daemon.installRequests).toEqual([{ version: "0.10.0", make_default: true, repository: "example/basalt", confirm: true }]),
    );
  });

  test("Cancel sends nothing", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(daemon.installRequests).toEqual([]);
  });

  test("focus goes to Cancel on open and back to the row button on Cancel", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    const button = await screen.findByRole("button", { name: updateButton });
    await user.click(button);
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toHaveFocus();
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(button).toHaveFocus());
  });

  test("Escape and the close button send nothing", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());

    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    await user.click(within(dialog).getByRole("button", { name: /close/i }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(daemon.installRequests).toEqual([]);
  });

  test("a refusal for a missing confirmation reads the releases again", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    daemon.refuseInstall = { status: 409, code: "engine_install_unconfirmed", message: "The install needs a confirmation." };
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    const reads = daemon.releaseReads.length;
    await user.click(within(dialog).getByRole("button", { name: "Install" }));
    await screen.findByRole("alert");
    await waitFor(() => expect(daemon.releaseReads.length).toBeGreaterThan(reads));
  });

  test("shows sizes and hosts from the facts", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    expect(within(dialog).getByText("Download: about 5 GB.")).toBeInTheDocument();
    expect(within(dialog).getByText("Disk space: about 10 GB.")).toBeInTheDocument();
    expect(within(dialog).getByText("Time: about 30 minutes.")).toBeInTheDocument();
    const hosts = within(dialog).getByText("files.example.invalid").closest("ul");
    expect(hosts?.tagName).toBe("UL");
    const items = within(hosts as HTMLElement).getAllByRole("listitem");
    expect(items.map((item) => item.textContent)).toEqual(["files.example.invalid", "packages.example.invalid"]);
  });

  test("says that the packages are pinned by version when the fact is set", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    expect(
      within(dialog).getByText(
        "The Python packages are pinned by version, not by hash. Spork cannot check that a package is the file its publisher released.",
      ),
    ).toBeInTheDocument();
  });

  test("says nothing about pinning when the fact is not set", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: { ...confirmFacts, unpinned_packages: false } }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    expect(within(dialog).queryByText(/pinned by version/)).not.toBeInTheDocument();
  });

  test("an unverified release of an engine that needs a confirmation shows one dialog with the checksum and the facts", async () => {
    const unverified: EngineRelease = { ...newer, verified: false, signed: false, checksum: EngineChecksumPublisher };
    const daemon = installDaemon(releasesOf([unverified, older], { install: confirmFacts, repository: "someone/basalt-fork" }));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialogs = await screen.findAllByRole("alertdialog");
    expect(dialogs).toHaveLength(1);
    const dialog = dialogs[0] as HTMLElement;
    expect(within(dialog).getByText(/Spork cannot check who published this release\./)).toBeInTheDocument();
    expect(
      within(dialog).getByText(/^The checksum comes from the publisher's manifest in the same release\./),
    ).toBeInTheDocument();
    expect(within(dialog).getByText("Download: about 5 GB.")).toBeInTheDocument();
  });

  test("an engine that needs no confirmation sends no confirm key", async () => {
    const daemon = installDaemon(releasesOf([newer, older]));
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    await waitFor(() => expect(daemon.installRequests).toHaveLength(1));
    expect(daemon.installRequests[0]).not.toHaveProperty("confirm");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  test("shows the plain words when the daemon refuses an install without the confirmation", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { install: confirmFacts }));
    daemon.refuseInstall = {
      status: 409,
      code: "engine_install_unconfirmed",
      message: "The install needs a confirmation.",
    };
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: updateButton }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install Basalt 0.10.0?" });
    await user.click(within(dialog).getByRole("button", { name: "Install" }));
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("Confirm the install first.")).toBeInTheDocument();
    expect(within(alert).queryByText("The install needs a confirmation.")).not.toBeInTheDocument();
  });
});
