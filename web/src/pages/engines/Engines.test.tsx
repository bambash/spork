import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { flushSync } from "react-dom";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Link, Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import {
  EngineChecksumSigned,
  EngineRepoNotAccepted,
  EngineRepoVerified,
  EngineReleaseBlockedNotAccepted,
  type Engine,
  type EngineInstall,
  type EngineInstallation,
  type EngineRelease,
  type EngineReleases,
  type EngineRepository,
  type Model,
} from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, testApi, type TestApi } from "../../test/api";
import { settleUntil } from "../../test/sessionEnv";
import { SESSION_KEY } from "../../api/session";
import { FakeDaemon, fakeMeta, fakeModel } from "../../test/fakeDaemon";
import { openParts } from "../../test/openParts";
import { Engines } from "./Engines";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/**
 * Renders the page at the given address. By default every closed part is
 * opened, so a test reads the content; pass false to see the default view.
 * It returns the history of the address and the way to move the address.
 */
async function renderEngines(daemon = new FakeDaemon(), opened = true, path = "/engines") {
  current = await signedInApi(daemon);
  const location = memoryLocation({ path, record: true });
  const result = render(
    <Router hook={location.hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Engines />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  if (opened) {
    await waitFor(() => expect(screen.queryByText("Looking for the engine copies")).not.toBeInTheDocument());
    // A not-found engine shows its check line until its repository answers, so the parts open once it has.
    await waitFor(() => expect(screen.queryByText(/^Checking whether Spork can install/)).not.toBeInTheDocument());
    await openParts();
  }
  return { ...result, history: location.history ?? [], navigate: location.navigate };
}

/** One engine in each state. Invented values. */
const basalt: Engine = {
  id: "basalt", name: "Basalt", formats: ["basalt_pack"], state: "working", folder: "/engines/basalt",
  program: "/engines/basalt/bin/basalt", version: "0.8.0", problem: "",
  installations: [],
};
const llama: Engine = {
  id: "llamacpp", name: "llama.cpp", formats: ["gguf"], state: "failed", folder: "/engines/llama",
  program: "/engines/llama/llama-server", version: "", problem: "The program did not answer in time.",
  installations: [],
};
const vllm: Engine = {
  id: "vllm", name: "vLLM", formats: ["safetensors"], state: "not_found", folder: "", program: "", version: "",
  problem: "",
  installations: [],
};

/** Models of the engines. Invented values. */
function model(id: string, engine: string): Model {
  return {
    id, name: id, engine, format: "gguf", size_bytes: 1_048_576, context_length: 4096,
    vision: false, demo: false, path: `/models/main/${id}`,
  };
}

/** The answer of the releases of vLLM with the install facts that mark it advanced. Invented values. */
const vllmAdvanced: EngineReleases = {
  channel: "", engine: "vllm", platform: "windows-arm64", checked_at: null, check_error: "",
  default_version: "", repository: "example/vllm", trust: "verified", default_comparable: false,
  latest: "", can_install: false,
  install: { advanced: true, needs_confirm: true, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
  releases: [],
};

/** A release of llama.cpp with invented values. */
function llamaRelease(version: string, installed = false): EngineRelease {
  return {
    version, tag: `v${version}`, published_at: null, prerelease: false, notes: "", notes_cut: false, signed: false,
    archive_bytes: 1_048_576, checksum: "", installed, newer: false, verified: true, installable: true, blocked: "",
  };
}

/** The releases of llama.cpp: the newest is 0.12.0. Invented values. */
function llamaReleases(releases: EngineRelease[]): EngineReleases {
  return {
    channel: "", engine: "llamacpp", platform: "windows-arm64", checked_at: null, check_error: "",
    default_version: "", repository: "example/llama.cpp", trust: "verified", default_comparable: false,
    latest: "0.12.0", can_install: true,
    install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
    releases,
  };
}

/** A fetch that holds the given paths under /api/v1 until release is called. Invented values. */
function holdPaths(
  daemon: FakeDaemon,
  paths: readonly string[],
): { fetch: (input: string, init: RequestInit) => Promise<Response>; release: () => void } {
  let release: () => void = () => undefined;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const fetch = async (input: string, init: RequestInit): Promise<Response> => {
    const path = new URL(input, "http://localhost").pathname;
    if (paths.some((held) => path === `/api/v1${held}`)) {
      await gate;
    }
    return daemon.fetch(input, init);
  };
  return { fetch, release: () => release() };
}

/**
 * A fetch that holds the given paths from the moment that `hold` is called, so
 * a test lets a read answer first and holds the next one. Invented values.
 */
function holdLater(
  daemon: FakeDaemon,
  paths: readonly string[],
): { fetch: (input: string, init: RequestInit) => Promise<Response>; hold: () => void; release: () => void } {
  let holding = false;
  let gate: Promise<void> = Promise.resolve();
  let open: () => void = () => undefined;
  const fetch = async (input: string, init: RequestInit): Promise<Response> => {
    const path = new URL(input, "http://localhost").pathname;
    if (holding && paths.some((held) => path === `/api/v1${held}`)) {
      await gate;
    }
    return daemon.fetch(input, init);
  };
  return {
    fetch,
    hold: () => {
      holding = true;
      gate = new Promise<void>((resolve) => {
        open = resolve;
      });
    },
    release: () => {
      holding = false;
      open();
    },
  };
}

/** A fetch that holds one read of one engine until release is called. Invented values. */
function holdRead(
  daemon: FakeDaemon,
  engine: string,
  part: "releases" | "repository" | "installs",
): { fetch: (input: string, init: RequestInit) => Promise<Response>; release: () => void } {
  return holdPaths(daemon, [`/engines/${engine}/${part}`]);
}

/** The paths of the requests that the page sent, without the prefix of the API. A fetch that holds the given paths, as holdPaths does. Invented values. */
function recordPaths(
  daemon: FakeDaemon,
  held: readonly string[] = [],
): { fetch: (input: string, init: RequestInit) => Promise<Response>; release: () => void; paths: string[] } {
  const gate = holdPaths(daemon, held);
  const paths: string[] = [];
  return {
    paths,
    release: gate.release,
    fetch: (input, init) => {
      paths.push(new URL(input, "http://localhost").pathname.replace(/^\/api\/v1/, ""));
      return gate.fetch(input, init);
    },
  };
}

/** The releases and the installs of an engine, as the paths of the requests name them. */
function isChannelRead(path: string): boolean {
  return /^\/engines\/[^/]+\/(releases|installs)$/.test(path);
}

function holdReleases(daemon: FakeDaemon, engine: string) {
  return holdRead(daemon, engine, "releases");
}

/** Renders the page signed in through the given fetch, at the given address. The content before the page stands for the rest of the app. */
async function renderHeld(
  daemon: FakeDaemon,
  fetch: (input: string, init: RequestInit) => Promise<Response>,
  path: string,
  before: ReactNode = null,
) {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  current = testApi(daemon, { fetch });
  current.api.start();
  await settleUntil(() => current?.api.session.getState().kind === "signedIn" && current.api.stream.status() === "open");
  const location = memoryLocation({ path, record: true });
  render(
    <Router hook={location.hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          {before}
          <Engines />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return { history: location.history ?? [], navigate: location.navigate };
}

/** Waits until the recommended card has read its releases: it then says that the repository has none to install. */
async function settledCard(): Promise<void> {
  await within(await screen.findByRole("region", { name: "Recommended engine" })).findByText(
    "The repository has no release that Spork can install.",
  );
}

/** An address that opens llama.cpp, with the release reads of the recommended engine held. Invented values. */
async function renderHeldAddress(path = "/models/engines?engine=llamacpp", before: ReactNode = null) {
  const daemon = machineDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
  // A checked list with no release: the card then says so once its read has come.
  daemon.engineReleases.basalt = { ...llamaReleases([]), engine: "basalt", repository: "example/basalt", checked_at: "2026-01-01T00:00:00Z" };
  // llama.cpp has a channel, so its row reads its releases: an empty list is a read that works.
  daemon.engineReleases.llamacpp = llamaReleases([]);
  const held = holdReleases(daemon, "basalt");
  const { history } = await renderHeld(daemon, held.fetch, path, before);
  return { ...held, history };
}

describe("the address moves the view once more when the page settles", () => {
  // jsdom has no layout, so the rule is tested with a spy on the scroll of an element.
  const scroll = vi.fn();
  const element = Element.prototype as { scrollIntoView?: unknown };

  afterEach(() => {
    delete element.scrollIntoView;
    scroll.mockClear();
  });

  test("the row is brought into view again when the releases above it settle", async () => {
    element.scrollIntoView = scroll;
    const held = await renderHeldAddress();
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveFocus());
    expect(scroll).toHaveBeenCalledTimes(1);

    held.release();
    await waitFor(() => expect(scroll).toHaveBeenCalledTimes(2));
  });

  test.each(["repository", "installs"] as const)("the second move waits for the %s of the card too, and it leaves the focus alone", async (part) => {
    element.scrollIntoView = scroll;
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    // The badge of the card shows as soon as the releases are read, with the other read still out.
    const releases = llamaReleases([]);
    daemon.engineReleases.basalt = {
      ...releases,
      engine: "basalt",
      repository: "example/basalt",
      checked_at: "2026-01-01T00:00:00Z",
      install: { ...releases.install, advanced: true },
    };
    const held = holdRead(daemon, "basalt", part);
    await renderHeld(daemon, held.fetch, "/models/engines?engine=llamacpp");
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveFocus());
    const card = await screen.findByRole("region", { name: "Recommended engine" });
    // The releases of the card wait for its repository: the badge shows only once the repository answers.
    if (part === "installs") {
      await within(card).findByText("Advanced");
    } else {
      expect(within(card).queryByText("Advanced")).not.toBeInTheDocument();
    }
    expect(scroll).toHaveBeenCalledTimes(1);

    // The person's focus is elsewhere when the card settles: the second move scrolls and takes no focus.
    const folders = screen.getByRole("button", { name: /Engine folders/ });
    folders.focus();
    held.release();
    await waitFor(() => expect(scroll).toHaveBeenCalledTimes(2));
    expect(folders).toHaveFocus();
  });

  test("it does not scroll again after the person pressed a wheel between the two moves", async () => {
    element.scrollIntoView = scroll;
    const held = await renderHeldAddress();
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveFocus());
    expect(scroll).toHaveBeenCalledTimes(1);

    fireEvent.wheel(document.body);
    held.release();
    await settledCard();
    expect(scroll).toHaveBeenCalledTimes(1);
  });

  test("it does not scroll again after the row is closed between the two moves", async () => {
    element.scrollIntoView = scroll;
    const held = await renderHeldAddress();
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveFocus());
    expect(scroll).toHaveBeenCalledTimes(1);

    fireEvent.click(row);
    await waitFor(() => expect(row).toHaveAttribute("aria-expanded", "false"));
    held.release();
    await settledCard();
    expect(scroll).toHaveBeenCalledTimes(1);
  });

  test("the second move waits for the reads of every engine", async () => {
    element.scrollIntoView = scroll;
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineReleases.basalt = { ...llamaReleases([]), engine: "basalt", repository: "example/basalt", checked_at: "2026-01-01T00:00:00Z" };
    // Two gates. The first holds the repository and the installs of both rows; the second holds the releases of vLLM alone, so only that read is out after the first gate opens.
    const first = holdPaths(daemon, ["/engines/llamacpp/repository", "/engines/llamacpp/installs", "/engines/vllm/installs"]);
    const second = holdPaths(daemon, ["/engines/vllm/releases"]);
    const fetch = (input: string, init: RequestInit): Promise<Response> =>
      new URL(input, "http://localhost").pathname === "/api/v1/engines/vllm/releases" ? second.fetch(input, init) : first.fetch(input, init);
    await renderHeld(daemon, fetch, "/models/engines?engine=vllm");
    const row = await screen.findByRole("button", { name: /^vLLM/ });
    await waitFor(() => expect(row).toHaveFocus());
    await settledCard();
    expect(scroll).toHaveBeenCalledTimes(1);

    // The other reads answer, and the releases of vLLM are still out: no second move yet.
    first.release();
    await waitFor(() => expect(["success", "error"]).toContain(current?.api.queries.getQueryState(["engines.repository", "llamacpp"])?.status));
    await waitFor(() => expect(["success", "error"]).toContain(current?.api.queries.getQueryState(["engines.installs", "vllm"])?.status));
    await act(async () => {});
    expect(scroll).toHaveBeenCalledTimes(1);

    second.release();
    await waitFor(() => expect(scroll).toHaveBeenCalledTimes(2));
  });

  test("the second move comes after a row above has opened on a problem", async () => {
    element.scrollIntoView = scroll;
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineRepositories.llamacpp = {
      ...(daemon.engineRepositories.llamacpp as EngineRepository),
      problem: "The config file names a repository for llamacpp that Spork cannot follow.",
    };
    const held = holdPaths(daemon, ["/engines/llamacpp/repository"]);
    // The record of the row above, read at each scroll of the page.
    const llamaAtScroll: (string | null)[] = [];
    scroll.mockImplementation(() => {
      llamaAtScroll.push(document.getElementById("engine-llamacpp-button")?.getAttribute("aria-expanded") ?? null);
    });
    await renderHeld(daemon, held.fetch, "/models/engines?engine=vllm");
    const llamaRow = await screen.findByRole("button", { name: /^llama\.cpp/ });
    const vllmRow = await screen.findByRole("button", { name: /^vLLM/ });
    await waitFor(() => expect(vllmRow).toHaveFocus());

    held.release();
    await waitFor(() => expect(llamaRow).toHaveAttribute("aria-expanded", "true"));
    await act(async () => {});
    expect(llamaAtScroll.at(-1)).toBe("true");
  });

  test.each(["/meta", "/models"] as const)("the second move waits for the answer of %s", async (path) => {
    element.scrollIntoView = scroll;
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineReleases.basalt = { ...llamaReleases([]), engine: "basalt", repository: "example/basalt", checked_at: "2026-01-01T00:00:00Z" };
    const held = holdPaths(daemon, [path]);
    await renderHeld(daemon, held.fetch, "/models/engines?engine=llamacpp");
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveFocus());
    if (path === "/meta") {
      await screen.findByText(/Models on this machine for this engine: 2/);
    } else {
      await settledCard();
    }
    expect(scroll).toHaveBeenCalledTimes(1);

    held.release();
    await waitFor(() => expect(scroll).toHaveBeenCalledTimes(2), { timeout: 4000 });
  });

  test("reads that are already made give one move", async () => {
    element.scrollIntoView = scroll;
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineReleases.basalt = { ...llamaReleases([]), engine: "basalt", repository: "example/basalt", checked_at: "2026-01-01T00:00:00Z" };
    const page = await renderHeld(daemon, holdPaths(daemon, []).fetch, "/models/engines");
    await settledCard();
    // The reads of the rows are made too: the address comes once they have all answered.
    await waitFor(() => expect(current?.api.queries.isFetching()).toBe(0));
    act(() => page.navigate("/models/engines?engine=llamacpp"));
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveFocus());
    await act(async () => {});
    expect(scroll).toHaveBeenCalledTimes(1);
  });
});

function machineDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.engines = [basalt, llama, vllm];
  daemon.models = [model("tern", "llamacpp"), model("plover", "basalt"), model("gull", "llamacpp")];
  return daemon;
}

describe("Engines", () => {
  test("shows one card per engine with what Spork found, Basalt first", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    // The repository panels of the engines with a channel show the accept step unless they are verified.
    for (const id of ["llamacpp", "vllm"]) {
      daemon.engineRepositories[id] = { ...(daemon.engineRepositories[id] as EngineRepository), trust: EngineRepoVerified };
    }
    daemon.engineReleases.vllm = vllmAdvanced;
    await renderEngines(daemon);
    const recommended = await screen.findByRole("region", { name: "Recommended engine" });
    expect(within(recommended).getByRole("group", { name: "Basalt" })).toBeInTheDocument();
    const others = screen.getByRole("region", { name: "Other engines" });
    // Basalt comes first, and the other engines follow it as rows.
    expect(recommended.compareDocumentPosition(others) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(others).getByRole("button", { name: /^llama\.cpp/ })).toBeInTheDocument();
    expect(within(others).getByRole("button", { name: /^vLLM/ })).toBeInTheDocument();

    const basaltCard = screen.getByRole("group", { name: "Basalt" });
    expect(within(basaltCard).getByText("Found and working")).toBeInTheDocument();
    expect(
      within(basaltCard).getByText("The main engine of Spork, which serves Basalt packs on the GPU of this machine."),
    ).toBeInTheDocument();
    expect(within(basaltCard).getByText("BASALT_PACK")).toBeInTheDocument();
    expect(within(basaltCard).getByText("/engines/basalt")).toBeInTheDocument();
    expect(within(basaltCard).getByText("/engines/basalt/bin/basalt")).toBeInTheDocument();
    expect(within(basaltCard).getByText("0.8.0")).toBeInTheDocument();
    expect(within(basaltCard).queryByText("Advanced")).not.toBeInTheDocument();

    const llamaCard = screen.getByRole("group", { name: /^llama\.cpp/ });
    expect(screen.getByRole("button", { name: /^llama\.cpp Found, but it does not run/ })).toBeInTheDocument();
    expect(within(llamaCard).getByText("The program did not answer in time.")).toBeInTheDocument();
    expect(within(llamaCard).getByText("Not known")).toBeInTheDocument();

    const vllmCard = screen.getByRole("group", { name: /^vLLM/ });
    expect(screen.getByRole("button", { name: /^vLLM Not found/ })).toBeInTheDocument();
    expect(await within(vllmCard).findByText("Advanced")).toBeInTheDocument();
    // vLLM has a channel in the default daemon, so the card offers the install in its hint.
    expect(within(vllmCard).getByText("Install it here, or use a copy that is already on this machine.")).toBeInTheDocument();
    expect(within(vllmCard).queryByText("Folder")).not.toBeInTheDocument();

    expect(screen.queryByRole("button", { name: /install/i })).not.toBeInTheDocument();
  });

  test("an address with an engine opens its row and gives it the focus", async () => {
    await renderEngines(machineDaemon(), false, "/models/engines?engine=llamacpp");
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveAttribute("aria-expanded", "true"));
    await waitFor(() => expect(row).toHaveFocus());
    expect(screen.getByRole("button", { name: /^vLLM/ })).toHaveAttribute("aria-expanded", "false");
  });

  test("an address of an engine that is not installed opens its row as Not found", async () => {
    await renderEngines(machineDaemon(), false, "/models/engines?engine=vllm");
    await waitFor(() =>
      expect(screen.getByRole("button", { name: /^vLLM Not found/ })).toHaveAttribute("aria-expanded", "true"),
    );
    expect(screen.getByRole("button", { name: /^llama\.cpp/ })).toHaveAttribute("aria-expanded", "false");
  });

  test("an address of an unknown engine shows one plain line, and does not repeat the name", async () => {
    await renderEngines(machineDaemon(), false, "/models/engines?engine=no-such-engine");
    expect(await screen.findByText("This address names an engine that Spork does not have.")).toBeInTheDocument();
    expect(screen.queryByText(/no-such-engine/)).not.toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Basalt" })).toBeInTheDocument();
  });

  test("an address of an older version names the newest release", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineReleases.llamacpp = llamaReleases([llamaRelease("0.12.0"), llamaRelease("0.10.0")]);
    await renderEngines(daemon, false, "/models/engines?engine=llamacpp&version=0.10.0");
    expect(
      await screen.findByText("This address names another version of llama.cpp. The newest release that Spork knows is 0.12.0."),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^llama\.cpp/ })).toHaveAttribute("aria-expanded", "true");
  });

  test.each([
    ["0.12.0", "the newest release"],
    ["0.10.0", "an installed release"],
  ])("an address of %s (%s) names no other version", async (version) => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineReleases.llamacpp = llamaReleases([llamaRelease("0.12.0"), llamaRelease("0.10.0", true)]);
    // The releases are offered only for a repository with a channel.
    daemon.engineRepositories.llamacpp = { ...(daemon.engineRepositories.llamacpp as EngineRepository), has_channel: true, trust: EngineRepoVerified };
    await renderEngines(daemon, false, `/models/engines?engine=llamacpp&version=${version}`);
    // The line can come only with the releases. The newest release is drawn only once they are read.
    expect(await screen.findByText(/^Latest release of example\/llama\.cpp: 0\.12\.0\./)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^llama\.cpp/ })).toHaveAttribute("aria-expanded", "true");
    expect(screen.queryByText(/This address names another version/)).not.toBeInTheDocument();
  });

  test("closing the row removes the engine from the address, keeps the theme, and adds no history entry", async () => {
    const { history, navigate } = await renderEngines(machineDaemon(), false, "/models/engines?engine=llamacpp&theme=linen");
    const user = userEvent.setup();
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveAttribute("aria-expanded", "true"));

    await user.click(row);
    await waitFor(() => expect(history).toEqual(["/models/engines?theme=linen"]));
    expect(row).toHaveAttribute("aria-expanded", "false");

    // The same address opens the row again.
    act(() => {
      navigate("/models/engines?engine=llamacpp&theme=linen");
    });
    await waitFor(() => expect(row).toHaveAttribute("aria-expanded", "true"));
  });

  test("counts the models that each engine would serve, with a link to Models", async () => {
    await renderEngines(machineDaemon());
    const llamaCard = await screen.findByRole("group", { name: /^llama\.cpp/ });
    expect(await within(llamaCard).findByText(/Models on this machine for this engine: 2/)).toBeInTheDocument();
    expect(within(llamaCard).getByRole("link", { name: "Open the On this machine tab" })).toHaveAttribute("href", "/models");
    const vllmCard = screen.getByRole("group", { name: /^vLLM/ });
    expect(within(vllmCard).getByText(/Models on this machine for this engine: 0/)).toBeInTheDocument();
  });

  test("shows the fake engine in demo mode, without engine folders", async () => {
    const daemon = new FakeDaemon();
    daemon.engineFolderService = "off";
    daemon.models = [fakeModel];
    await renderEngines(daemon);
    const card = await screen.findByRole("group", { name: "Fake engine" });
    expect(within(card).getByText("Found and working")).toBeInTheDocument();
    expect(within(card).getByText("A pretend engine for the demo, which loads no real model.")).toBeInTheDocument();
    expect(await within(card).findByText(/Models on this machine for this engine: 1/)).toBeInTheDocument();
    expect(await screen.findByText("Engine folders are not available")).toBeInTheDocument();
  });

  test("says when the daemon has no engine list", async () => {
    const daemon = new FakeDaemon();
    daemon.engineService = "off";
    await renderEngines(daemon);
    expect(await screen.findByText("The engine list is not available")).toBeInTheDocument();
  });
});

