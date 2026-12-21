import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { EngineStateWorking, type Catalog, type Engine } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import {
  ChatStream,
  FakeDaemon,
  chatEnd,
  chatEvent,
  fakeCatalog,
  fakeDoctorReport,
  fakeCleanReport,
  fakeDownload,
  fakeEngine,
  fakeHubRepo,
  fakeInstance,
  fakeMeta,
  fakeModel,
  fakeWarnFinding,
  textChunk,
} from "../../test/fakeDaemon";
import { Setup } from "./Setup";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the setup page at /setup, signed in to the fake daemon, once its reads have answered. */
async function renderSetup(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/setup" });
  const result = render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Setup />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  await waitFor(() => expect(screen.queryByText("Reading the state of this machine")).not.toBeInTheDocument());
  return result;
}

/** A real machine: not demo mode. Invented values. */
function realMachine(daemon: FakeDaemon, features: string[] = []): FakeDaemon {
  daemon.meta = { ...fakeMeta, demo: false, features: [...fakeMeta.features, ...features] };
  daemon.modelFolders = { dir: "", extra_dirs: [] };
  daemon.engines = [{ ...fakeEngine, id: "basalt", name: "Basalt", state: "not_found", folder: "", program: "", version: "" }];
  return daemon;
}

/** Basalt, working. Invented values. */
const basalt: Engine = { ...fakeEngine, id: "basalt", name: "Basalt", state: EngineStateWorking, version: "0.9.2" };

/** The heading and the state of a step: the section of the heading holds the state in data-state. */
function stepOf(heading: string): HTMLElement {
  const found = screen.getByRole("heading", { level: 2, name: heading });
  const section = found.closest("section");
  if (section === null) {
    throw new Error(`no section for ${heading}`);
  }
  return section;
}

/** A catalog whose first variant with a download belongs to Basalt. Invented values. */
function basaltCatalog(): Catalog {
  const catalog = structuredClone(fakeCatalog);
  const variant = catalog.families[0]?.variants[0];
  if (variant === undefined) {
    throw new Error("the fake catalog has no variant");
  }
  variant.engine = "basalt";
  return catalog;
}

/** A healthy setup up to the load: Basalt works, the folder is set, and one model is served. */
function readyToLoad(features: string[] = []): FakeDaemon {
  const daemon = realMachine(new FakeDaemon(), features);
  daemon.engines = [basalt];
  daemon.modelFolders = { dir: "/models/main", extra_dirs: [] };
  daemon.models = [{ ...fakeModel, engine: "basalt" }];
  return daemon;
}

