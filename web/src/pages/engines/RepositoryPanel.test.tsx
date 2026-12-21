import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import type { Engine, EngineRepository } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeMeta } from "../../test/fakeDaemon";
import { Engines } from "./Engines";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Opens each closed part of the page, the way a person does: the rows, the details, and the folders. */
async function openParts(): Promise<void> {
  const user = userEvent.setup();
  for (let pass = 0; pass < 3; pass++) {
    const closed = screen.queryAllByRole("button", { expanded: false });
    if (closed.length === 0) {
      return;
    }
    for (const button of closed) {
      await user.click(button);
    }
  }
}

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

/** Basalt and llama.cpp with no copy. Invented values. */
const basalt: Engine = {
  id: "basalt", name: "Basalt", formats: ["basalt_pack"], state: "not_found", folder: "", program: "",
  version: "", problem: "", installations: [],
};
const llama: Engine = {
  id: "llamacpp", name: "llama.cpp", formats: ["gguf"], state: "not_found", folder: "", program: "",
  version: "", problem: "", installations: [],
};

/** A fork of Basalt that the tests save. Invented name. */
const fork = "someone/basalt-fork";

/** The text that a session of another device reads instead of the form. */
const localOnly =
  "Only a workbench that signed in on the machine that runs Spork can change the repository of an engine or accept it.";

/** A daemon with the install routes and the given engines. */
function repoDaemon(engines: Engine[] = [basalt]): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.engines = engines;
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "engine_install"] };
  return daemon;
}

/** Changes the saved repository of Basalt in the daemon. */
function setBasaltRepo(daemon: FakeDaemon, change: Partial<EngineRepository>): void {
  const base = daemon.engineRepositories["basalt"];
  if (base === undefined) {
    throw new Error("the fake daemon has no repository for Basalt");
  }
  daemon.engineRepositories["basalt"] = { ...base, ...change };
}

/** The repository section of the card of an engine. */
async function repoRegion(name: string): Promise<HTMLElement> {
  const card = await screen.findByRole("group", { name: (accessible: string) => accessible.startsWith(name) });
  return within(card).findByRole("region", { name: "Repository" });
}

