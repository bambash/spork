import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { App } from "../App";
import { SESSION_KEY } from "../api/session";
import {
  EngineChecksumSigned,
  type Engine,
  type EngineInstall,
  type EngineRelease,
  type EngineReleases,
  type EngineRepository,
  type NotificationEntry,
} from "../api/types.gen";
import { signedInApi, testApi, type TestApi } from "../test/api";
import { settleUntil } from "../test/sessionEnv";
import { FakeDaemon, fakeEngine, fakeMeta, fakeNotification } from "../test/fakeDaemon";

let current: TestApi;

afterEach(() => {
  current.api.stop();
  vi.unstubAllGlobals();
});

/** The cached releases of Basalt with the given releases. Invented values. */
function cachedReleases(releases: EngineRelease[]): EngineReleases {
  return {
    channel: "",
    engine: "basalt", platform: "windows-arm64", checked_at: "2026-01-01T00:00:00Z", check_error: "",
    default_version: "0.9.0", repository: "example/basalt", trust: "verified", default_comparable: true,
    latest: "0.10.0", can_install: true,
    install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
    releases,
  };
}

/** A release of Basalt that Spork verifies. Invented values. */
function verifiedRelease(version: string): EngineRelease {
  return {
    checksum: EngineChecksumSigned,
    version, tag: `v${version}`, published_at: "2026-01-01T00:00:00Z", prerelease: false, notes: "",
    notes_cut: false, signed: true, archive_bytes: 1_048_576, installed: false, newer: true, verified: true,
    installable: true, blocked: "",
  };
}

/** A daemon that keeps notifications and the install routes. Basalt 0.10.0 is cached and verified. */
function withNotifications(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.meta = {
    ...fakeMeta,
    features: [...fakeMeta.features, "notifications"],
  };
  daemon.engineReleases.basalt = cachedReleases([verifiedRelease("0.10.0")]);
  return daemon;
}

/** Renders the App and waits until the event stream is open. */
async function renderApp(daemon: FakeDaemon): Promise<void> {
  vi.stubGlobal("scrollTo", vi.fn());
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/" });
  render(
    <Router hook={hook}>
      <App api={current.api} />
    </Router>,
  );
  await waitFor(() => expect(current.api.stream.status()).toBe("open"), {
    timeout: 15_000,
  });
}

/** Renders the App through a fetch that records the path of each request. Invented values. */
async function renderAppRecording(daemon: FakeDaemon, paths: string[]): Promise<void> {
  vi.stubGlobal("scrollTo", vi.fn());
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  current = testApi(daemon, {
    fetch: (input: string, init: RequestInit) => {
      paths.push(new URL(input, "http://localhost").pathname);
      return daemon.fetch(input, init);
    },
  });
  current.api.start();
  await settleUntil(() => current.api.session.getState().kind === "signedIn" && current.api.stream.status() === "open");
  const { hook } = memoryLocation({ path: "/" });
  render(
    <Router hook={hook}>
      <App api={current.api} />
    </Router>,
  );
  await waitFor(() => expect(current.api.stream.status()).toBe("open"), {
    timeout: 15_000,
  });
}

/** The region of the popups. */
async function popupRegion(): Promise<HTMLElement> {
  return screen.findByRole("region", { name: "New notifications" });
}

/** The notice of an update of Basalt to 0.10.0. Unread, and older than a minute. */
function updateNote(overrides: Partial<NotificationEntry> = {}): NotificationEntry {
  return fakeNotification({
    id: "n-up",
    kind: "engine_update",
    severity: "info",
    target: "engines",
    action: "engine_install",
    params: {
      engine: "basalt",
      engine_name: "Basalt",
      version: "0.10.0",
      current_version: "0.9.0",
    },
    ...overrides,
  });
}

