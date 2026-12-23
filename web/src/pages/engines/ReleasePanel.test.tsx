import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import {
  EngineChecksumForge,
  EngineChecksumPublisher,
  EngineChecksumSigned,
  EngineReleaseBlockedNotAccepted,
  type EngineRepository,
  type Engine,
  type EngineInstall,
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
});

/** Renders the page. By default every closed part is opened, so a test reads the content; pass false to see the default view. */
async function renderEngines(daemon: FakeDaemon, opened = true) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/engines" });
  const result = render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Engines />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  if (opened) {
    await waitFor(() => expect(screen.queryByText("Looking for the engine copies")).not.toBeInTheDocument());
    await openParts();
  }
  return result;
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

/** The releases of Basalt. Invented values. */
function releasesOf(releases: EngineRelease[], extra: Partial<EngineReleases> = {}): EngineReleases {
  return {
    channel: "",
    engine: "basalt", platform: "windows-arm64", checked_at: "2026-01-01T00:00:00Z", check_error: "",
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
  notes: "## Changes\n- invented change", notes_cut: false, signed: true, archive_bytes: 97_051_989,
  installed: false, newer: true, verified: true, installable: true, blocked: "",
};
const older: EngineRelease = { ...newer, version: "0.9.0", tag: "v0.9.0", newer: false, notes: "" };

/** A daemon with the install routes, Basalt with its copy, and the given releases saved. */
function installDaemon(saved: EngineReleases | null = releasesOf([newer, older])): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.engines = [basaltWithCopy];
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
  if (saved !== null) {
    daemon.engineReleases.basalt = saved;
  }
  return daemon;
}