describe("the repository of an engine", () => {
  test("shows the default repository of Basalt as verified, with no acceptance", async () => {
    await renderEngines(repoDaemon());
    const region = await repoRegion("Basalt");
    expect(await within(region).findByText("example/basalt")).toBeInTheDocument();
    expect(within(region).getByText("Default")).toBeInTheDocument();
    expect(within(region).getByText("Verified")).toBeInTheDocument();
    expect(
      within(region).getByText("Spork checks each release of this repository with a signing key that is built into Spork."),
    ).toBeInTheDocument();
    expect(within(region).queryByRole("button", { name: "Accept unverified installs" })).not.toBeInTheDocument();
    expect(within(region).getByRole("button", { name: "Save repository" })).toBeDisabled();
  });

  test("llama.cpp shows its repository and says that Spork cannot install it yet", async () => {
    const daemon = repoDaemon([llama]);
    await renderEngines(daemon);
    const region = await repoRegion("llama.cpp");
    expect(await within(region).findByText("example/llama.cpp")).toBeInTheDocument();
    expect(
      within(region).getByText(
        "Spork cannot install llama.cpp yet, so it reads no release of this repository. The setting is kept.",
      ),
    ).toBeInTheDocument();
    expect(within(region).queryByText("Not accepted")).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Releases" })).not.toBeInTheDocument();
    expect(daemon.releaseReads).toEqual([]);
  });

  test("an engine without a repository setting shows no repository", async () => {
    await renderEngines(repoDaemon([{ ...basalt, id: "fake", name: "Fake engine" }]));
    const card = await screen.findByRole("group", { name: "Fake engine" });
    await waitFor(() => expect(within(card).queryByRole("region", { name: "Repository" })).not.toBeInTheDocument());
  });

  test("saves a fork, which is not accepted", async () => {
    const daemon = repoDaemon();
    const user = userEvent.setup();
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    await user.type(await within(region).findByRole("textbox", { name: "Repository to follow" }), fork);
    await user.click(within(region).getByRole("button", { name: "Save repository" }));
    await waitFor(() => expect(daemon.repositorySaves).toEqual([{ repo: fork, accept: false }]));
    expect(
      await within(region).findByText("Saved. Spork follows someone/basalt-fork from the next check for updates."),
    ).toBeInTheDocument();
    expect(within(region).getByText("Not accepted")).toBeInTheDocument();
    expect(within(region).getByRole("button", { name: "Accept unverified installs" })).toBeInTheDocument();
  });

  test("an acceptance asks first, says what it means, and holds after Accept", async () => {
    const daemon = repoDaemon();
    setBasaltRepo(daemon, { saved: fork, effective: fork, trust: "not_accepted" });
    const user = userEvent.setup();
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");

    await user.click(await within(region).findByRole("button", { name: "Accept unverified installs" }));
    let dialog = await screen.findByRole("alertdialog", { name: "Accept installs from someone/basalt-fork?" });
    expect(
      within(dialog).getByText(/It checks only that a download is complete, with a checksum from the same release\./),
    ).toBeInTheDocument();
    expect(within(dialog).getByText(/It cannot check who published the release\./)).toBeInTheDocument();
    expect(within(dialog).getByText("Installing a release runs its code on this machine.")).toBeInTheDocument();
    expect(within(dialog).getByText(/The choice holds for someone\/basalt-fork only\. A change of the repository asks again\./)).toBeInTheDocument();

    await user.click(within(dialog).getByRole("button", { name: "Do not accept" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(daemon.repositorySaves).toEqual([]);

    await user.click(within(region).getByRole("button", { name: "Accept unverified installs" }));
    dialog = await screen.findByRole("alertdialog", { name: "Accept installs from someone/basalt-fork?" });
    await user.click(within(dialog).getByRole("button", { name: "Accept" }));
    await waitFor(() => expect(daemon.repositorySaves).toEqual([{ repo: fork, accept: true }]));
    expect(await within(region).findByText("Accepted, not verified")).toBeInTheDocument();
    expect(within(region).getByRole("button", { name: "Take back the acceptance" })).toBeInTheDocument();
  });

  test("takes the acceptance back", async () => {
    const daemon = repoDaemon();
    setBasaltRepo(daemon, { saved: fork, effective: fork, trust: "accepted" });
    const user = userEvent.setup();
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    await user.click(await within(region).findByRole("button", { name: "Take back the acceptance" }));
    await waitFor(() => expect(daemon.repositorySaves).toEqual([{ repo: fork, accept: false }]));
    expect(await within(region).findByText("Not accepted")).toBeInTheDocument();
  });

  test.each([
    [
      "repo_not_https",
      "Spork cannot follow this repository. Spork reads a repository over HTTPS only.",
      "Spork reads a repository over HTTPS only. Write an address that starts with https, or owner/name for GitHub.",
    ],
    [
      "repo_invalid",
      "Spork cannot follow this repository. It is not a valid address.",
      "Spork cannot follow this repository. It is not a valid address.",
    ],
  ])("shows the refusal %s beside the field", async (code, message, shown) => {
    const daemon = repoDaemon();
    daemon.refuseRepository = { status: 400, code, message, field: "repo" };
    const user = userEvent.setup();
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    await user.type(await within(region).findByRole("textbox", { name: "Repository to follow" }), "forge.invalid/team/basalt");
    await user.click(within(region).getByRole("button", { name: "Save repository" }));
    expect(await within(region).findByText(shown)).toBeInTheDocument();
    expect(within(region).queryByText("The repository setting was not saved")).not.toBeInTheDocument();
  });

  test("a session of another device sees the repository and no form", async () => {
    const daemon = repoDaemon();
    daemon.localSessions = false;
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    expect(await within(region).findByText(localOnly)).toBeInTheDocument();
    expect(within(region).getByText("example/basalt")).toBeInTheDocument();
    expect(within(region).queryByRole("textbox")).not.toBeInTheDocument();
  });

  test("a refusal of another device hides the form and says why", async () => {
    const daemon = repoDaemon();
    daemon.refuseLocalSession = true;
    const user = userEvent.setup();
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    await user.type(await within(region).findByRole("textbox", { name: "Repository to follow" }), fork);
    await user.click(within(region).getByRole("button", { name: "Save repository" }));
    expect(await within(region).findByText(localOnly)).toBeInTheDocument();
    expect(within(region).queryByRole("textbox")).not.toBeInTheDocument();
    expect(daemon.repositorySaves).toEqual([]);
  });

  test("a saved value that Spork cannot follow shows its problem and no releases, and an empty save returns to the default", async () => {
    const daemon = repoDaemon();
    setBasaltRepo(daemon, {
      saved: "", effective: "", trust: "not_accepted",
      problem: "The config file names a repository for basalt that Spork cannot follow.",
    });
    const user = userEvent.setup();
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    expect(await screen.findByText("Spork cannot follow the saved repository")).toBeInTheDocument();
    expect(screen.getByText("The config file names a repository for basalt that Spork cannot follow.")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Releases" })).not.toBeInTheDocument();

    await user.click(within(region).getByRole("button", { name: "Save repository" }));
    await waitFor(() => expect(daemon.repositorySaves).toEqual([{ repo: "", accept: false }]));
    expect(await screen.findByRole("region", { name: "Releases" })).toBeInTheDocument();
  });
});

describe("the build of llama.cpp", () => {
  /** The two builds of an engine that has them. Invented repository names. */
  const builds = [
    { id: "upstream", repository: "example/basalt" },
    { id: "unsloth", repository: "someone/basalt-build" },
  ];

  test("a source choice fills the form and saves that repository", async () => {
    const daemon = repoDaemon();
    setBasaltRepo(daemon, { channels: builds });
    const user = userEvent.setup();
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");

    const unsloth = await within(region).findByRole("radio", { name: "Unsloth: someone/basalt-build" });
    expect(unsloth).not.toBeChecked();
    await user.click(unsloth);
    expect(unsloth).toBeChecked();
    expect(within(region).getByRole("radio", { name: "Upstream: example/basalt" })).not.toBeChecked();
    expect(within(region).getByRole("textbox", { name: "Repository to follow" })).toHaveValue("someone/basalt-build");

    await user.click(within(region).getByRole("button", { name: "Save repository" }));
    await waitFor(() => expect(daemon.repositorySaves).toEqual([{ repo: "someone/basalt-build", accept: false }]));
  });

  test("the default build is marked when the form holds the default repository", async () => {
    const daemon = repoDaemon();
    setBasaltRepo(daemon, { channels: builds });
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    expect(await within(region).findByRole("radio", { name: "Upstream: example/basalt" })).toBeChecked();
    expect(within(region).getByRole("radio", { name: "Unsloth: someone/basalt-build" })).not.toBeChecked();
  });

  test("a repository that matches no source marks no build", async () => {
    const daemon = repoDaemon();
    setBasaltRepo(daemon, { channels: builds, saved: fork, effective: fork });
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    expect(await within(region).findByRole("group", { name: "Build" })).toBeInTheDocument();
    for (const radio of within(region).getAllByRole("radio")) {
      expect(radio).not.toBeChecked();
    }
    expect(screen.queryByText(/^Build: /)).not.toBeInTheDocument();
  });

  test("with a saved problem, a click on a build marks it and fills the field", async () => {
    const daemon = repoDaemon();
    setBasaltRepo(daemon, {
      channels: builds, saved: "", effective: "", trust: "not_accepted",
      problem: "The config file names a repository for basalt that Spork cannot follow.",
    });
    const user = userEvent.setup();
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    const unsloth = await within(region).findByRole("radio", { name: "Unsloth: someone/basalt-build" });
    await user.click(unsloth);
    expect(unsloth).toBeChecked();
    expect(within(region).getByRole("textbox", { name: "Repository to follow" })).toHaveValue("someone/basalt-build");
  });

  test("the hint says the list shows the saved build until the person saves", async () => {
    const daemon = repoDaemon();
    setBasaltRepo(daemon, { channels: builds });
    const user = userEvent.setup();
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    const unsaved = "The list below shows the build you saved. Save to change it.";
    await user.click(await within(region).findByRole("radio", { name: "Unsloth: someone/basalt-build" }));
    expect(within(region).getByText(unsaved)).toBeInTheDocument();

    await user.click(within(region).getByRole("button", { name: "Save repository" }));
    await waitFor(() => expect(daemon.repositorySaves).toEqual([{ repo: "someone/basalt-build", accept: false }]));
    await waitFor(() => expect(within(region).queryByText(unsaved)).not.toBeInTheDocument());
  });

  test("an engine with no sources shows no build choice", async () => {
    await renderEngines(repoDaemon());
    const region = await repoRegion("Basalt");
    expect(await within(region).findByText("example/basalt")).toBeInTheDocument();
    expect(within(region).queryByRole("group", { name: "Build" })).not.toBeInTheDocument();
    expect(within(region).queryByRole("radio")).not.toBeInTheDocument();
  });

  test("the build choice has a group label and each option an accessible name", async () => {
    const daemon = repoDaemon();
    setBasaltRepo(daemon, { channels: builds });
    await renderEngines(daemon);
    const region = await repoRegion("Basalt");
    const group = await within(region).findByRole("group", { name: "Build" });
    expect(within(group).getAllByRole("radio")).toHaveLength(2);
    expect(within(group).getByRole("radio", { name: "Upstream: example/basalt" })).toBeInTheDocument();
    expect(within(group).getByRole("radio", { name: "Unsloth: someone/basalt-build" })).toBeInTheDocument();
  });
});