/** A job of Basalt 0.10.0 that runs its download. */
function runningJob(): EngineInstall {
  return {
    id: "j-000000000001",
    engine: "basalt",
    version: "0.10.0",
    make_default: true,
    state: "running",
    steps: [
      {
        name: "release",
        state: "done",
        done_bytes: 0,
        total_bytes: 0,
        note: "",
      },
      {
        name: "download",
        state: "running",
        done_bytes: 40,
        total_bytes: 100,
        note: "",
      },
      {
        name: "unpack",
        state: "waiting",
        done_bytes: 0,
        total_bytes: 0,
        note: "",
      },
    ],
    log_tail: [],
    warnings: [],
    failed_step: "",
    code: "",
    message: "",
    detail: "",
    copy_id: "",
    folder: "",
    previous_default_version: "0.9.0",
    made_default: false,
    default_error: "",
    running_on_previous: false,
    started_at: "2026-01-01T00:00:00Z",
    ended_at: null,
  };
}

describe("the engine update notice", () => {
  test("the button sends exactly one install request, and no confirmation", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    await renderApp(daemon);
    const region = await popupRegion();
    const user = userEvent.setup();
    await user.click(await within(region).findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await waitFor(() => expect(daemon.installRequests).toEqual([{ version: "0.10.0", make_default: true, repository: "example/basalt" }]));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(daemon.installRequests).toHaveLength(1);
  });

  test("a reload finds the running job and shows its progress and Cancel", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.engineInstalls = { basalt: [runningJob()] };
    await renderApp(daemon);
    const region = await popupRegion();
    expect(await within(region).findByText(/^Updating Basalt to 0\.10\.0: /)).toBeInTheDocument();

    expect(within(region).getByRole("meter")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(within(region).getByRole("button", { name: /Cancel/ }));
    await waitFor(() => expect(daemon.engineInstalls["basalt"]?.[0]?.state).toBe("cancelled"));
  });

  test("a 409 shows the running job, not an error", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    await renderApp(daemon);
    const region = await popupRegion();
    // The button shows once the repository and the jobs are read: the job then starts in another page.
    const button = await within(region).findByRole("button", { name: "Update Basalt to 0.10.0" });
    // The job starts in another page while this card still shows the button.
    daemon.engineInstalls = { basalt: [runningJob()] };
    daemon.refuseInstall = {
      status: 409,
      code: "engine_install_running",
      message: "An install of this engine runs.",
    };
    const user = userEvent.setup();
    await user.click(button);
    await waitFor(() => expect(within(region).getByText(/^Updating Basalt to 0\.10\.0: /)).toBeInTheDocument());
    expect(within(region).queryByRole("alert")).not.toBeInTheDocument();
  });

  test("a network session sees only on this machine, and View leads to the release", async () => {
    const daemon = withNotifications();
    daemon.localSessions = false;
    daemon.notifications = [updateNote()];
    await renderApp(daemon);
    const region = await popupRegion();
    expect(
      await within(region).findByText(
        "Only a workbench on the machine that runs Spork can install an engine. View opens the Engines tab of the Models page.",
      ),
    ).toBeInTheDocument();
    expect(within(region).getByRole("link", { name: "View" })).toHaveAttribute(
      "href",
      "/models/engines?engine=basalt&version=0.10.0",
    );
  });

  test("a 403 from the daemon shows only on this machine", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.refuseInstall = {
      status: 403,
      code: "local_session_required",
      message: "Only this machine may do that.",
    };
    await renderApp(daemon);
    const region = await popupRegion();
    const user = userEvent.setup();
    await user.click(await within(region).findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await waitFor(() =>
      expect(
        within(region).getByText(
          "Only a workbench on the machine that runs Spork can install an engine. View opens the Engines tab of the Models page.",
        ),
      ).toBeInTheDocument(),
    );
  });

  test("a failure notice offers Try again with the same request", async () => {
    const daemon = withNotifications();
    daemon.notifications = [
      fakeNotification({
        id: "n-fail",
        kind: "engine_update_failed",
        severity: "problem",
        target: "engines",
        action: "engine_install",
        params: {
          engine: "basalt",
          engine_name: "Basalt",
          version: "0.10.0",
          step: "verify",
          code: "checksum_mismatch",
        },
      }),
    ];
    await renderApp(daemon);
    const region = await popupRegion();
    expect(within(region).getByText("Basalt 0.10.0 was not installed")).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(await within(region).findByRole("button", { name: "Try again" }));
    await waitFor(() => expect(daemon.installRequests).toEqual([{ version: "0.10.0", make_default: true, repository: "example/basalt" }]));
  });

  test("the new default says what runs", async () => {
    const daemon = withNotifications();
    const now = new Date().toISOString();
    daemon.notifications = [
      fakeNotification({
        id: "n-new",
        kind: "engine_updated",
        severity: "info",
        target: "engines",
        created_at: now,
        params: {
          engine: "basalt",
          engine_name: "Basalt",
          version: "0.10.0",
          previous_version: "0.9.0",
          running_on_previous: "true",
        },
      }),
    ];
    await renderApp(daemon);
    const region = await popupRegion();
    expect(within(region).getByText("Basalt 0.10.0 is the default now")).toBeInTheDocument();
    expect(
      within(region).getByText("The model that runs now uses 0.9.0 until it is loaded again."),
    ).toBeInTheDocument();
  });

  test("the new default without a model on the old copy says the next load uses it", async () => {
    const daemon = withNotifications();
    const now = new Date().toISOString();
    daemon.notifications = [
      fakeNotification({
        id: "n-new",
        kind: "engine_updated",
        severity: "info",
        target: "engines",
        created_at: now,
        params: {
          engine: "basalt",
          engine_name: "Basalt",
          version: "0.10.0",
          previous_version: "0.9.0",
          running_on_previous: "false",
        },
      }),
    ];
    await renderApp(daemon);
    const region = await popupRegion();
    expect(within(region).getByText("The next load uses it.")).toBeInTheDocument();
  });
});