describe("the engine folders", () => {
  test("shows the folders that Spork looks in", async () => {
    await renderEngines();
    const list = await screen.findByRole("list", { name: "Folders" });
    expect(within(list).getByText("/engines/basalt")).toBeInTheDocument();
  });

  test("adds a folder and looks for the engines again", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await screen.findByRole("group", { name: "Fake engine" });
    const before = daemon.engineReads;
    await user.type(await screen.findByRole("textbox", { name: "Folder to add" }), " /engines/llama ");
    await user.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(daemon.engineFolderSaves).toEqual([{ dirs: ["/engines/basalt", "/engines/llama"] }]));
    expect(await within(screen.getByRole("list", { name: "Folders" })).findByText("/engines/llama")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Folder to add" })).toHaveValue("");
    expect(await screen.findByText("Saved. Spork looks in the new folders now.")).toBeInTheDocument();
    await waitFor(() => expect(daemon.engineReads).toBeGreaterThan(before));
  });

  test("removes a folder", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Remove /engines/basalt" }));
    await waitFor(() => expect(daemon.engineFolderSaves).toEqual([{ dirs: [] }]));
    expect(await screen.findByText("No engine folder is set.")).toBeInTheDocument();
  });

  test("shows a refused folder beside its field", async () => {
    const message = "Spork finds no folder at /engines/nothing. Give the full path of a folder that exists on this machine.";
    const daemon = new FakeDaemon();
    daemon.refuseEngineFolders = { status: 400, code: "folder_not_found", message, field: "dirs" };
    const user = userEvent.setup();
    await renderEngines(daemon);
    const field = await screen.findByRole("textbox", { name: "Folder to add" });
    await user.type(field, "/engines/nothing");
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(screen.queryByText("The engine folders were not saved.")).not.toBeInTheDocument();
  });

  test("shows a failed save that no field explains", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseEngineFolders = { status: 500, code: "file_unwritable", message: "The config file cannot be written.", field: "" };
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Remove /engines/basalt" }));
    expect(await screen.findByText("The engine folders were not saved.")).toBeInTheDocument();
    expect(screen.getByText("The config file cannot be written.")).toBeInTheDocument();
  });

  test("asks for a path before it sends an add", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await screen.findByRole("textbox", { name: "Folder to add" });
    await user.click(screen.getByRole("button", { name: "Add" }));
    expect(await screen.findByText("Type the full path of a folder.")).toBeInTheDocument();
    expect(daemon.engineFolderSaves).toEqual([]);
  });

  test("looks again", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await screen.findByRole("group", { name: "Fake engine" });
    const before = daemon.engineReads;
    await user.click(await screen.findByRole("button", { name: "Look again" }));
    await waitFor(() => expect(daemon.engineReads).toBe(before + 1));
  });
});

/** Three copies of Basalt. Invented values. */
const copyMain: EngineInstallation = {
  id: "c-0a0b0c0d0e0f1011", folder: "/engines/basalt", program: "/engines/basalt/bin/basalt", version: "0.8.0",
  adopted: true, health: "ok", problems: [], default: true,
  added_at: "2026-01-01T00:00:00Z", checked_at: "2026-01-01T00:00:00Z",
};
const copyNext: EngineInstallation = {
  ...copyMain, id: "c-1a1b1c1d1e1f2021", folder: "/engines/basalt-next", program: "/engines/basalt-next/bin/basalt",
  version: "0.9.1", health: "degraded", default: false,
  problems: [{ code: "vision_sidecar_missing", message: "The vision helper is missing." }],
};
const copyOld: EngineInstallation = {
  ...copyMain, id: "c-2a2b2c2d2e2f3031", folder: "/engines/basalt-old", program: "", version: "", health: "broken",
  default: false, problems: [{ code: "python_env_missing", message: "The Python environment is missing." }],
};

function copiesDaemon(features = true): FakeDaemon {
  const daemon = machineDaemon();
  daemon.engines = [{ ...basalt, installations: [copyMain, copyNext, copyOld] }, llama, vllm];
  if (features) {
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_copies"] };
  }
  return daemon;
}