describe("the releases of Basalt", () => {
  test("sends no check before the user asks", async () => {
    const daemon = installDaemon(null);
    const user = userEvent.setup();
    await renderEngines(daemon);
    expect(
      await screen.findByText("Spork has not checked for releases yet. It checks only when you ask."),
    ).toBeInTheDocument();
    expect(daemon.releaseReads).toEqual(["cache"]);

    await user.click(screen.getByRole("button", { name: "Check for updates" }));
    expect(await screen.findByText(/Last checked/)).toBeInTheDocument();
    await waitFor(() => expect(daemon.releaseReads).toEqual(["cache", "refresh"]));
  });

  test("updates in one click and makes the new copy the default, without a dialog", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    const button = await screen.findByRole("button", { name: "Update Basalt to 0.10.0" });
    const panel = screen.getByRole("region", { name: "Releases" });
    expect(within(panel).getByText(/makes it the default/)).toBeInTheDocument();
    expect(within(panel).getByText(/is not stopped/)).toBeInTheDocument();

    await user.click(button);
    await waitFor(() => expect(daemon.installRequests).toEqual([{ version: "0.10.0", make_default: true, repository: "example/basalt" }]));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(await screen.findByText(/Installing Basalt 0.10.0/)).toBeInTheDocument();
    expect(screen.getByText("Read and verify the release: waiting")).toBeInTheDocument();
  });

  test("installs another release without changing the default", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    const list = await screen.findByRole("list", { name: "Other releases" });
    await user.click(within(list).getByRole("button", { name: "Install Basalt 0.9.0" }));
    await waitFor(() => expect(daemon.installRequests).toEqual([{ version: "0.9.0", make_default: false, repository: "example/basalt" }]));
  });

  test("makes a plain install when there is no default copy", async () => {
    const daemon = installDaemon();
    daemon.engines = [{ ...basaltWithCopy, installations: [{ ...defaultCopy, default: false }] }];
    await renderEngines(daemon);
    expect(await screen.findByRole("button", { name: "Install Basalt 0.10.0" })).toBeInTheDocument();
    expect(screen.getByText(/does not change the default/)).toBeInTheDocument();
  });

  test("shows the progress and the output, and cancels", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await screen.findByText(/Installing Basalt 0.10.0/);

    daemon.updateInstall("basalt", {
      steps: [
        { name: "release", state: "done", done_bytes: 0, total_bytes: 0, note: "" },
        { name: "download", state: "running", done_bytes: 50, total_bytes: 100, note: "" },
      ],
      log_tail: ["Resolved 12 packages"],
    });
    expect(await screen.findByRole("meter", { name: "Download the archive" })).toBeInTheDocument();
    expect(screen.getByText("Resolved 12 packages")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Cancel the install of Basalt 0.10.0" }));
    expect(await screen.findByText("The install of Basalt 0.10.0 was cancelled")).toBeInTheDocument();
  });

  test("shows the progress of the download of the libraries", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await screen.findByText(/Installing Basalt 0.10.0/);

    daemon.updateInstall("basalt", {
      steps: [
        { name: "release", state: "done", done_bytes: 0, total_bytes: 0, note: "" },
        { name: "libraries", state: "running", done_bytes: 25, total_bytes: 100, note: "" },
      ],
    });
    expect(await screen.findByRole("meter", { name: "Get the NVIDIA libraries" })).toBeInTheDocument();
  });

  test("shows the result of a done update", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await screen.findByText(/Installing Basalt 0.10.0/);
    const before = daemon.engineReads;

    daemon.updateInstall(
      "basalt",
      { state: "done", made_default: true, ended_at: "2026-01-01T00:05:00Z" },
      true,
    );
    expect(await screen.findByText("It is the default now. The model that runs now keeps its engine until it is loaded again.")).toBeInTheDocument();
    expect(screen.getByText("Basalt 0.10.0 is installed")).toBeInTheDocument();
    await waitFor(() => expect(daemon.engineReads).toBeGreaterThan(before));
  });

  test("shows a failed install with its step and its lines", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await screen.findByText(/Installing Basalt 0.10.0/);

    daemon.updateInstall(
      "basalt",
      {
        state: "failed",
        failed_step: "doctor",
        code: "doctor_failed",
        message: "The doctor found a problem.",
        detail: "cuBLAS: an invented problem line",
      },
      true,
    );
    expect(await screen.findByText("The install of Basalt 0.10.0 failed")).toBeInTheDocument();
    expect(screen.getByText("Step: Run the engine's own check. Spork removed what it had written.")).toBeInTheDocument();
    expect(screen.getByText("cuBLAS: an invented problem line")).toBeInTheDocument();
  });

  test("a session of another device cannot install", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { can_install: false }));
    await renderEngines(daemon);
    expect(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" })).toBeDisabled();
    expect(
      screen.getByText("Only a workbench that signed in on the machine that runs Spork can install an engine."),
    ).toBeInTheDocument();
  });

  test("draws the notes without HTML", async () => {
    const daemon = installDaemon(
      releasesOf([{ ...newer, notes: "<img src=x onerror=alert(1)> invented" }, older]),
    );
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByText("What changed"));
    expect(await screen.findByText(/invented/)).toBeInTheDocument();
    expect(document.querySelector("img")).toBeNull();
  });

  test("shows no release section without the feature", async () => {
    const daemon = installDaemon();
    daemon.meta = { ...fakeMeta };
    await renderEngines(daemon);
    await screen.findByRole("group", { name: "Basalt" });
    expect(screen.queryByRole("button", { name: "Check for updates" })).not.toBeInTheDocument();
    expect(daemon.releaseReads).toEqual([]);
  });
});

/** A job that runs, with its first step running. Invented values. */
function runningJob(): EngineInstall {
  return {
    id: "j-0a1b2c3d4e5f", engine: "basalt", version: "0.10.0", make_default: true, state: "running",
    steps: [
      { name: "release", state: "done", done_bytes: 0, total_bytes: 0, note: "" },
      { name: "download", state: "running", done_bytes: 0, total_bytes: 0, note: "" },
      { name: "unpack", state: "waiting", done_bytes: 0, total_bytes: 0, note: "" },
    ],
    log_tail: ["Invented log line"], warnings: [], failed_step: "", code: "", message: "", detail: "",
    copy_id: "", folder: "", previous_default_version: "0.8.0", made_default: false, default_error: "",
    running_on_previous: false, started_at: "2026-01-01T00:00:00Z", ended_at: null,
  };
}