describe("the engine update notice, continued", () => {
  test("a double click sends one start", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    await renderApp(daemon);
    const region = await popupRegion();
    const user = userEvent.setup();
    const button = await within(region).findByRole("button", { name: "Update Basalt to 0.10.0" });
    await user.dblClick(button);
    await waitFor(() => expect(daemon.installRequests).toHaveLength(1));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(daemon.installRequests).toHaveLength(1);
  });

  test("a refusal that is not a running job shows the reason of the daemon", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.refuseInstall = {
      status: 409,
      code: "engine_version_installed",
      message: "That version is already installed.",
    };
    await renderApp(daemon);
    const region = await popupRegion();
    const user = userEvent.setup();
    await user.click(await within(region).findByRole("button", { name: "Update Basalt to 0.10.0" }));
    expect(await within(region).findByRole("alert")).toHaveTextContent("That version is already installed.");
  });

  test("a repository_changed refusal shows the daemon's message and starts no job", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.refuseInstall = {
      status: 409,
      code: "repository_changed",
      message: "The repository of basalt changed since this page read it. Read the page again.",
    };
    await renderApp(daemon);
    const region = await popupRegion();
    const user = userEvent.setup();
    await user.click(await within(region).findByRole("button", { name: "Update Basalt to 0.10.0" }));
    expect(await within(region).findByRole("alert")).toHaveTextContent(
      "The repository of basalt changed since this page read it. Read the page again.",
    );
    expect(daemon.installRequests).toEqual([{ version: "0.10.0", make_default: true, repository: "example/basalt" }]);
    expect(daemon.engineInstalls.basalt ?? []).toEqual([]);
  });

  test("a failed copy that is installed but not the default says so, with no install button", async () => {
    const daemon = withNotifications();
    daemon.notifications = [
      fakeNotification({
        id: "n-default",
        kind: "engine_update_failed",
        severity: "problem",
        target: "engines",
        action: "engine_install",
        params: {
          engine: "basalt",
          engine_name: "Basalt",
          version: "0.10.0",
          step: "make_default",
          code: "default_error",
          message: "",
        },
      }),
    ];
    await renderApp(daemon);
    const region = await popupRegion();
    expect(
      await within(region).findByText(
        "Basalt 0.10.0 is installed, but Spork could not make it the default. Make it the default on the Engines tab of the Models page.",
      ),
    ).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
    expect(within(region).getByRole("link", { name: "View" })).toBeInTheDocument();
  });

  test("a failure shows the message of the installer under the title", async () => {
    const daemon = withNotifications();
    daemon.notifications = [
      fakeNotification({
        id: "n-fail",
        kind: "engine_update_failed",
        severity: "problem",
        target: "engines",
        action: "engine_install",
        params: {
          engine: "basalt",
          engine_name: "Basalt",
          version: "0.10.0",
          step: "download",
          code: "download_failed",
          message: "The download stopped at the hub.",
        },
      }),
    ];
    await renderApp(daemon);
    const region = await popupRegion();
    expect(await within(region).findByText(/The download stopped at the hub\./)).toBeInTheDocument();
  });

  test("closing the popup of an update marks it read", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    await renderApp(daemon);
    const region = await popupRegion();
    const user = userEvent.setup();
    await user.click(within(region).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(daemon.notifications[0]?.read).toBe(true));
  });

  test("an unverified release offers no one-click install", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.engineReleases.basalt = {
      channel: "",
      engine: "basalt", platform: "windows-arm64", checked_at: "2026-01-01T00:00:00Z", check_error: "",
      default_version: "0.9.0", repository: "someone/basalt-fork", trust: "accepted", default_comparable: true,
      latest: "0.10.0", can_install: true,
      install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
      releases: [
        {
          checksum: EngineChecksumSigned,
          version: "0.10.0", tag: "v0.10.0", published_at: "2026-01-01T00:00:00Z", prerelease: false, notes: "",
          notes_cut: false, signed: false, archive_bytes: 1_048_576, installed: false, newer: true, verified: false,
          installable: true, blocked: "",
        },
      ],
    };
    await renderApp(daemon);
    const region = await popupRegion();
    expect(await within(region).findByText(/^Spork cannot verify this release, so it does not install it from here\./)).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Update Basalt to 0.10.0" })).not.toBeInTheDocument();
    expect(daemon.installRequests).toEqual([]);
  });
});