describe("the copies of an engine", () => {
  test("lists each copy with its health, version, problems and the default mark", async () => {
    await renderEngines(copiesDaemon());
    const list = await screen.findByRole("list", { name: "Copies of Basalt" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(3);
    expect(within(items[0] as HTMLElement).getByText("Can run")).toBeInTheDocument();
    expect(within(items[0] as HTMLElement).getByText("Default")).toBeInTheDocument();
    expect(within(items[1] as HTMLElement).getByText("Can run, with a problem")).toBeInTheDocument();
    expect(within(items[1] as HTMLElement).getByText("0.9.1")).toBeInTheDocument();
    expect(within(items[1] as HTMLElement).getByText("The vision helper is missing.")).toBeInTheDocument();
    expect(within(items[2] as HTMLElement).getByText("Cannot run")).toBeInTheDocument();
    expect(within(items[2] as HTMLElement).getByText("The Python environment is missing.")).toBeInTheDocument();
    const vllmCard = screen.getByRole("group", { name: /^vLLM/ });
    expect(within(vllmCard).queryByRole("list", { name: /Copies of/ })).not.toBeInTheDocument();
  });

  test("makes a copy the default", async () => {
    const daemon = copiesDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Make the copy in /engines/basalt-next the default" }));
    await waitFor(() => expect(daemon.copyActions).toEqual([{ action: "default", engine: "basalt", id: copyNext.id }]));
    const items = within(screen.getByRole("list", { name: "Copies of Basalt" })).getAllByRole("listitem");
    expect(await within(items[1] as HTMLElement).findByText("Default")).toBeInTheDocument();
    expect(within(items[0] as HTMLElement).queryByText("Default")).not.toBeInTheDocument();
  });

  test("does not offer a copy that cannot run as the default", async () => {
    await renderEngines(copiesDaemon());
    expect(await screen.findByRole("button", { name: "Make the copy in /engines/basalt-old the default" })).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Make the copy in /engines/basalt the default" })).not.toBeInTheDocument();
  });

  test("checks a copy again and shows that the check runs", async () => {
    const daemon = copiesDaemon();
    let release = (): void => {};
    daemon.checkHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Check the copy in /engines/basalt-next again" }));
    expect(await screen.findByText("Checking the copy. This can take some seconds.")).toBeInTheDocument();
    release();
    await waitFor(() =>
      expect(screen.queryByText("Checking the copy. This can take some seconds.")).not.toBeInTheDocument(),
    );
    expect(daemon.copyActions).toEqual([{ action: "check", engine: "basalt", id: copyNext.id }]);
  });

  test("removes a copy after a confirm that says nothing on the disk is deleted", async () => {
    const daemon = copiesDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Remove the copy in /engines/basalt-next from Spork" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Remove this copy of Basalt from Spork?" });
    expect(within(dialog).getByText(/Nothing on the disk is deleted/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Remove from Spork" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(daemon.copyActions).toEqual([{ action: "remove", engine: "basalt", id: copyNext.id }]);
    const items = within(await screen.findByRole("list", { name: "Copies of Basalt" })).getAllByRole("listitem");
    expect(items).toHaveLength(2);
  });

  test("says that a copy Spork installed loses its folder, and offers no removal of the default one", async () => {
    const installed = { ...copyNext, adopted: false };
    const daemon = copiesDaemon();
    daemon.engines = [{ ...basalt, installations: [{ ...copyMain, adopted: false }, installed] }];
    const user = userEvent.setup();
    await renderEngines(daemon);
    await screen.findByRole("list", { name: "Copies of Basalt" });
    expect(screen.queryByRole("button", { name: "Remove the copy in /engines/basalt from Spork" })).toBeNull();
    await user.click(await screen.findByRole("button", { name: "Remove the copy in /engines/basalt-next from Spork" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Remove this copy of Basalt from Spork?" });
    expect(
      within(dialog).getByText(/Spork installed this copy, version 0.9.1, so it also deletes its folder/),
    ).toBeInTheDocument();
    expect(within(dialog).queryByText(/Nothing on the disk is deleted/)).toBeNull();
    expect(within(dialog).getByText("The other copies stay.")).toBeInTheDocument();
    expect(
      screen.getByText("Spork does not remove the default copy while it can run. To remove it, make another copy the default first."),
    ).toBeInTheDocument();
  });

  test("shows the daemon's message when it refuses to remove the default copy, and keeps the copy", async () => {
    const daemon = copiesDaemon();
    daemon.refuseCopy = {
      status: 409, code: "engine_copy_default", message: "Spork cannot remove the default copy. Make another copy the default first.",
    };
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Remove the copy in /engines/basalt-next from Spork" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Remove this copy of Basalt from Spork?" });
    await user.click(within(dialog).getByRole("button", { name: "Remove from Spork" }));
    expect(
      await within(dialog).findByText("Spork cannot remove the default copy. Make another copy the default first."),
    ).toBeInTheDocument();
    const items = within(await screen.findByRole("list", { name: "Copies of Basalt" })).getAllByRole("listitem");
    expect(items).toHaveLength(3);
  });

  test("keeps the copy when asked", async () => {
    const daemon = copiesDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Remove the copy in /engines/basalt-next from Spork" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Remove this copy of Basalt from Spork?" });
    await user.click(within(dialog).getByRole("button", { name: "Keep" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(daemon.copyActions).toEqual([]);
  });

  test("shows the refusal of a removal and keeps the dialog open", async () => {
    const daemon = copiesDaemon();
    daemon.refuseCopy = {
      status: 409, code: "engine_copy_in_use",
      message: "The instance i-test0001 runs a copy in the folder /engines/basalt-next. Stop the instance, then remove the copy.",
    };
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Remove the copy in /engines/basalt-next from Spork" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Remove this copy of Basalt from Spork?" });
    await user.click(within(dialog).getByRole("button", { name: "Remove from Spork" }));
    expect(await within(dialog).findByText("The copy was not removed.")).toBeInTheDocument();
    expect(within(dialog).getByText(/runs a copy in the folder \/engines\/basalt-next/)).toBeInTheDocument();
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
  });

  test("shows the copies without actions when the daemon has no copy routes", async () => {
    await renderEngines(copiesDaemon(false));
    const items = within(await screen.findByRole("list", { name: "Copies of Basalt" })).getAllByRole("listitem");
    expect(items).toHaveLength(3);
    expect(screen.queryByRole("button", { name: /Check the copy/ })).not.toBeInTheDocument();
  });

  test("reads the engine list again after a refused default", async () => {
    const daemon = copiesDaemon();
    daemon.refuseCopy = {
      status: 409, code: "engine_copy_broken",
      message: "The copy in /engines/basalt-next cannot run, so it cannot be the default.",
    };
    const user = userEvent.setup();
    await renderEngines(daemon);
    const button = await screen.findByRole("button", { name: "Make the copy in /engines/basalt-next the default" });
    const before = daemon.engineReads;
    await user.click(button);
    expect(await screen.findByText("The copy did not change.")).toBeInTheDocument();
    expect(screen.getByText("The copy in /engines/basalt-next cannot run, so it cannot be the default.")).toBeInTheDocument();
    await waitFor(() => expect(daemon.engineReads).toBeGreaterThan(before));
  });

  test("disables the other copies' check while one check runs", async () => {
    const daemon = copiesDaemon();
    let release = (): void => {};
    daemon.checkHold = new Promise<void>((resolve) => {
      release = resolve;
    });
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Check the copy in /engines/basalt again" }));
    expect(await screen.findByText("Checking the copy. This can take some seconds.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Check the copy in /engines/basalt-next again" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Check the copy in /engines/basalt-old again" })).toBeDisabled();
    release();
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Check the copy in /engines/basalt-next again" })).toBeEnabled(),
    );
    expect(screen.getByRole("button", { name: "Check the copy in /engines/basalt-old again" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Check the copy in /engines/basalt again" })).toBeEnabled();
  });

  test("removes the only copy when Spork installed it and it cannot run, and offers the install again", async () => {
    const broken: EngineInstallation = {
      ...copyMain, id: "c-3a3b3c3d3e3f4041", adopted: false, folder: "/engines/basalt/0.10.0", version: "0.10.0",
      health: "broken", default: true, problems: [{ code: "python_env_missing", message: "The Python environment is missing." }],
    };
    const daemon = copiesDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_copies", "engine_install"] };
    daemon.engines = [{ ...basalt, state: "failed", installations: [broken] }];
    daemon.engineReleases.basalt = checkedReleases("basalt", [releaseOf("0.10.0", { installed: true, newer: false })], { latest: "0.10.0" });
    const user = userEvent.setup();
    await renderEngines(daemon);
    await screen.findByRole("list", { name: "Copies of Basalt" });
    await user.click(await screen.findByRole("button", { name: "Remove the copy in /engines/basalt/0.10.0 from Spork" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Remove this copy of Basalt from Spork?" });
    expect(within(dialog).getByText(/It is the only copy of Basalt/)).toBeInTheDocument();
    expect(within(dialog).queryByText("The other copies stay.")).toBeNull();
    // The removal leaves no folder: the engine is not found once the copy is gone.
    daemon.engines = [{ ...basalt, state: "not_found", installations: [broken] }];
    daemon.engineReleases.basalt = checkedReleases("basalt", [releaseOf("0.10.0", { installed: false, newer: true })], { latest: "0.10.0" });
    await user.click(within(dialog).getByRole("button", { name: "Remove from Spork" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(daemon.copyActions).toEqual([{ action: "remove", engine: "basalt", id: broken.id }]);
    expect(screen.queryByRole("list", { name: "Copies of Basalt" })).not.toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Install Basalt 0.10.0" })).toBeInTheDocument();
  });

  test("names no version for a copy that reports none", async () => {
    const daemon = copiesDaemon();
    daemon.engines = [{ ...basalt, installations: [{ ...copyMain, adopted: false, folder: "/engines/basalt/0.10.0", version: "", health: "broken", default: true, problems: [] }] }];
    const user = userEvent.setup();
    await renderEngines(daemon);
    await user.click(await screen.findByRole("button", { name: "Remove the copy in /engines/basalt/0.10.0 from Spork" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Remove this copy of Basalt from Spork?" });
    expect(within(dialog).getByText(/^Spork installed this copy, so it also deletes its folder/)).toBeInTheDocument();
    expect(within(dialog).queryByText(/, version /)).toBeNull();
  });

  test("says what to do for a default copy that can run beside a broken copy", async () => {
    const daemon = copiesDaemon();
    daemon.engines = [{ ...basalt, installations: [{ ...copyMain, adopted: false }, { ...copyOld, adopted: false }] }];
    await renderEngines(daemon);
    await screen.findByRole("list", { name: "Copies of Basalt" });
    expect(screen.queryByRole("button", { name: "Remove the copy in /engines/basalt from Spork" })).toBeNull();
    expect(
      screen.getByText("Spork does not remove the only copy that can run. To remove it, install or add another copy, and make that copy the default first."),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Make another copy the default first/)).toBeNull();
  });

  test.each(["ok", "degraded"] as const)("says what to do for the only copy that can run, with the health %s", async (health) => {
    const daemon = copiesDaemon();
    daemon.engines = [{ ...basalt, installations: [{ ...copyMain, adopted: false, health, default: true, problems: [] }] }];
    await renderEngines(daemon);
    await screen.findByRole("list", { name: "Copies of Basalt" });
    expect(screen.queryByRole("button", { name: "Remove the copy in /engines/basalt from Spork" })).toBeNull();
    expect(
      screen.getByText("Spork does not remove the only copy that can run. To remove it, install or add another copy, and make that copy the default first."),
    ).toBeInTheDocument();
  });
});

describe("the Advanced badge", () => {
  test("shows the Advanced badge for an engine whose facts say advanced", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineReleases.vllm = vllmAdvanced;
    await renderEngines(daemon);
    const vllmCard = await screen.findByRole("group", { name: /^vLLM/ });
    expect(await within(vllmCard).findByText("Advanced")).toBeInTheDocument();
    expect(within(screen.getByRole("group", { name: "Basalt" })).queryByText("Advanced")).not.toBeInTheDocument();
  });
});

/** A running install of llama.cpp, with one step running. Invented values. */
function runningLlamaJob(): EngineInstall {
  return {
    id: "j-9f8e7d6c5b4a", engine: "llamacpp", version: "0.9.0", make_default: false, state: "running",
    steps: [
      { name: "release", state: "done", done_bytes: 0, total_bytes: 0, note: "" },
      { name: "download", state: "running", done_bytes: 0, total_bytes: 0, note: "" },
    ],
    log_tail: [], warnings: [], failed_step: "", code: "", message: "", detail: "",
    copy_id: "", folder: "", previous_default_version: "", made_default: false, default_error: "",
    running_on_previous: false, started_at: "2026-01-01T00:00:00Z", ended_at: null,
  };
}

describe("the default view", () => {
  test("Basalt comes first, with one primary action and its details closed", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    await renderEngines(daemon, false);
    const recommended = await screen.findByRole("region", { name: "Recommended engine" });
    expect(within(recommended).getByRole("group", { name: "Basalt" })).toBeInTheDocument();
    // No copy and no check yet: the one primary action looks for the releases.
    expect(await within(recommended).findByRole("button", { name: "Check for releases" })).toBeInTheDocument();
    expect(within(recommended).getByRole("button", { name: "Details and sources", expanded: false })).toBeInTheDocument();
    expect(within(recommended).queryByRole("button", { name: "Make default" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Engine folders", expanded: false })).toBeInTheDocument();
  });

  test("llama.cpp and vLLM are rows under Other engines that open in place", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    // llama.cpp is accepted, so its row starts closed and counts nothing. Its releases are read too: a read that fails would open the row.
    daemon.engineRepositories.llamacpp = { ...(daemon.engineRepositories.llamacpp as EngineRepository), has_channel: true, trust: "accepted" };
    daemon.engineReleases.llamacpp = llamaReleases([]);
    // vLLM reads its releases too, and a read with no answer would open its row.
    daemon.engineReleases.vllm = { ...llamaReleases([]), engine: "vllm", repository: "example/vllm" };
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    const others = await screen.findByRole("region", { name: "Other engines" });
    expect(within(others).getByRole("button", { name: /^llama\.cpp/, expanded: false })).toBeInTheDocument();
    expect(await within(others).findByRole("button", { name: /^vLLM/, expanded: false })).toBeInTheDocument();
    // A closed row holds no action and no details.
    const llamaButton = within(others).getByRole("button", { name: /^llama\.cpp/ });
    const llamaRow = document.querySelector<HTMLElement>(`[aria-labelledby="${llamaButton.id}"]`);
    if (llamaRow === null) {
      throw new Error("the row of llama.cpp has no region");
    }
    expect(within(llamaRow).queryByRole("button", { name: "Details and sources" })).not.toBeInTheDocument();

    await user.click(llamaButton);
    expect(within(llamaRow).getByRole("button", { name: "Details and sources", expanded: false })).toBeInTheDocument();
    expect(screen.getByText("The program did not answer in time.")).toBeVisible();
  });

  test("Engine folders is closed, and the link in a card that is Not found opens it", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    expect(await screen.findByRole("button", { name: "Engine folders", expanded: false })).toBeInTheDocument();
    const others = await screen.findByRole("region", { name: "Other engines" });
    await user.click(await within(others).findByRole("button", { name: /^vLLM/ }));
    await user.click(await screen.findByRole("link", { name: "Use a copy that is already on this machine" }));
    expect(await screen.findByRole("button", { name: "Engine folders", expanded: true })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Folder to add" })).toHaveFocus();
  });

  test("a link to #folders opens the folders and moves the focus to the Add field", async () => {
    window.history.replaceState(null, "", "#folders");
    try {
      await renderEngines(new FakeDaemon(), false);
      expect(await screen.findByRole("textbox", { name: "Folder to add" })).toHaveFocus();
      expect(screen.getByRole("button", { name: "Engine folders", expanded: true })).toBeInTheDocument();
    } finally {
      window.history.replaceState(null, "", "/");
    }
  });

  test("in demo mode the pretend engine is recommended, and Other engines is absent", async () => {
    await renderEngines(new FakeDaemon(), false);
    const recommended = await screen.findByRole("region", { name: "Recommended engine" });
    expect(within(recommended).getByRole("group", { name: "Fake engine" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Other engines" })).not.toBeInTheDocument();
  });

  test("a repository problem shows outside the details and opens them", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineRepositories.basalt = {
      ...(daemon.engineRepositories.basalt as EngineRepository),
      problem: "The config file names a repository for basalt that Spork cannot follow.",
    };
    await renderEngines(daemon, false);
    expect(await screen.findByText("Spork cannot follow the saved repository")).toBeVisible();
    // The count on the button says how many problems wait inside, and the details open for them.
    expect(await screen.findByRole("button", { name: /^Details and sources/, expanded: true })).toBeInTheDocument();
  });

  test("a running install of a closed row shows its progress above the rows, and not once the row is open", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineInstalls.llamacpp = [runningLlamaJob()];
    // A running install needs a release channel, as the daemon has for a real install. The fake daemon answers the install routes only with saved releases.
    daemon.engineRepositories.llamacpp = { ...(daemon.engineRepositories.llamacpp as EngineRepository), has_channel: true, trust: "accepted" };
    daemon.engineReleases.llamacpp = {
      channel: "", engine: "llamacpp", platform: "windows-arm64", checked_at: null, check_error: "",
      default_version: "", repository: "example/llama", trust: "verified", default_comparable: true,
      latest: "", can_install: true,
      install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
      releases: [],
    };
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    expect(await screen.findByText("Installing llama.cpp 0.9.0")).toBeVisible();

    await user.click(screen.getByRole("button", { name: /^llama\.cpp/ }));
    await waitFor(() =>
      expect(screen.getAllByRole("button", { name: "Cancel the install of llama.cpp 0.9.0" })).toHaveLength(1),
    );
    expect(screen.queryByText("Installing llama.cpp 0.9.0")).not.toBeInTheDocument();
  });
});

describe("a failed install of a closed row", () => {
  test("shows the failed install above the rows, and the row holds it once it is open", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    daemon.engineRepositories.llamacpp = { ...(daemon.engineRepositories.llamacpp as EngineRepository), has_channel: true, trust: "accepted" };
    daemon.engineReleases.llamacpp = {
      channel: "", engine: "llamacpp", platform: "windows-arm64", checked_at: null, check_error: "",
      default_version: "", repository: "example/llama", trust: "verified", default_comparable: true,
      latest: "", can_install: true,
      install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
      releases: [],
    };
    daemon.engineInstalls.llamacpp = [
      {
        ...runningLlamaJob(), state: "failed", failed_step: "download", code: "", message: "Invented failure of the download.",
        steps: [{ name: "download", state: "failed", done_bytes: 0, total_bytes: 0, note: "" }],
      },
    ];
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    expect(await screen.findByText("The install of llama.cpp 0.9.0 failed")).toBeVisible();
    await user.click(screen.getByRole("button", { name: /^llama\.cpp/ }));
    await waitFor(() => expect(screen.getAllByText("The install of llama.cpp 0.9.0 failed")).toHaveLength(1));
  });
});

describe("a problem inside a closed part", () => {
  test("a copy that Doctor marks broken counts on Details and sources, which opens", async () => {
    const daemon = machineDaemon();
    const broken: EngineInstallation = {
      id: "c-7a6b5c4d3e2f", folder: "/engines/basalt", program: "/engines/basalt/bin/basalt", version: "0.8.0",
      adopted: false, health: "broken", problems: [{ code: "invented", message: "Invented problem of the copy." }], default: true,
    };
    daemon.engines = [{ ...basalt, installations: [broken] }];
    await renderEngines(daemon, false);
    const recommended = await screen.findByRole("region", { name: "Recommended engine" });
    expect(await within(recommended).findByRole("button", { name: /^Details and sources/, expanded: true })).toBeInTheDocument();
    expect(screen.getByText("Invented problem of the copy.")).toBeVisible();
  });
});

describe("the advanced view", () => {
  test("Details and sources opens to the copies, the repository and the folder of the engine", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install", "engine_copies"] };
    const defaultCopy: EngineInstallation = {
      id: "c-1a1b1c1d1e1f2021", folder: "/engines/basalt", program: "/engines/basalt/bin/basalt", version: "0.8.0",
      adopted: true, health: "ok", problems: [], default: true,
    };
    const otherCopy: EngineInstallation = {
      id: "c-2b2c2d2e2f20", folder: "/opt/invented/basalt", program: "/opt/invented/basalt/bin/basalt", version: "0.7.0",
      adopted: false, health: "ok", problems: [], default: false,
    };
    daemon.engines = [{ ...basalt, installations: [defaultCopy, otherCopy] }];
    daemon.engineReleases.basalt = checkedReleases("basalt", [releaseOf("0.10.0"), releaseOf("0.9.0", { newer: false })]);
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    const recommended = await screen.findByRole("region", { name: "Recommended engine" });
    expect(within(recommended).queryByRole("region", { name: "Repository" })).not.toBeInTheDocument();

    await user.click(within(recommended).getByRole("button", { name: "Details and sources" }));
    expect(await within(recommended).findByRole("list", { name: "Other releases" })).toBeVisible();
    expect(within(recommended).getByText("/opt/invented/basalt")).toBeVisible();
    expect(await within(recommended).findByRole("button", { name: "Make the copy in /opt/invented/basalt the default" })).toBeVisible();
    expect(within(recommended).getByRole("region", { name: "Repository" })).toBeVisible();
  });
});

/** A user-event session for one test step. */
function user() {
  return userEvent.setup();
}

/** One release of an engine, with the fields that the page reads. Invented values. */
function releaseOf(version: string, extra: Partial<EngineRelease> = {}): EngineRelease {
  return {
    checksum: EngineChecksumSigned, version, tag: `v${version}`, published_at: "2026-01-01T00:00:00Z", prerelease: false,
    notes: "", notes_cut: false, signed: true, archive_bytes: 97_051_989, installed: false, newer: true, verified: true,
    installable: true, blocked: "", ...extra,
  };
}

/** The checked releases of an engine, with a channel that is accepted. Invented values. */
function checkedReleases(engine: string, releases: EngineRelease[], extra: Partial<EngineReleases> = {}): EngineReleases {
  return {
    channel: "", engine, platform: "windows-arm64", checked_at: "2026-01-01T00:00:00Z", check_error: "",
    default_version: "", repository: `example/${engine}`, trust: "accepted", default_comparable: true, latest: "",
    can_install: true,
    install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
    releases, ...extra,
  };
}

/** Makes the channel of llama.cpp accepted, so the page offers its releases. */
function acceptedLlama(daemon: FakeDaemon): void {
  daemon.engineRepositories.llamacpp = { ...(daemon.engineRepositories.llamacpp as EngineRepository), has_channel: true, trust: "accepted" };
}

const installFeature = (daemon: FakeDaemon): void => {
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
};

describe("the problems that a closed part holds", () => {
  test("a failed read of the repository shows outside the details, with Try again, on the card and on a closed row", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.failRepositoryRead = true;
    await renderEngines(daemon, false);
    const recommended = await screen.findByRole("region", { name: "Recommended engine" });
    expect(await within(recommended).findByText("Spork could not read the repository of this engine")).toBeVisible();
    expect(within(recommended).getByRole("button", { name: "Try again" })).toBeVisible();
    expect(within(recommended).getByRole("button", { name: /^Details and sources/, expanded: true })).toBeInTheDocument();

    const others = screen.getByRole("region", { name: "Other engines" });
    await waitFor(() => expect(within(others).getAllByRole("button", { name: "Try again" })).toHaveLength(2));
    // The row opens once for its problem, and its count shows on its button.
    expect(within(others).getByRole("button", { name: /^llama\.cpp.*1 to fix/, expanded: true })).toBeInTheDocument();

    daemon.failRepositoryRead = false;
    await user().click(within(recommended).getByRole("button", { name: "Try again" }));
    await waitFor(() =>
      expect(within(recommended).queryByText("Spork could not read the repository of this engine")).not.toBeInTheDocument(),
    );
  });

  test("a running install of an open row shows its progress once the repository read works again", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.failRepositoryRead = true;
    daemon.engineReleases.llamacpp = checkedReleases("llamacpp", []);
    daemon.engineInstalls.llamacpp = [runningLlamaJob()];
    await renderEngines(daemon, false);
    await user().click(await screen.findByRole("button", { name: /^llama\.cpp/ }));
    // A failed repository read leaves the page no install to read: the progress waits for the read.
    await waitFor(() => expect(current?.api.queries.getQueryState(["engines.repository", "llamacpp"])?.status).toBe("error"));
    expect(screen.queryByRole("button", { name: "Cancel the install of llama.cpp 0.9.0" })).not.toBeInTheDocument();

    daemon.failRepositoryRead = false;
    const others = screen.getByRole("region", { name: "Other engines" });
    await user().click(within(others).getAllByRole("button", { name: "Try again" })[0]!);
    expect(await screen.findByRole("button", { name: "Cancel the install of llama.cpp 0.9.0" })).toBeInTheDocument();
  });

  test("a failed read of the releases shows the notice and Try again, with the details closed", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.failReleaseRead = true;
    await renderEngines(daemon, false);
    const recommended = await screen.findByRole("region", { name: "Recommended engine" });
    expect(await within(recommended).findByText("Spork could not read the releases of this engine.")).toBeVisible();
    expect(within(recommended).getByRole("button", { name: "Try again" })).toBeVisible();
    expect(within(recommended).getByRole("button", { name: "Details and sources", expanded: false })).toBeInTheDocument();
  });

  test("an offline check failure shows the notice, and the check button stays usable", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.failReleaseCheck = true;
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    const recommended = await screen.findByRole("region", { name: "Recommended engine" });
    await user.click(await within(recommended).findByRole("button", { name: "Check for releases" }));
    expect(await within(recommended).findByText("Spork could not check for updates")).toBeVisible();
    expect(within(recommended).getByRole("button", { name: "Check for releases" })).toBeEnabled();
  });
});

describe("the buttons of the page", () => {
  test("with a row open that offers an install, the page holds one primary button, on the recommended engine", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    acceptedLlama(daemon);
    daemon.engineReleases.llamacpp = checkedReleases("llamacpp", [releaseOf("0.9.0")]);
    await renderEngines(daemon);
    const recommended = screen.getByRole("region", { name: "Recommended engine" });
    // The Button component sets data-variant to its variant: only the primary one is counted here.
    const primaries = Array.from(document.querySelectorAll<HTMLElement>('button[data-variant="primary"]'));
    expect(primaries).toHaveLength(1);
    expect(recommended.contains(primaries[0] ?? null)).toBe(true);
    expect(screen.getByRole("button", { name: "Install llama.cpp 0.9.0" })).toHaveAttribute("data-variant", "plain");
  });

  test("the hash of the page opens the folders when it changes on a mounted page, and focuses the Add field", async () => {
    await renderEngines(new FakeDaemon(), false);
    expect(await screen.findByRole("button", { name: "Engine folders", expanded: false })).toBeInTheDocument();
    try {
      window.history.replaceState(null, "", "#folders");
      act(() => {
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });
      expect(await screen.findByRole("button", { name: "Engine folders", expanded: true })).toBeInTheDocument();
      expect(await screen.findByRole("textbox", { name: "Folder to add" })).toHaveFocus();
    } finally {
      window.history.replaceState(null, "", "/");
    }
  });
});

describe("an install that a closed row keeps", () => {
  test("an install started from an open row stays visible with Cancel after the row closes", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    acceptedLlama(daemon);
    daemon.engineReleases.llamacpp = checkedReleases("llamacpp", [releaseOf("0.9.0")]);
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    const others = await screen.findByRole("region", { name: "Other engines" });
    const llamaButton = within(others).getByRole("button", { name: /^llama\.cpp/ });
    await user.click(llamaButton);
    await user.click(await screen.findByRole("button", { name: "Install llama.cpp 0.9.0" }));
    await screen.findByRole("button", { name: "Cancel the install of llama.cpp 0.9.0" });

    await user.click(llamaButton);
    expect(await screen.findByText("Installing llama.cpp 0.9.0")).toBeVisible();
    expect(screen.getByRole("button", { name: "Cancel the install of llama.cpp 0.9.0" })).toBeEnabled();
  });

  test("an engine that needs a confirmation opened from a row sends confirm true only from Install", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    acceptedLlama(daemon);
    daemon.engineReleases.llamacpp = checkedReleases("llamacpp", [releaseOf("0.9.0")], {
      install: { advanced: false, needs_confirm: true, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
    });
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    await user.click(await screen.findByRole("button", { name: /^llama\.cpp/ }));
    await user.click(await screen.findByRole("button", { name: "Install llama.cpp 0.9.0" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Install llama.cpp 0.9.0?" });
    expect(daemon.installRequests).toEqual([]);
    await user.click(within(dialog).getByRole("button", { name: "Install" }));
    await waitFor(() => expect(daemon.installRequests).toEqual([{ version: "0.9.0", make_default: false, repository: "example/llamacpp", confirm: true }]));
  });
});

/** The releases of a repository that waits for an acceptance: the release is newer, and its install waits. Invented values. */
function notAcceptedReleases(engine: string, version: string): EngineReleases {
  return checkedReleases(engine, [
    releaseOf(version, {
      verified: false, installable: false, blocked: EngineReleaseBlockedNotAccepted,
    }),
  ], { trust: EngineRepoNotAccepted });
}

describe("a row that waits for an acceptance", () => {
  /** Two working engines, llama.cpp and vLLM, whose repositories are not accepted and whose newer release waits. Invented values. */
  function waitingDaemon(): FakeDaemon {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.engines = [
      basalt,
      { ...llama, state: "working", problem: "", version: "0.8.0" },
      { ...vllm, state: "working", folder: "/engines/vllm", program: "/engines/vllm/bin/vllm", version: "0.7.0", problem: "" },
    ];
    for (const id of ["llamacpp", "vllm"]) {
      daemon.engineRepositories[id] = {
        ...(daemon.engineRepositories[id] as EngineRepository), has_channel: true, trust: EngineRepoNotAccepted,
      };
      daemon.engineReleases[id] = notAcceptedReleases(id, "0.9.0");
    }
    return daemon;
  }

  test("every row stays closed, shows no count, and shows Update available from the cache", async () => {
    const daemon = waitingDaemon();
    await renderEngines(daemon, false);
    const others = await screen.findByRole("region", { name: "Other engines" });
    await waitFor(() => expect(within(others).getAllByText("Update available")).toHaveLength(2));
    expect(within(others).getByRole("button", { name: /^llama\.cpp/, expanded: false })).toBeInTheDocument();
    expect(within(others).getByRole("button", { name: /^vLLM/, expanded: false })).toBeInTheDocument();
    expect(within(others).queryByText(/to fix/)).not.toBeInTheDocument();
    // The rows read the releases from the cache only: no request asks the publisher.
    expect(daemon.releaseReads).not.toContain("refresh");
  });

  test("a row with a broken copy still counts it and opens once", async () => {
    const daemon = waitingDaemon();
    const broken: EngineInstallation = {
      id: "c-4d3c2b1a0f9e", folder: "/engines/llama", program: "/engines/llama/llama-server", version: "0.8.0",
      adopted: false, health: "broken", problems: [{ code: "invented", message: "Invented problem of the llama copy." }], default: true,
    };
    daemon.engines = daemon.engines.map((engine) => (engine.id === "llamacpp" ? { ...engine, installations: [broken] } : engine));
    await renderEngines(daemon, false);
    const others = await screen.findByRole("region", { name: "Other engines" });
    expect(await within(others).findByRole("button", { name: /^llama\.cpp.*1 to fix/, expanded: true })).toBeInTheDocument();
    expect(within(others).getByRole("button", { name: /^vLLM/, expanded: false })).toBeInTheDocument();
  });

  test("an open row shows the accept step, and its install is on after the accept", async () => {
    const daemon = waitingDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon, false);
    const others = await screen.findByRole("region", { name: "Other engines" });
    await user.click(within(others).getByRole("button", { name: /^llama\.cpp/ }));
    const install = await screen.findByRole("button", { name: "Install llama.cpp 0.9.0" });
    expect(install).toBeDisabled();

    await user.click(screen.getByRole("button", { name: "Open Details and sources to accept the repository" }));
    expect(await screen.findByRole("button", { name: "Accept unverified installs" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Accept unverified installs" }));
    const dialog = await screen.findByRole("alertdialog", { name: /^Accept installs from/ });
    await user.click(within(dialog).getByRole("button", { name: "Accept" }));

    await waitFor(() => expect(install).toBeEnabled());
    // The page holds one primary button: the first step of the recommended engine.
    const primaries = Array.from(document.querySelectorAll<HTMLElement>('button[data-variant="primary"]'));
    expect(primaries).toHaveLength(1);
    expect(screen.getByRole("region", { name: "Recommended engine" }).contains(primaries[0] ?? null)).toBe(true);
  });
});

describe("the licence of Basalt in its details", () => {
  test("Details and sources of Basalt shows the licence and a link to the About page's engines", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    await renderEngines(daemon);
    const recommended = screen.getByRole("region", { name: "Recommended engine" });
    expect(within(recommended).getByText("Licence: MIT.")).toBeVisible();
    expect(within(recommended).getByRole("link", { name: "Sources and licences" })).toHaveAttribute("href", "/about#engines");
  });

  test("the licence line shows only for Basalt, not for the row of another engine", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    await renderEngines(daemon);
    // The shared data records a licence for llama.cpp too, so a line for it would show here.
    expect(screen.getAllByText("Licence: MIT.")).toHaveLength(1);
    const others = screen.getByRole("region", { name: "Other engines" });
    expect(within(others).queryByText(/^Licence:/)).not.toBeInTheDocument();
  });

  test("the closed card shows no licence line", async () => {
    const daemon = machineDaemon();
    daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
    await renderEngines(daemon, false);
    const recommended = await screen.findByRole("region", { name: "Recommended engine" });
    expect(within(recommended).getByRole("button", { name: "Details and sources", expanded: false })).toBeInTheDocument();
    // The closed details stay in the page, hidden: the line is there but not visible.
    expect(screen.queryByRole("link", { name: "Sources and licences" })).not.toBeInTheDocument();
    expect(screen.getByText("Licence: MIT.")).not.toBeVisible();
  });
});

describe("an engine that Spork does not install on this system", () => {
  // jsdom has no layout, so the scroll is a spy on the element, as in the address tests above.
  const scroll = vi.fn();
  const element = Element.prototype as { scrollIntoView?: unknown };
  /** The line of vLLM, with the words of the page. */
  const LINE = "Spork does not install vLLM on this system yet.";

  beforeEach(() => {
    element.scrollIntoView = scroll;
  });

  afterEach(() => {
    delete element.scrollIntoView;
    scroll.mockClear();
  });

  /** Sets the daemon's answer for the channel of one engine: a daemon without a channel for it here. */
  function noChannel(daemon: FakeDaemon, id: string): void {
    daemon.engineRepositories[id] = { ...(daemon.engineRepositories[id] as EngineRepository), has_channel: false };
  }

  test("shows one line and no row", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    noChannel(daemon, "vllm");
    await renderEngines(daemon, false);
    const others = await screen.findByRole("region", { name: "Other engines" });
    const line = await within(others).findByText(LINE);
    expect(line.tagName).toBe("P");
    expect(line).toHaveAttribute("id", "engine-vllm");
    expect(line).toHaveAttribute("tabindex", "-1");
    // The line holds no button, link or badge.
    expect(line.querySelector("button, a, [role='button']")).toBeNull();
    expect(within(others).queryByRole("button", { name: /^vLLM/ })).not.toBeInTheDocument();
    expect(within(others).queryByRole("link", { name: "Use a copy that is already on this machine" })).not.toBeInTheDocument();
    expect(within(others).queryByText("Not found")).not.toBeInTheDocument();
    expect(document.querySelectorAll('[id="engine-vllm"]')).toHaveLength(1);
    // llama.cpp has a copy that was found, so it keeps its row.
    expect(within(others).getByRole("button", { name: /^llama\.cpp/ })).toBeInTheDocument();
  });

  test("a copy that was found keeps its row", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    noChannel(daemon, "llamacpp");
    await renderEngines(daemon, false);
    const others = await screen.findByRole("region", { name: "Other engines" });
    // The repository of llama.cpp has no channel here, and its read has answered.
    await waitFor(() => expect(current?.api.queries.getQueryState(["engines.repository", "llamacpp"])?.status).toBe("success"));
    expect(within(others).getByRole("button", { name: /^llama\.cpp/ })).toBeInTheDocument();
    expect(within(others).queryByText("Spork does not install llama.cpp on this system yet.")).not.toBeInTheDocument();
  });

  test("a found copy without a channel stays closed on a remount, though its failed releases read is cached", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    const handle = await signedInApi(daemon);
    current = handle;
    const location = memoryLocation({ path: "/models/engines" });
    const page = (): ReactNode => (
      <Router hook={location.hook}>
        <PrefsProvider>
          <ApiProvider api={handle.api}>
            <Engines />
          </ApiProvider>
        </PrefsProvider>
      </Router>
    );
    // llama.cpp has a channel here, and the daemon has no releases for it: the read fails and stays in the cache.
    const first = render(page());
    await waitFor(() => expect(handle.api.queries.getQueryState(["engines.releases", "llamacpp"])?.status).toBe("error"));

    // Then the daemon has no channel for llama.cpp, and the page leaves the tab and comes back.
    noChannel(daemon, "llamacpp");
    await handle.api.queries.invalidateQueries({ queryKey: ["engines.repository", "llamacpp"] });
    await waitFor(() => expect(handle.api.queries.getQueryData<EngineRepository>(["engines.repository", "llamacpp"])?.has_channel).toBe(false));
    first.unmount();
    render(page());

    const others = await screen.findByRole("region", { name: "Other engines" });
    const row = await within(others).findByRole("button", { name: /^llama\.cpp/ });
    expect(row).toHaveAttribute("aria-expanded", "false");
    expect(row).not.toHaveTextContent("to fix");
  });

  test("an engine without a channel gets no release or install request", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.engines = [basalt, { ...llama, state: "not_found", folder: "", program: "", version: "" }, vllm];
    noChannel(daemon, "llamacpp");
    noChannel(daemon, "vllm");
    const rec = recordPaths(daemon);
    await renderHeld(daemon, rec.fetch, "/models/engines");
    const others = await screen.findByRole("region", { name: "Other engines" });
    await within(others).findByText("Spork does not install llama.cpp on this system yet.");
    await within(others).findByText(LINE);
    await act(async () => {});
    expect(rec.paths.filter((path) => isChannelRead(path) && !path.startsWith("/engines/basalt/"))).toEqual([]);
  });

  test("the releases and installs wait for the repository answer, and then the install control shows", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.engineRepositories.vllm = { ...(daemon.engineRepositories.vllm as EngineRepository), trust: EngineRepoVerified };
    daemon.engineReleases.vllm = {
      ...llamaReleases([{ ...llamaRelease("0.9.0"), checksum: EngineChecksumSigned }]),
      engine: "vllm",
      repository: "example/vllm",
      latest: "0.9.0",
    };
    const rec = recordPaths(daemon, ["/engines/vllm/repository"]);
    await renderHeld(daemon, rec.fetch, "/models/engines?engine=vllm");
    await screen.findByRole("button", { name: /^vLLM/ });
    await waitFor(() => expect(rec.paths).toContain("/engines/vllm/repository"));
    await act(async () => {});
    expect(rec.paths.filter((path) => path.startsWith("/engines/vllm/"))).toEqual(["/engines/vllm/repository"]);

    rec.release();
    await screen.findByRole("button", { name: /^Install vLLM 0\.9\.0/ });
    expect(rec.paths).toContain("/engines/vllm/releases");
  });

  test("a found copy without a channel keeps its row and makes no release or install request", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    noChannel(daemon, "llamacpp");
    const rec = recordPaths(daemon);
    await renderHeld(daemon, rec.fetch, "/models/engines");
    const others = await screen.findByRole("region", { name: "Other engines" });
    expect(await within(others).findByRole("button", { name: /^llama\.cpp/ })).toBeInTheDocument();
    await waitFor(() => expect(current?.api.queries.getQueryState(["engines.repository", "llamacpp"])?.status).toBe("success"));
    await act(async () => {});
    expect(rec.paths.filter((path) => isChannelRead(path) && path.startsWith("/engines/llamacpp/"))).toEqual([]);
  });

  test("the second move of an address ends when the repository read failed", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.failRepositoryRead = true;
    const rec = recordPaths(daemon);
    await renderHeld(daemon, rec.fetch, "/models/engines?engine=vllm");
    const row = await screen.findByRole("button", { name: /^vLLM/ });
    await waitFor(() => expect(row).toHaveFocus());
    await waitFor(() => expect(scroll).toHaveBeenCalledTimes(2));
    expect(rec.paths.filter((path) => isChannelRead(path) && path.startsWith("/engines/vllm/"))).toEqual([]);
  });

  test("with a channel, the row and its badge stay", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.engineRepositories.vllm = { ...(daemon.engineRepositories.vllm as EngineRepository), trust: "accepted" };
    daemon.engineReleases.vllm = vllmAdvanced;
    await renderEngines(daemon);
    const vllmCard = screen.getByRole("group", { name: /^vLLM/ });
    expect(screen.getByRole("button", { name: /^vLLM Not found/ })).toBeInTheDocument();
    expect(await within(vllmCard).findByText("Advanced")).toBeInTheDocument();
    expect(within(vllmCard).getByRole("link", { name: "Use a copy that is already on this machine" })).toBeInTheDocument();
    expect(screen.queryByText(LINE)).not.toBeInTheDocument();
  });

  test("without the install feature the row stays", async () => {
    await renderEngines(machineDaemon(), false);
    const others = await screen.findByRole("region", { name: "Other engines" });
    expect(within(others).getByRole("button", { name: /^vLLM/ })).toBeInTheDocument();
    expect(screen.queryByText(LINE)).not.toBeInTheDocument();
  });

  /** The check line of vLLM while its repository is out. */
  const CHECKING = "Checking whether Spork can install vLLM on this system.";

  test("while the repository read is out, a line says that Spork checks, and no row shows", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    noChannel(daemon, "vllm");
    const held = holdPaths(daemon, ["/engines/vllm/repository"]);
    await renderHeld(daemon, held.fetch, "/models/engines");
    const others = await screen.findByRole("region", { name: "Other engines" });
    const checking = await within(others).findByText(CHECKING);
    expect(checking.tagName).toBe("P");
    expect(checking).toHaveAttribute("id", "engine-vllm");
    expect(within(others).queryByRole("button", { name: /^vLLM/ })).not.toBeInTheDocument();
    expect(screen.queryByText(LINE)).not.toBeInTheDocument();

    held.release();
    await within(others).findByText(LINE);
    expect(within(others).queryByRole("button", { name: /^vLLM/ })).not.toBeInTheDocument();
  });

  test("a row shows once the repository answers that it has a channel", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    const held = holdPaths(daemon, ["/engines/vllm/repository"]);
    await renderHeld(daemon, held.fetch, "/models/engines");
    const others = await screen.findByRole("region", { name: "Other engines" });
    await within(others).findByText(CHECKING);

    held.release();
    expect(await within(others).findByRole("button", { name: /^vLLM/ })).toBeInTheDocument();
    expect(within(others).queryByText(CHECKING)).not.toBeInTheDocument();
  });

  test("a failed repository read keeps the row when it is read again", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.failRepositoryRead = true;
    const held = holdLater(daemon, ["/engines/vllm/repository"]);
    await renderHeld(daemon, held.fetch, "/models/engines");
    const user = userEvent.setup();
    const others = await screen.findByRole("region", { name: "Other engines" });
    // llama.cpp and vLLM both fail, and llama.cpp comes first in the list.
    await waitFor(() => expect(within(others).getAllByRole("button", { name: "Try again" })).toHaveLength(2));

    daemon.failRepositoryRead = false;
    held.hold();
    const vllmTryAgain = within(others).getAllByRole("button", { name: "Try again" })[1];
    if (vllmTryAgain === undefined) {
      throw new Error("vLLM has no Try again button");
    }
    await user.click(vllmTryAgain);
    expect(within(others).getByRole("button", { name: /^vLLM/ })).toBeInTheDocument();

    held.release();
    await waitFor(() => expect(within(others).getAllByRole("button", { name: "Try again" })).toHaveLength(1));
    expect(within(others).getByRole("button", { name: /^vLLM/ })).toBeInTheDocument();
  });

  test("a row of an address stays a row after it is closed while the read is out", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    const held = holdPaths(daemon, ["/engines/vllm/repository"]);
    await renderHeld(daemon, held.fetch, "/models/engines?engine=vllm");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /^vLLM/, expanded: true }));
    expect(await screen.findByRole("button", { name: /^vLLM/, expanded: false })).toBeInTheDocument();
  });

  test("the card of an engine that is not found says that Spork checks while the repository is out", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.engines = [{ ...basalt, state: "not_found", folder: "", program: "", version: "" }, llama, vllm];
    const held = holdPaths(daemon, ["/engines/basalt/repository"]);
    await renderHeld(daemon, held.fetch, "/models/engines");
    const card = await screen.findByRole("region", { name: "Recommended engine" });
    expect(await within(card).findByText("Checking whether Spork can install Basalt on this system.")).toBeInTheDocument();
    expect(within(card).queryByText("Spork uses a copy that is already on this machine.")).not.toBeInTheDocument();

    held.release();
    expect(await within(card).findByText("Install it here, or use a copy that is already on this machine.")).toBeInTheDocument();
  });

  test("a failed repository read of the card says nothing about a copy", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.engines = [{ ...basalt, state: "not_found", folder: "", program: "", version: "" }, llama, vllm];
    daemon.failRepositoryRead = true;
    await renderEngines(daemon, false);
    const card = await screen.findByRole("region", { name: "Recommended engine" });
    await within(card).findByRole("button", { name: "Try again" });
    // Neither the check line nor either sentence about a copy: the failed read has its own notice.
    expect(within(card).queryByText("Checking whether Spork can install Basalt on this system.")).not.toBeInTheDocument();
    expect(within(card).queryByText("Spork uses a copy that is already on this machine.")).not.toBeInTheDocument();
    expect(within(card).queryByText("Install it here, or use a copy that is already on this machine.")).not.toBeInTheDocument();
  });

  test("the line is not shown when the repository read failed, and the row shows its notice", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    daemon.failRepositoryRead = true;
    await renderEngines(daemon, false);
    const others = await screen.findByRole("region", { name: "Other engines" });
    await waitFor(() => expect(within(others).getAllByRole("button", { name: "Try again" })).toHaveLength(2));
    expect(screen.queryByText(LINE)).not.toBeInTheDocument();
    expect(within(others).getByRole("button", { name: /^vLLM/ })).toBeInTheDocument();
  });

  test("an address of the engine moves to the line and gives it the focus", async () => {
    const daemon = machineDaemon();
    installFeature(daemon);
    noChannel(daemon, "vllm");
    const held = holdPaths(daemon, ["/engines/vllm/repository"]);
    await renderHeld(daemon, held.fetch, "/models/engines?engine=vllm");
    // While the read is out, the row holds the focus of the first move.
    const row = await screen.findByRole("button", { name: /^vLLM/ });
    await waitFor(() => expect(row).toHaveFocus());
    expect(scroll).toHaveBeenCalledTimes(1);

    held.release();
    const line = await screen.findByText(LINE);
    await waitFor(() => expect(line).toHaveFocus());
    await waitFor(() => expect(scroll).toHaveBeenCalledTimes(2));
    expect(line).toHaveAttribute("id", "engine-vllm");
  });
});

