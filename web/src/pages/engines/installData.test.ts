import { describe, expect, test } from "vitest";

import {
  EngineChecksumForge,
  EngineInstallCancelled,
  EngineInstallDone,
  EngineInstallRunning,
  EngineInstallStepUV,
  type Engine,
  type EngineInstall,
  type EngineRelease,
  type EngineReleases,
} from "../../api/types.gen";
import {
  currentInstall,
  installPlan,
  lastEnded,
  newestRelease,
  otherReleases,
  releaseInstallable,
  stepKey,
} from "./installData";

/** A release with invented values. */
function release(version: string, extra: Partial<EngineRelease> = {}): EngineRelease {
  return {
    checksum: "",
    version,
    tag: `v${version}`,
    published_at: "2026-01-01T00:00:00Z",
    prerelease: false,
    notes: "",
    notes_cut: false,
    signed: true,
    archive_bytes: 97_051_989,
    installed: false,
    newer: false,
    verified: true,
    installable: true,
    blocked: "",
    ...extra,
  };
}

/** An engine with one copy, which is the default or not. Invented values. */
function engineWith(defaultCopy: boolean): Engine {
  return {
    id: "basalt",
    name: "Basalt",
    formats: ["basalt_pack"],
    state: "working",
    folder: "/engines/basalt",
    program: "/engines/basalt/bin/basalt",
    version: "0.8.0",
    problem: "",
    installations: [
      {
        id: "c-0a0b0c0d0e0f1011",
        folder: "/engines/basalt",
        program: "/engines/basalt/bin/basalt",
        version: "0.8.0",
        adopted: true,
        health: "ok",
        problems: [],
        default: defaultCopy,
      },
    ],
  };
}

/** A job of an engine with the given state. Invented values. */
function job(id: string, state: string): EngineInstall {
  return {
    id,
    engine: "basalt",
    version: "0.10.0",
    make_default: false,
    state,
    steps: [],
    log_tail: [],
    warnings: [],
    failed_step: "",
    code: "",
    message: "",
    detail: "",
    copy_id: "",
    folder: "",
    previous_default_version: "",
    made_default: false,
    default_error: "",
    running_on_previous: false,
    started_at: "2026-01-01T00:00:00Z",
    ended_at: null,
  };
}

/** A releases answer with invented values. */
function answerOf(releases: EngineRelease[], latest = ""): EngineReleases {
  return {
    channel: "",
    engine: "basalt", platform: "windows-arm64", checked_at: "2026-01-01T00:00:00Z", check_error: "",
    default_version: "0.8.0", repository: "example/basalt", trust: "verified", default_comparable: true,
    latest, can_install: true,
    install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
    releases,
  };
}

describe("newestRelease", () => {
  test("takes the release that the daemon names as the latest", () => {
    const releases = [release("0.11.0-rc.1", { prerelease: true }), release("0.10.0"), release("0.10.1")];
    expect(newestRelease(answerOf(releases, "0.10.1"))?.version).toBe("0.10.1");
  });

  test("without a latest, skips a pre-release and a release that cannot install for a reason other than its repository", () => {
    const releases = [
      release("0.11.0", { installable: false, blocked: "no_checksum" }),
      release("0.10.2", { installable: false, blocked: "no_archive" }),
      release("0.10.1", { prerelease: true }),
      release("0.10.0", { installable: false, blocked: "not_accepted", verified: false }),
    ];
    expect(newestRelease(answerOf(releases))?.version).toBe("0.10.0");
  });

  test("gives null for an empty list", () => {
    expect(newestRelease(answerOf([]))).toBeNull();
  });

  test("a build tag that the daemon calls stable is the latest", () => {
    const stable = release("b13559", { checksum: EngineChecksumForge, prerelease: false });
    const build = release("b13560", { checksum: EngineChecksumForge, prerelease: true });
    expect(newestRelease(answerOf([build, stable], "b13559"))?.version).toBe("b13559");
    expect(newestRelease(answerOf([build, stable], ""))?.version).toBe("b13559");
  });
});

describe("releaseInstallable", () => {
  test("a release with an empty checksum label is not installable, whatever the daemon says", () => {
    expect(releaseInstallable(release("1.0.0", { checksum: "", installable: true }))).toBe(false);
    expect(releaseInstallable(release("1.0.0", { checksum: EngineChecksumForge, installable: true }))).toBe(true);
    expect(releaseInstallable(release("1.0.0", { checksum: EngineChecksumForge, installable: false }))).toBe(false);
  });
});

describe("otherReleases", () => {
  test("leaves out the newest and the installed, keeps a release that cannot install, and keeps at most five", () => {
    const newest = release("0.10.0");
    const releases = [
      newest,
      release("0.9.9", { installed: true }),
      release("0.9.8", { installable: false, blocked: "no_archive" }),
      release("0.9.7"),
      release("0.9.6"),
      release("0.9.5"),
      release("0.9.4"),
      release("0.9.3"),
    ];
    expect(otherReleases(releases, newest).map((entry) => entry.version)).toEqual([
      "0.9.8",
      "0.9.7",
      "0.9.6",
      "0.9.5",
      "0.9.4",
    ]);
  });
});

describe("installPlan", () => {
  const newer = release("0.10.0", { newer: true });
  const older = release("0.9.0");

  test("updates and makes the default when the newest is newer than a default copy", () => {
    expect(installPlan(engineWith(true), newer, true)).toEqual({
      kind: "update",
      request: { version: "0.10.0", make_default: true },
    });
  });

  test("only installs when there is no default copy", () => {
    expect(installPlan(engineWith(false), newer, true)).toEqual({
      kind: "install",
      request: { version: "0.10.0", make_default: false },
    });
  });

  test("only installs when the newest is not newer than the default", () => {
    expect(installPlan(engineWith(true), release("0.10.0", { newer: false }), true)).toEqual({
      kind: "install",
      request: { version: "0.10.0", make_default: false },
    });
  });

  test("only installs a release that is not the newest, and never makes it the default", () => {
    expect(installPlan(engineWith(true), older, false)).toEqual({
      kind: "install",
      request: { version: "0.9.0", make_default: false },
    });
  });
});

describe("currentInstall and lastEnded", () => {
  const installs = [
    job("j-000000000001", EngineInstallDone),
    job("j-000000000002", EngineInstallCancelled),
    job("j-000000000003", EngineInstallRunning),
  ];

  test("finds the running job", () => {
    expect(currentInstall(installs)?.id).toBe("j-000000000003");
    expect(currentInstall(installs.slice(0, 2))).toBeNull();
  });

  test("finds the job that ended last, skipping the running one", () => {
    expect(lastEnded(installs)?.id).toBe("j-000000000002");
    expect(lastEnded([])).toBeNull();
  });
});

describe("stepKey", () => {
  test("names the uv step and falls back for an unknown step", () => {
    expect(stepKey(EngineInstallStepUV)).toBe("engines.install.step.uv");
    expect(stepKey("x")).toBe("engines.install.step.other");
  });
});