describe("the one-click update needs a release that is known to be verified", () => {
  test("a version that the cached list does not hold gets no install button and the note", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.engineReleases.basalt = cachedReleases([verifiedRelease("0.9.0")]);
    await renderApp(daemon);
    const region = await popupRegion();
    expect(
      await within(region).findByText(/^Spork cannot tell here whether this release is verified\./),
    ).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Update Basalt to 0.10.0" })).not.toBeInTheDocument();
    expect(within(region).getByRole("link", { name: "View" })).toBeInTheDocument();
    expect(daemon.installRequests).toEqual([]);
  });

  test("a release with an empty checksum label gets no one-click button, even when verified", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.engineReleases.basalt = cachedReleases([{ ...verifiedRelease("0.10.0"), checksum: "" }]);
    await renderApp(daemon);
    const region = await popupRegion();
    expect(
      await within(region).findByText(
        "This release has no checksum file, so Spork cannot check the download. Spork never installs such a release.",
      ),
    ).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Update Basalt to 0.10.0" })).not.toBeInTheDocument();
    expect(daemon.installRequests).toEqual([]);
  });

  test("an empty cached list gets no install button and the note", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.engineReleases.basalt = cachedReleases([]);
    await renderApp(daemon);
    const region = await popupRegion();
    expect(
      await within(region).findByText(/^Spork cannot tell here whether this release is verified\./),
    ).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Update Basalt to 0.10.0" })).not.toBeInTheDocument();
    expect(daemon.installRequests).toEqual([]);
  });

  test("a failed read of the releases gets no install button and the note", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.engineInstallService = "off";
    await renderApp(daemon);
    const region = await popupRegion();
    expect(
      await within(region).findByText(/^Spork cannot tell here whether this release is verified\./),
    ).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Update Basalt to 0.10.0" })).not.toBeInTheDocument();
    expect(daemon.installRequests).toEqual([]);
  });

  test("a repository with no channel shows the note, no button, and no release or install request", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    daemon.engineRepositories.basalt = { ...(daemon.engineRepositories.basalt as EngineRepository), has_channel: false };
    const paths: string[] = [];
    await renderAppRecording(daemon, paths);
    const region = await popupRegion();
    expect(await within(region).findByText(/^Spork cannot tell here whether this release is verified\./)).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Update Basalt to 0.10.0" })).not.toBeInTheDocument();
    expect(paths).toContain("/api/v1/engines/basalt/repository");
    expect(paths.filter((path) => /^\/api\/v1\/engines\/basalt\/(releases|installs)$/.test(path))).toEqual([]);
    expect(daemon.installRequests).toEqual([]);
  });

  test("a verified release in the cached list keeps the one-click button and posts the install", async () => {
    const daemon = withNotifications();
    daemon.notifications = [updateNote()];
    await renderApp(daemon);
    const region = await popupRegion();
    const user = userEvent.setup();
    await user.click(await within(region).findByRole("button", { name: "Update Basalt to 0.10.0" }));
    await waitFor(() => expect(daemon.installRequests).toEqual([{ version: "0.10.0", make_default: true, repository: "example/basalt" }]));
  });

  test("the retry of a failed update with a version the cached list does not hold has no button", async () => {
    const daemon = withNotifications();
    daemon.notifications = [
      fakeNotification({
        id: "n-fail",
        kind: "engine_update_failed",
        severity: "problem",
        target: "engines",
        action: "engine_install",
        params: {
          engine: "basalt",
          engine_name: "Basalt",
          version: "0.10.0",
          step: "verify",
          code: "checksum_mismatch",
        },
      }),
    ];
    daemon.engineReleases.basalt = cachedReleases([]);
    await renderApp(daemon);
    const region = await popupRegion();
    expect(
      await within(region).findByText(/^Spork cannot tell here whether this release is verified\./),
    ).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
    expect(daemon.installRequests).toEqual([]);
  });
});