describe("the target of an address", () => {
  test("is marked until the focus leaves it", async () => {
    await renderEngines(machineDaemon(), false, "/models/engines?engine=llamacpp");
    const user = userEvent.setup();
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveFocus());
    expect(row).toHaveAttribute("data-arrived");

    await user.click(screen.getByRole("button", { name: "Engine folders", expanded: false }));
    expect(row).not.toHaveAttribute("data-arrived");
  });
});

describe("a link to the engine that the address already names", () => {
  // jsdom has no layout, so the scroll is a spy on the element, as in the address tests above.
  const scroll = vi.fn();
  const element = Element.prototype as { scrollIntoView?: unknown };

  beforeEach(() => {
    element.scrollIntoView = scroll;
  });

  afterEach(() => {
    delete element.scrollIntoView;
    scroll.mockClear();
  });

  /**
   * Renders the page at the address of llama.cpp, with links outside the page
   * as a notification has them. It returns when both moves of the address are
   * over and the focus has left the row, so a later move comes from a link.
   */
  async function renderWithLinks() {
    const held = await renderHeldAddress(
      "/models/engines?engine=llamacpp",
      <>
        <Link href="/models/engines?engine=llamacpp">Same engine</Link>
        <Link href="/models/engines?engine=llamacpp&version=b2">Other version</Link>
        <Link href="/models/engines?engine=vllm">Other engine</Link>
      </>,
    );
    const row = await screen.findByRole("button", { name: /^llama\.cpp/ });
    await waitFor(() => expect(row).toHaveFocus());
    held.release();
    await waitFor(() => expect(scroll).toHaveBeenCalledTimes(2));
    await settledCard();
    screen.getByRole("button", { name: /Engine folders/ }).focus();
    scroll.mockClear();
    return { row, history: held.history };
  }

  test("brings the row into view, gives it the focus, and adds no history entry", async () => {
    const { row, history } = await renderWithLinks();
    await userEvent.setup().click(screen.getByRole("link", { name: "Same engine" }));

    await waitFor(() => expect(row).toHaveFocus());
    expect(scroll).toHaveBeenCalledTimes(1);
    expect(row).toHaveAttribute("data-arrived");
    expect(history).toEqual(["/models/engines?engine=llamacpp"]);
  });

  test("moves again for each press of the link", async () => {
    const { row, history } = await renderWithLinks();
    const user = userEvent.setup();
    await user.click(screen.getByRole("link", { name: "Same engine" }));
    await waitFor(() => expect(row).toHaveFocus());
    screen.getByRole("button", { name: /Engine folders/ }).focus();
    await user.click(screen.getByRole("link", { name: "Same engine" }));

    await waitFor(() => expect(row).toHaveFocus());
    expect(scroll).toHaveBeenCalledTimes(2);
    expect(history).toEqual(["/models/engines?engine=llamacpp"]);
  });

  test("moves for a link that changes the version only, and keeps the history entry of that link", async () => {
    const { row, history } = await renderWithLinks();
    // A browser renders the new address after the handler of the link and before the click reaches the window. jsdom does not, so the test renders there.
    document.addEventListener("click", () => flushSync(() => undefined), { once: true });
    await userEvent.setup().click(screen.getByRole("link", { name: "Other version" }));

    await waitFor(() => expect(row).toHaveFocus());
    expect(scroll).toHaveBeenCalledTimes(1);
    expect(history).toEqual(["/models/engines?engine=llamacpp", "/models/engines?engine=llamacpp&version=b2"]);
  });

  test("leaves a link to another engine to the router", async () => {
    const { history } = await renderWithLinks();
    await userEvent.setup().click(screen.getByRole("link", { name: "Other engine" }));

    await waitFor(() => expect(screen.getByRole("button", { name: /^vLLM/ })).toHaveFocus());
    expect(history).toEqual(["/models/engines?engine=llamacpp", "/models/engines?engine=vllm"]);
  });

  test("leaves a press with a modifier key to the browser", async () => {
    const { row, history } = await renderWithLinks();
    // jsdom would follow the link. The page has seen the press by then.
    window.addEventListener("click", (event) => event.preventDefault(), { once: true });
    fireEvent.click(screen.getByRole("link", { name: "Same engine" }), { ctrlKey: true });

    await act(async () => {
      await Promise.resolve();
    });
    expect(row).not.toHaveFocus();
    expect(scroll).not.toHaveBeenCalled();
    expect(history).toEqual(["/models/engines?engine=llamacpp"]);
  });
});