describe("the setup page: the Doctor line", () => {
  test("shows the grade and the count of findings, and links Doctor", async () => {
    await renderSetup(realMachine(new FakeDaemon()));
    expect(screen.getByText("Doctor grade B. 1 finding needs a look.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Doctor" })).toHaveAttribute("href", "/doctor");
  });

  test("a healthy machine says that nothing needs a look", async () => {
    const daemon = realMachine(new FakeDaemon());
    daemon.doctorReport = fakeCleanReport();
    await renderSetup(daemon);
    expect(screen.getByText(new RegExp(`^Doctor grade ${daemon.doctorReport.grade}\\. Nothing needs a look\\.$`))).toBeInTheDocument();
  });

  test("grade C lists the failed checks, and the steps stay on the page", async () => {
    const daemon = realMachine(new FakeDaemon());
    const failed = { ...fakeWarnFinding, status: "fail", summary: "The sample switch failed." };
    daemon.doctorReport = fakeDoctorReport({ grade: "C", groups: [{ id: "system", title: "This machine", findings: [failed] }] });
    await renderSetup(daemon);
    expect(screen.getByText("Doctor grade C. These checks failed.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "The sample switch failed." })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "1. Install an engine" })).toBeInTheDocument();
  });
});

describe("the setup page: the steps", () => {
  test("a working Basalt is done and says so in one line", async () => {
    const daemon = realMachine(new FakeDaemon());
    daemon.engines = [basalt];
    await renderSetup(daemon);
    expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "done");
    expect(within(stepOf("1. Install an engine")).getByText("Basalt is installed and works.")).toBeInTheDocument();
    expect(stepOf("2. Choose a models folder")).toHaveAttribute("data-state", "current");
  });

  test("a later step shows its state alone, with no control", async () => {
    await renderSetup(realMachine(new FakeDaemon()));
    expect(stepOf("3. Download a model")).toHaveAttribute("data-state", "later");
    expect(within(stepOf("3. Download a model")).queryByRole("button")).not.toBeInTheDocument();
  });

  test("Skip this step holds for this visit, and Do this step brings the step back", async () => {
    const user = userEvent.setup();
    await renderSetup(realMachine(new FakeDaemon()));
    await user.click(screen.getByRole("button", { name: "Skip this step" }));
    expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "skipped");
    expect(stepOf("2. Choose a models folder")).toHaveAttribute("data-state", "current");
    await user.click(within(stepOf("1. Install an engine")).getByRole("button", { name: "Do this step" }));
    expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "current");
  });

  test("the folder step has no default path, and saves the main folder", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    daemon.engines = [basalt];
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    await renderSetup(daemon);
    const field = screen.getByRole("textbox", { name: "Folder" });
    expect(field).toHaveValue("");
    await user.type(field, "/models/heron");
    await user.click(screen.getByRole("button", { name: "Save folder" }));
    await waitFor(() => expect(daemon.folderSaves).toEqual([{ dir: "/models/heron", extra_dirs: [] }]));
    await waitFor(() => expect(stepOf("2. Choose a models folder")).toHaveAttribute("data-state", "done"));
  });

  test("a refused folder shows the field error", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    daemon.engines = [basalt];
    daemon.modelFolders = { dir: "", extra_dirs: [] };
    daemon.refuseFolders = { status: 400, code: "folder_not_found", message: "That folder does not exist.", field: "dir" };
    await renderSetup(daemon);
    await user.type(screen.getByRole("textbox", { name: "Folder" }), "/models/nowhere");
    await user.click(screen.getByRole("button", { name: "Save folder" }));
    expect(await screen.findByText("That folder does not exist.")).toBeInTheDocument();
  });

  test("with no catalog the model step's one primary action opens Discover", async () => {
    const daemon = readyToLoad();
    daemon.models = [];
    await renderSetup(daemon);
    expect(stepOf("3. Download a model")).toHaveAttribute("data-state", "current");
    expect(screen.getByRole("button", { name: "Open Discover" })).toBeInTheDocument();
  });

  test("the model step downloads a pick with one press, and shows its progress", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad(["catalog", "downloads"]);
    daemon.models = [];
    daemon.catalog = basaltCatalog();
    await renderSetup(daemon);
    await user.click(await screen.findByRole("button", { name: /^Download Heron 7B/ }));
    await waitFor(() => expect(daemon.hubDownloads).toHaveLength(1));
    expect(await screen.findByRole("button", { name: "Cancel download" })).toBeInTheDocument();
    expect(screen.getByText(/You can leave this page\. The download goes on in Spork\./)).toBeInTheDocument();
  });

  test("a failed download says so and offers Retry", async () => {
    const daemon = readyToLoad(["catalog", "downloads"]);
    daemon.models = [];
    daemon.catalog = basaltCatalog();
    daemon.hubDownloads = [
      fakeDownload({
        repo: fakeHubRepo.id,
        commit: fakeHubRepo.commit,
        choice: "gguf:heron-7b-Q4_K_M.gguf",
        state: "failed",
      }),
    ];
    await renderSetup(daemon);
    expect(await screen.findByText("The download did not finish.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
  });

  test("the load step loads the model with no settings", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Load Demo Chat 1B" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "demo-chat" }]));
  });

  test("a refused load shows the daemon's words and Open Serve", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.refuseStart = { status: 500, code: "internal_error", message: "Spork could not start the model." };
    await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Load Demo Chat 1B" }));
    expect(await screen.findByText("The model did not load.")).toBeInTheDocument();
    expect(screen.getByText("Spork could not start the model.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Serve" })).toHaveAttribute("href", "/serve");
  });

  test("the reply step sends the prompt and shows the reply", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.instances = [
      fakeInstance({ state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" }),
    ];
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    expect(daemon.chats[0]).toMatchObject({ model: "demo-chat", messages: [{ role: "user", content: "Say hello in one sentence." }] });
    stream.send(chatEvent(textChunk("Hello there.")));
    expect(await screen.findByText("Hello there.")).toBeInTheDocument();
    stream.send(chatEnd(3));
    expect(await screen.findByText("Demo Chat 1B replied.")).toBeInTheDocument();
  });

  test("a reply that stops says so and offers Try again", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.instances = [
      fakeInstance({ state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" }),
    ];
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    act(() => stream.cut());
    expect(await screen.findByText("The model did not reply.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  test("the connect step shows the command and links Integrations", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.instances = [
      fakeInstance({ state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" }),
    ];
    await renderSetup(daemon);
    await user.click(within(stepOf("5. Get a first reply")).getByRole("button", { name: "Skip this step" }));
    expect(stepOf("6. Connect a tool")).toHaveAttribute("data-state", "current");
    expect(screen.getByText("spork launch claude-code")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Integrations" })).toHaveAttribute("href", "/integrations");
  });

  test("a broken Basalt sends the person to Engines and installs nothing", async () => {
    const daemon = realMachine(new FakeDaemon(), ["engine_install"]);
    daemon.engines = [{ ...basalt, state: "failed", problem: "The program did not answer." }];
    await renderSetup(daemon);
    expect(screen.getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/engines");
    expect(screen.queryByRole("button", { name: /Install Basalt/ })).not.toBeInTheDocument();
  });
});