describe("the update notice of an engine that needs a confirmation", () => {
  test("shows no one-click button after a failed read of the releases", async () => {
    const daemon = withNotifications();
    daemon.engineReleases.basalt = {
      ...daemon.engineReleases.basalt!,
      install: { advanced: true, needs_confirm: true, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
    };
    daemon.notifications = [updateNote()];
    daemon.engineInstallService = "off";
    await renderApp(daemon);
    const region = await popupRegion();
    expect(await within(region).findByRole("link", { name: "View" })).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Update Basalt to 0.10.0" })).not.toBeInTheDocument();
    expect(daemon.installRequests).toEqual([]);
  });

  test("shows no one-click button, and View leads to the Engines tab", async () => {
    const daemon = withNotifications();
    daemon.engineReleases.basalt = {
      ...daemon.engineReleases.basalt!,
      install: { advanced: true, needs_confirm: true, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
    };
    daemon.notifications = [updateNote()];
    await renderApp(daemon);
    const region = await popupRegion();
    expect(
      await within(region).findByText(
        "This install needs your confirmation. View opens the Engines tab of the Models page, which shows what it does and asks before it starts.",
      ),
    ).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Update Basalt to 0.10.0" })).not.toBeInTheDocument();
    expect(within(region).getByRole("link", { name: "View" })).toBeInTheDocument();
    expect(daemon.installRequests).toEqual([]);
  });

  test("View opens the row of the engine that the notice names, on the Engines tab", async () => {
    const daemon = withNotifications();
    daemon.engines = [fakeEngine, llamaEngine];
    daemon.engineReleases.llamacpp = {
      channel: "", engine: "llamacpp", platform: "windows-arm64", checked_at: null, check_error: "",
      default_version: "", repository: "example/llama.cpp", trust: "verified", default_comparable: false,
      latest: "", can_install: false,
      install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
      releases: [],
    };
    daemon.notifications = [
      updateNote({
        id: "n-llama",
        params: { engine: "llamacpp", engine_name: "llama.cpp", version: "0.10.0", current_version: "0.9.0" },
      }),
    ];
    await renderApp(daemon);
    const region = await popupRegion();
    const user = userEvent.setup();
    await user.click(await within(region).findByRole("link", { name: "View" }));

    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveAttribute("aria-expanded", "true"));
  });
});

/** An engine that the notice names. Invented values. */
const llamaEngine: Engine = {
  id: "llamacpp", name: "llama.cpp", formats: ["gguf"], state: "working", folder: "/engines/llama",
  program: "/engines/llama/llama-server", version: "0.9.0", problem: "", installations: [],
};