describe("the folders come into view once more when the page settles", () => {
  // jsdom has no layout, so the scroll is a spy on the element, as in the address tests above.
  const scroll = vi.fn();
  const element = Element.prototype as { scrollIntoView?: unknown };

  beforeEach(() => {
    element.scrollIntoView = scroll;
    window.history.replaceState(null, "", "#folders");
  });

  afterEach(() => {
    delete element.scrollIntoView;
    scroll.mockClear();
    window.history.replaceState(null, "", "/");
  });

  test("the folders come into view again when the engines settle", async () => {
    const held = await renderHeldAddress("/models/engines");
    const add = await screen.findByRole("textbox", { name: "Folder to add" });
    await waitFor(() => expect(add).toHaveFocus());
    expect(scroll).toHaveBeenCalledTimes(1);

    held.release();
    await waitFor(() => expect(scroll).toHaveBeenCalledTimes(2));
    expect(add).toHaveFocus();
  });

  test("the folders do not scroll again after the person used the wheel", async () => {
    const held = await renderHeldAddress("/models/engines");
    const add = await screen.findByRole("textbox", { name: "Folder to add" });
    await waitFor(() => expect(add).toHaveFocus());
    expect(scroll).toHaveBeenCalledTimes(1);

    fireEvent.wheel(document.body);
    held.release();
    await settledCard();
    expect(scroll).toHaveBeenCalledTimes(1);
  });
});