describe("the install views", () => {
  test("announces only the title and the current step, not the log", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await screen.findByText(/Installing Basalt 0.10.0/);
    daemon.updateInstall("basalt", {
      steps: [
        { name: "release", state: "done", done_bytes: 0, total_bytes: 0, note: "" },
        { name: "download", state: "running", done_bytes: 0, total_bytes: 0, note: "" },
      ],
      log_tail: ["Resolved 12 packages"],
    });

    const live = await screen.findByText(/Now: Download the archive/);
    expect(live).toHaveAttribute("role", "status");
    expect(live.textContent).not.toContain("Resolved 12 packages");
    expect(screen.getByText("Resolved 12 packages")).not.toHaveAttribute("role", "status");
  });

  test("shows the log and the code of a failed install with no detail", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await screen.findByText(/Installing Basalt 0.10.0/);
    daemon.updateInstall(
      "basalt",
      { state: "failed", failed_step: "doctor", code: "doctor_failed", message: "The doctor found a problem.", detail: "", log_tail: ["Invented tail line"] },
      true,
    );
    expect(await screen.findByText("The install of Basalt 0.10.0 failed")).toBeInTheDocument();
    expect(screen.getByText("Code: doctor_failed")).toBeInTheDocument();
    expect(screen.getByText("Invented tail line")).toBeInTheDocument();
  });

  test("shows the daemon's message when it refuses an install", async () => {
    const daemon = installDaemon();
    daemon.refuseInstall = { status: 409, code: "engine_version_installed", message: "Basalt 0.10.0 is already here." };
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    expect(await screen.findByText("The install did not start")).toBeInTheDocument();
    expect(screen.getByText("Basalt 0.10.0 is already here.")).toBeInTheDocument();
  });

  test("attaches to an install that another tab started, with no failure notice", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    const button = await screen.findByRole("button", { name: "Update Basalt to 0.10.0" });
    // The other tab starts a job that this page does not know yet: no event reaches it.
    daemon.engineInstalls.basalt = [runningJob()];
    await user.click(button);
    expect(await screen.findByText(/Installing Basalt 0.10.0/)).toBeInTheDocument();
    expect(screen.queryByText("The install did not start")).not.toBeInTheDocument();
  });

  test("shows a running install when the page mounts, with no click", async () => {
    const daemon = installDaemon();
    daemon.engineInstalls.basalt = [runningJob()];
    await renderEngines(daemon);
    expect(await screen.findByText(/Installing Basalt 0.10.0/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Cancel the install of Basalt 0.10.0" })).toBeInTheDocument();
  });

  test("shows the daemon's message when it refuses a cancel, and the job keeps running", async () => {
    const daemon = installDaemon();
    daemon.engineInstalls.basalt = [runningJob()];
    daemon.refuseCancel = { status: 409, code: "engine_install_ended", message: "The install has ended already." };
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Cancel the install of Basalt 0.10.0" }));
    expect(await screen.findByText("The install was not cancelled")).toBeInTheDocument();
    expect(screen.getByText("The install has ended already.")).toBeInTheDocument();
    expect(screen.getByText(/Installing Basalt 0.10.0/)).toBeInTheDocument();
  });
});

describe("releases that Spork cannot verify or install", () => {
  test("a release that Spork cannot install has its button off and says why", async () => {
    const daemon = installDaemon(
      releasesOf(
        [
          { ...newer, verified: false, installable: false, blocked: "not_accepted" },
          { ...older, verified: false, installable: false, blocked: "no_archive", archive_bytes: 0 },
        ],
        { trust: "not_accepted" },
      ),
    );
    await renderEngines(daemon);
    expect(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" })).toBeDisabled();
    const panel = screen.getByRole("region", { name: "Releases" });
    expect(
      within(panel).getByText(
        "Spork cannot verify this release, and the repository is not accepted. Accept the repository to install it.",
      ),
    ).toBeInTheDocument();
    const list = screen.getByRole("list", { name: "Other releases" });
    expect(within(list).getByRole("button", { name: "Install Basalt 0.9.0" })).toBeDisabled();
    expect(within(list).getByText("This release has no archive for this machine.")).toBeInTheDocument();
  });

  test("an unverified install asks first and says that the release is not verified", async () => {
    const daemon = installDaemon(
      releasesOf([{ ...newer, verified: false, signed: false }, older], {
        trust: "accepted",
        repository: "someone/basalt-fork",
      }),
    );
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    let dialog = await screen.findByRole("alertdialog", { name: "Install a release that Spork cannot verify?" });
    expect(
      within(dialog).getByText(/^Basalt 0\.10\.0 comes from someone\/basalt-fork\. Spork cannot verify this release\./),
    ).toBeInTheDocument();
    expect(within(dialog).getByText("Installing it runs its code on this machine.")).toBeInTheDocument();
    expect(within(dialog).queryByText(/signed manifest/)).not.toBeInTheDocument();

    await user.click(within(dialog).getByRole("button", { name: "Do not install" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(daemon.installRequests).toEqual([]);

    await user.click(screen.getByRole("button", { name: "Update Basalt to 0.10.0" }));
    dialog = await screen.findByRole("alertdialog", { name: "Install a release that Spork cannot verify?" });
    await user.click(within(dialog).getByRole("button", { name: "Update Basalt to 0.10.0" }));
    await waitFor(() =>
      expect(daemon.installRequests).toEqual([{ version: "0.10.0", make_default: true, repository: "someone/basalt-fork" }]),
    );
  });

  test("offers the latest release of another repository, not as an update", async () => {
    const daemon = installDaemon(
      releasesOf([{ ...newer, newer: false }], {
        default_comparable: false,
        repository: "someone/basalt-fork",
        latest: "0.10.0",
      }),
    );
    await renderEngines(daemon);
    expect(await screen.findByText(/^Latest release of someone\/basalt-fork: 0\.10\.0\./)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Install Basalt 0.10.0" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Update/ })).not.toBeInTheDocument();
  });

  test("says that Spork checks the signature of a signed release from another repository", async () => {
    const daemon = installDaemon(
      releasesOf([{ ...newer, verified: false, installable: false, blocked: "not_accepted" }], {
        trust: "not_accepted",
        repository: "someone/basalt-mirror",
      }),
    );
    await renderEngines(daemon);
    expect(
      await screen.findByText(
        "Releases here carry a signed manifest. Spork checks the signature during the install, and an install whose signature passes counts as verified.",
      ),
    ).toBeInTheDocument();
  });
});

describe("where the checksum and the build of a release come from", () => {
  const forgeText =
    "The checksum comes from GitHub, not from the publisher. It proves the download is complete. It does not prove who built the files.";
  const publisherText =
    "The checksum comes from the publisher's manifest in the same release. It proves the download is complete. It does not prove who published it.";

  test("a release with a GitHub checksum says so in the list and in the dialog", async () => {
    const daemon = installDaemon(
      releasesOf([{ ...newer, checksum: EngineChecksumForge, verified: false, signed: false }, older], {
        channel: "upstream",
        repository: "ggml-org/llama.cpp",
        trust: "accepted",
      }),
    );
    const user = userEvent.setup();
    await renderEngines(daemon);
    const panel = await screen.findByRole("region", { name: "Releases" });
    expect(await screen.findByText("Build: Upstream")).toBeInTheDocument();
    expect(within(panel).getByText(forgeText)).toBeInTheDocument();

    await user.click(within(panel).getByRole("button", { name: "Update Basalt to 0.10.0" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install a release that Spork cannot verify?" });
    expect(within(dialog).getByText(forgeText)).toBeInTheDocument();
    expect(within(dialog).getByText(/^Basalt 0\.10\.0 comes from ggml-org\/llama\.cpp\./)).toBeInTheDocument();
    expect(within(dialog).queryByText(/signed manifest/)).not.toBeInTheDocument();
  });

  test("a release with a publisher's checksum says so in the dialog", async () => {
    const daemon = installDaemon(
      releasesOf([{ ...newer, checksum: EngineChecksumPublisher, verified: false, signed: false }, older], {
        channel: "unsloth",
        repository: "unslothai/basalt",
        trust: "accepted",
      }),
    );
    const user = userEvent.setup();
    await renderEngines(daemon);
    const panel = await screen.findByRole("region", { name: "Releases" });
    expect(await screen.findByText("Build: Unsloth")).toBeInTheDocument();
    expect(within(panel).getByText(publisherText)).toBeInTheDocument();

    await user.click(within(panel).getByRole("button", { name: "Update Basalt to 0.10.0" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install a release that Spork cannot verify?" });
    expect(within(dialog).getByText(publisherText)).toBeInTheDocument();
  });

  test.each([
    ["forge_digest", EngineChecksumForge, forgeText],
    ["publisher_manifest", EngineChecksumPublisher, publisherText],
  ])("the dialog of a %s release says the checksum source once, in the sentence", async (_name, checksum, sentence) => {
    const daemon = installDaemon(
      releasesOf([{ ...newer, checksum, verified: false, signed: false }, older], { trust: "accepted" }),
    );
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install a release that Spork cannot verify?" });
    expect(within(dialog).getByText("Spork cannot check who published this release.", { exact: false })).toBeInTheDocument();
    expect(within(dialog).getByText(sentence)).toBeInTheDocument();
    expect(dialog.textContent).not.toContain("from the same release");
  });

  test("the dialog of an older release row shows its checksum sentence", async () => {
    const daemon = installDaemon(
      releasesOf([newer, { ...older, checksum: EngineChecksumForge, verified: false, signed: false }], {
        channel: "upstream",
        trust: "accepted",
      }),
    );
    const user = userEvent.setup();
    await renderEngines(daemon);
    const list = await screen.findByRole("list", { name: "Other releases" });
    await user.click(within(list).getByRole("button", { name: "Install Basalt 0.9.0" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install a release that Spork cannot verify?" });
    expect(within(dialog).getByText(forgeText)).toBeInTheDocument();
    expect(within(dialog).getByText(/^Basalt 0\.9\.0 comes from example\/basalt\./)).toBeInTheDocument();
  });

  test("a checksum label that the page does not know gets one plain line in the list and in the dialog", async () => {
    const daemon = installDaemon(
      releasesOf([{ ...newer, checksum: "a_future_label", verified: false, signed: false }, older], { trust: "accepted" }),
    );
    const user = userEvent.setup();
    await renderEngines(daemon);
    const panel = await screen.findByRole("region", { name: "Releases" });
    expect(await within(panel).findByText("Spork checks the download against a checksum.")).toBeInTheDocument();
    await user.click(within(panel).getByRole("button", { name: "Update Basalt to 0.10.0" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install a release that Spork cannot verify?" });
    expect(within(dialog).getByText("Spork checks the download against a checksum.")).toBeInTheDocument();
    expect(within(dialog).getByText(/^Basalt 0\.10\.0 comes from example\/basalt\. Spork cannot check who published this release\./)).toBeInTheDocument();
  });

  test("a channel that the page does not know names no build", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { channel: "a_future_source" }));
    await renderEngines(daemon);
    const panel = await screen.findByRole("region", { name: "Releases" });
    expect(await within(panel).findByRole("button", { name: "Update Basalt to 0.10.0" })).toBeEnabled();
    expect(within(panel).queryByText(/^Build: /)).not.toBeInTheDocument();
  });

  test("the dialog names the repository it opened with, even after the answer changes under it", async () => {
    const daemon = installDaemon(
      releasesOf([{ ...newer, checksum: EngineChecksumForge, verified: false, signed: false }, older], {
        repository: "ggml-org/llama.cpp",
        trust: "accepted",
      }),
    );
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install a release that Spork cannot verify?" });
    expect(within(dialog).getByText(/^Basalt 0\.10\.0 comes from ggml-org\/llama\.cpp\./)).toBeInTheDocument();

    const reads = daemon.releaseReads.length;
    daemon.engineReleases.basalt = { ...daemon.engineReleases.basalt!, repository: "someone/other-build" };
    await user.click(screen.getByRole("button", { name: "Check for updates", hidden: true }));
    await waitFor(() => expect(daemon.releaseReads.length).toBeGreaterThan(reads));
    expect(within(dialog).getByText(/^Basalt 0\.10\.0 comes from ggml-org\/llama\.cpp\./)).toBeInTheDocument();
  });

  test("a release with an empty checksum label offers no install", async () => {
    const daemon = installDaemon(releasesOf([{ ...newer, checksum: "", verified: true }, older]));
    await renderEngines(daemon);
    const panel = await screen.findByRole("region", { name: "Releases" });
    expect(await within(panel).findByRole("button", { name: "Update Basalt to 0.10.0" })).toBeDisabled();
    expect(
      within(panel).getByText(
        "This release has no checksum file, so Spork cannot check the download. Spork never installs such a release.",
      ),
    ).toBeInTheDocument();
  });

  test("a release of an engine with no source names no build and no checksum sentence", async () => {
    const daemon = installDaemon(releasesOf([newer, older], { channel: "" }));
    await renderEngines(daemon);
    const panel = await screen.findByRole("region", { name: "Releases" });
    expect(await within(panel).findByRole("button", { name: "Update Basalt to 0.10.0" })).toBeEnabled();
    expect(within(panel).queryByText(/^Build: /)).not.toBeInTheDocument();
    expect(within(panel).queryByText(/comes from GitHub|publisher's manifest/)).not.toBeInTheDocument();
  });
});

describe("the licence of the libraries that an install downloads", () => {
  // An invented address: the daemon sends the address of the pin, and the page shows it as it is.
  const librariesLicence = "https://example.invalid/libraries-licence";

  test("shows the line and the link before an install of Basalt", async () => {
    const daemon = installDaemon(
      releasesOf([newer, older], { libraries_licence: librariesLicence }),
    );
    await renderEngines(daemon);
    expect(
      await screen.findByText(/If this machine has no cuBLAS libraries that Basalt can use, the install downloads NVIDIA's package of them/),
    ).toBeInTheDocument();
    const link = screen.getByRole("link", { name: /Read the licence/ });
    expect(link).toHaveAttribute("href", librariesLicence);
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noreferrer noopener");
    // The line is there before any install has started.
    expect(screen.getByRole("button", { name: "Update Basalt to 0.10.0" })).toBeEnabled();
  });

  test("says that the release of an engine with bundled libraries includes them", async () => {
    const llama: Engine = { ...basaltWithCopy, id: "llamacpp", name: "llama.cpp" };
    const daemon = installDaemon(releasesOf([newer, older], { libraries_licence: librariesLicence }));
    daemon.engines = [llama];
    daemon.engineReleases.llamacpp = { ...daemon.engineReleases.basalt!, engine: "llamacpp" };
    daemon.engineRepositories.llamacpp = { ...daemon.engineRepositories.llamacpp!, has_channel: true };
    delete daemon.engineReleases.basalt;
    await renderEngines(daemon);
    expect(
      await screen.findByText(
        "The release of llama.cpp includes NVIDIA CUDA runtime libraries. The NVIDIA CUDA licence applies to them.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/the install downloads NVIDIA's package of them/)).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Read the licence/ })).toHaveAttribute("href", librariesLicence);
  });

  test("shows no line for an engine whose install downloads no libraries", async () => {
    // The daemon leaves libraries_licence out for such an engine.
    await renderEngines(installDaemon(releasesOf([newer, older])));
    expect(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" })).toBeInTheDocument();
    expect(screen.queryByText(/the install downloads NVIDIA's package of them/)).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Read the licence/ })).not.toBeInTheDocument();
  });
});

describe("the end of an install", () => {
  test("shows a skipped check as a note, not as a failure", async () => {
    const daemon = installDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await screen.findByText(/Installing Basalt 0.10.0/);
    const running = daemon.engineInstalls["basalt"]?.at(-1);
    const steps = (running?.steps ?? []).map((step) =>
      step.name === "doctor"
        ? { ...step, state: "skipped", note: "" }
        : { ...step, state: "done" },
    );
    daemon.updateInstall("basalt", { state: "done", made_default: true, steps, ended_at: "2026-01-01T00:05:00Z" }, true);
    expect(await screen.findByText("A model is loaded, so the check did not run.")).toBeInTheDocument();
    expect(screen.getByText("Basalt 0.10.0 is installed")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

describe("the action of the recommended engine", () => {
  test("with no copy, the action is Check for releases, then Install Basalt with its version", async () => {
    const daemon = installDaemon(null);
    daemon.engines = [{ ...basaltWithCopy, installations: [], state: "not_found", folder: "", program: "", version: "" }];
    daemon.engineReleases.basalt = releasesOf([newer, older], { checked_at: null });
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    const action = await screen.findByRole("region", { name: "Releases" });
    await user.click(await within(action).findByRole("button", { name: "Check for releases" }));
    expect(await within(action).findByRole("button", { name: "Install Basalt 0.10.0" })).toBeInTheDocument();
    expect(within(action).getByRole("button", { name: "Check for updates" })).toBeInTheDocument();
    expect(screen.getByText("Install it here, or use a copy that is already on this machine.")).toBeInTheDocument();
  });

  test("a release that waits for the acceptance says so, and a button opens the details at the accept step", async () => {
    const blocked: EngineRelease = {
      ...newer, checksum: EngineChecksumForge, verified: false, signed: false, installable: false,
      blocked: EngineReleaseBlockedNotAccepted,
    };
    const daemon = installDaemon(releasesOf([blocked, older]));
    daemon.engineRepositories.basalt = { ...(daemon.engineRepositories.basalt as EngineRepository), trust: "not_accepted" };
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    const action = await screen.findByRole("region", { name: "Releases" });
    expect(within(action).getByRole("button", { name: "Update Basalt to 0.10.0" })).toBeDisabled();

    await user.click(within(action).getByRole("button", { name: "Open Details and sources to accept the repository" }));
    const accept = await screen.findByRole("button", { name: "Accept unverified installs" });
    expect(accept).toHaveFocus();
    expect(screen.getByRole("button", { name: /^Details and sources/, expanded: true })).toBeInTheDocument();

    await user.click(accept);
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(within(action).getByRole("button", { name: "Update Basalt to 0.10.0" })).toBeEnabled());
  });

  test("the action and the details render apart, and an install still asks first for an unverified release", async () => {
    const unverified: EngineRelease = { ...newer, checksum: EngineChecksumForge, verified: false, signed: false };
    const daemon = installDaemon(releasesOf([unverified, older]));
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    const action = await screen.findByRole("region", { name: "Releases" });
    // The install sits in the action area, outside the closed details.
    await user.click(await within(action).findByRole("button", { name: "Update Basalt to 0.10.0" }));
    expect(await screen.findByRole("alertdialog", { name: "Install a release that Spork cannot verify?" })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(daemon.installRequests).toEqual([]);
    expect(screen.queryByRole("list", { name: "Other releases" })).not.toBeInTheDocument();
  });

  test("a refused install opens the details and shows the refusal outside them", async () => {
    const daemon = installDaemon();
    daemon.refuseInstall = { status: 409, code: "engine_version_installed", message: "Basalt 0.10.0 is already here." };
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    await user.click(await screen.findByRole("button", { name: "Update Basalt to 0.10.0" }));
    expect(await screen.findByText("The install did not start")).toBeVisible();
    expect(screen.getByRole("button", { name: /^Details and sources/, expanded: true })).toBeInTheDocument();
  });
});
