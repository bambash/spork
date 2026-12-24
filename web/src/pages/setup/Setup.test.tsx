import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  EngineChecksumSigned,
  EngineReleaseBlockedNotAccepted,
  EngineStateWorking,
  CatalogFailureLongPrompt,
  FitBasisCurrent,
  FitLabelFits,
  FitLabelTight,
  FitLabelWillNotFit,
  FitReasonWeightsExceedMemory,
  FitUnavailableMachineSettling,
  MachineMemoryDiscrete,
  TopicEngineInstallFinished,
  TopicFleetInstance,
  type Catalog,
  type CatalogFamily,
  type CatalogVariant,
  type Engine,
  type EngineInstall,
  type EngineRelease,
  type EngineReleases,
  type FitListResponse,
} from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { LinuxWordsContext } from "../../strings";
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
  fakeIntegration,
  fakeInstance,
  fakeMachine,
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

/** Renders the setup page at /setup, signed in to the fake daemon, once its reads have answered. `linux` gives the words of Linux. */
async function renderSetup(daemon: FakeDaemon, linux = false) {
  current = await signedInApi(daemon);
  const { hook, history } = memoryLocation({ path: "/setup", record: true });
  const result = render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <LinuxWordsContext.Provider value={linux}>
            <Setup />
          </LinuxWordsContext.Provider>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  await waitFor(() => expect(screen.queryByText("Reading the state of this machine")).not.toBeInTheDocument());
  return { ...result, history };
}

/** A real machine: not demo mode. Invented values. */
function realMachine(daemon: FakeDaemon, features: string[] = []): FakeDaemon {
  daemon.meta = { ...fakeMeta, demo: false, features: [...fakeMeta.features, "chat", ...features] };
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

  test("Skip this step saves the step, and a new render reads it", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    const { unmount } = await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "skipped"));
    expect(daemon.setupSaves).toEqual([{ dismissed: false, finished: false, replied: false, skipped: ["engine"] }]);
    expect(stepOf("2. Choose a models folder")).toHaveAttribute("data-state", "current");
    unmount();
    current?.api.stop();
    await renderSetup(daemon);
    expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "skipped");
    expect(stepOf("2. Choose a models folder")).toHaveAttribute("data-state", "current");
  });

  test("Do this step takes the step out of the saved skipped steps", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    daemon.setupState = { ...daemon.setupState, skipped: ["engine"] };
    await renderSetup(daemon);
    expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "skipped");
    await user.click(within(stepOf("1. Install an engine")).getByRole("button", { name: "Do this step" }));
    await waitFor(() => expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "current"));
    expect(daemon.setupSaves).toEqual([{ dismissed: false, finished: false, replied: false, skipped: [] }]);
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
        failure: { code: "hub_refused", message: "The Hub refused the file." },
      }),
    ];
    await renderSetup(daemon);
    expect(await screen.findByText("The download did not finish.")).toBeInTheDocument();
    expect(screen.getByText("The Hub refused the file.")).toBeInTheDocument();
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

  test("a refused load shows the daemon's words and Open Models", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.refuseStart = { status: 500, code: "internal_error", message: "Spork could not start the model." };
    await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Load Demo Chat 1B" }));
    expect(await screen.findByText("The model did not load.")).toBeInTheDocument();
    expect(screen.getByText("Spork could not start the model.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");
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
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("Say hello in one sentence.");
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
    await waitFor(() => expect(stepOf("6. Connect a tool")).toHaveAttribute("data-state", "current"));
    expect(screen.getByText("spork launch claude-code")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Integrations" })).toHaveAttribute("href", "/integrations");
  });

  test("a broken Basalt sends the person to Engines and installs nothing", async () => {
    const daemon = realMachine(new FakeDaemon(), ["engine_install"]);
    daemon.engines = [{ ...basalt, state: "failed", problem: "The program did not answer." }];
    await renderSetup(daemon);
    expect(screen.getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/models/engines");
    expect(screen.queryByRole("button", { name: /Install Basalt/ })).not.toBeInTheDocument();
  });
});

/** The feature list of the fake demo daemon, as the daemon offers it. */
const DEMO_FEATURES = [
  "daemon", "machine", "fleet", "chat", "vitals", "gateway_settings", "doctor", "gateway_keys", "usage",
  "engines", "bench", "integrations", "catalog", "model_settings", "notifications", "events",
];

/** A demo profile, as `spork serve --demo` offers it: the listed features, and the folder service off. */
function demoDaemon(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, demo: true, features: DEMO_FEATURES };
  daemon.folderService = "off";
  daemon.engineInstallService = "off";
  return daemon;
}

describe("the setup page: demo mode", () => {
  test("a fresh profile in demo mode reaches a first reply through the steps", async () => {
    const user = userEvent.setup();
    const daemon = demoDaemon();
    const stream = new ChatStream();
    daemon.chatHandler = () => stream.response;
    await renderSetup(daemon);
    expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "done");
    expect(stepOf("2. Choose a models folder")).toHaveAttribute("data-state", "off");
    expect(within(stepOf("2. Choose a models folder")).getByText("This Spork does not offer this step. The other steps still work.")).toBeInTheDocument();
    expect(screen.queryByText(/Models folder:/)).not.toBeInTheDocument();
    expect(stepOf("3. Download a model")).toHaveAttribute("data-state", "done");
    expect(stepOf("4. Load the model")).toHaveAttribute("data-state", "current");

    await user.click(screen.getByRole("button", { name: "Load Demo Chat 1B" }));
    await waitFor(() => expect(daemon.starts).toHaveLength(1));
    const started = daemon.instances[0];
    if (started === undefined) {
      throw new Error("the load did not start an instance");
    }
    daemon.instances = [{ ...started, state: "ready", in_flight: 0 }];
    act(() => daemon.publish(TopicFleetInstance, daemon.instances[0]));
    await waitFor(() => expect(stepOf("5. Get a first reply")).toHaveAttribute("data-state", "current"));

    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    stream.send(chatEvent(textChunk("Hello there.")));
    stream.send(chatEnd(3));
    expect(await screen.findByText("Demo Chat 1B replied.")).toBeInTheDocument();
    expect(stepOf("6. Connect a tool")).toHaveAttribute("data-state", "current");
    expect(screen.getByText("spork launch claude-code")).toBeInTheDocument();
  });

  test("a daemon without the folder service shows the folder step as not offered, and the next step is current", async () => {
    const daemon = realMachine(new FakeDaemon());
    daemon.engines = [basalt];
    daemon.folderService = "off";
    await renderSetup(daemon);
    expect(stepOf("2. Choose a models folder")).toHaveAttribute("data-state", "off");
    expect(within(stepOf("2. Choose a models folder")).getByText("This Spork does not offer this step. The other steps still work.")).toBeInTheDocument();
    expect(stepOf("3. Download a model")).toHaveAttribute("data-state", "current");
  });
});

describe("the setup page: failures", () => {
  test("a failed Doctor read says so, and Try again reads it again", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    daemon.refuseDoctorRead = { status: 500, code: "internal_error", message: "Spork could not read the report." };
    await renderSetup(daemon);
    expect(screen.getByText("Spork could not read the Doctor report.")).toBeInTheDocument();
    daemon.refuseDoctorRead = null;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Doctor grade B. 1 finding needs a look.")).toBeInTheDocument();
  });

  test("a failed load read fails its step, and Try again reads it again", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.refuseFleetRead = { status: 500, code: "internal_error", message: "Spork could not read the fleet." };
    await renderSetup(daemon);
    const load = stepOf("4. Load the model");
    expect(within(load).getByText("Spork could not read this step.")).toBeInTheDocument();
    daemon.refuseFleetRead = null;
    await user.click(within(load).getByRole("button", { name: "Try again" }));
    expect(await within(load).findByRole("button", { name: "Load Demo Chat 1B" })).toBeInTheDocument();
  });

  test("a skip does not hide a failure of a later step", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    daemon.engines = [basalt];
    daemon.modelFolders = { dir: "/models/main", extra_dirs: [] };
    daemon.models = [];
    daemon.refuseFleetRead = { status: 500, code: "internal_error", message: "Spork could not read the fleet." };
    await renderSetup(daemon);
    await user.click(within(stepOf("3. Download a model")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("3. Download a model")).toHaveAttribute("data-state", "skipped"));
    await waitFor(() => expect(within(stepOf("4. Load the model")).getByText("Spork could not read this step.")).toBeInTheDocument());
  });
});

describe("the setup page: a load", () => {
  test("a load that is loading shows its ticket, and Load is not offered", async () => {
    const daemon = readyToLoad();
    daemon.instances = [fakeInstance({ state: "loading", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" })];
    await renderSetup(daemon);
    const load = stepOf("4. Load the model");
    expect(load).toHaveAttribute("data-state", "current");
    expect(within(load).getByText("Demo Chat 1B")).toBeInTheDocument();
    expect(within(load).queryByRole("button", { name: /^Load / })).not.toBeInTheDocument();
  });

  test("a failed load shows the daemon's advice", async () => {
    const daemon = readyToLoad();
    daemon.instances = [
      fakeInstance({
        state: "failed",
        model: "demo-chat",
        model_name: "Demo Chat 1B",
        served_name: "demo-chat",
        failure: {
          class: "out_of_memory",
          code: "load_failed",
          message: "The engine ran out of memory while it read the model.",
          log_tail: [],
          advice: {
            code: "load_failed",
            cause: "The model needs more memory than this laptop has free.",
            next_step: "Close other programs, then load again.",
            action: "",
            field_note: "",
            setting: "",
            certain: true,
            harmless_lines: [],
          },
        },
      }),
    ];
    await renderSetup(daemon);
    expect(screen.getByText("The model needs more memory than this laptop has free.")).toBeInTheDocument();
    expect(screen.getByText("Close other programs, then load again.")).toBeInTheDocument();
  });

  test("a load with no model sends the person back to the model step", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    daemon.engines = [basalt];
    daemon.modelFolders = { dir: "/models/main", extra_dirs: [] };
    daemon.models = [];
    await renderSetup(daemon);
    await user.click(within(stepOf("3. Download a model")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(within(stepOf("4. Load the model")).getByText("Loading needs a model.")).toBeInTheDocument());
    const load = stepOf("4. Load the model");
    await user.click(within(load).getByRole("button", { name: "Do this step" }));
    await waitFor(() => expect(stepOf("3. Download a model")).toHaveAttribute("data-state", "current"));
  });
});

/** A fit list with one entry. Invented values. */
function fitListOf(model: string, label: string | null, unavailable: string | null = null): FitListResponse {
  return {
    models: [{ model, label, unavailable }],
    truncated: false,
    basis: label === null ? null : FitBasisCurrent,
  };
}

/** A machine ready to load Demo Chat 1B on the fake engine. */
function readyWithFit(list: FitListResponse | null): FakeDaemon {
  const daemon = readyToLoad();
  daemon.models = [{ ...fakeModel, engine: "fake" }];
  daemon.engines = [fakeEngine];
  daemon.fitList = list;
  return daemon;
}

const fitWords = /Fits|Streams from disk|Tight|Will not fit|This load may fail|expects this load to fail/;

describe("the setup page: the fit of the model to load", () => {
  test("the load step shows the fit label of the model", async () => {
    await renderSetup(readyWithFit(fitListOf("demo-chat", FitLabelFits)));
    const load = stepOf("4. Load the model");
    expect(await within(load).findByText("Fits")).toBeInTheDocument();
    expect(within(load).getByRole("button", { name: "Load Demo Chat 1B" })).toBeEnabled();
  });

  test("a tight verdict shows its words and keeps Load", async () => {
    await renderSetup(readyWithFit(fitListOf("demo-chat", FitLabelTight)));
    const load = stepOf("4. Load the model");
    expect(await within(load).findByText("Tight")).toBeInTheDocument();
    expect(within(load).getByText("This load may fail.")).toBeInTheDocument();
    expect(within(load).getByRole("button", { name: "Load Demo Chat 1B" })).toBeEnabled();
  });

  test("will_not_fit shows its words and keeps Load, and the load still starts", async () => {
    const user = userEvent.setup();
    const daemon = readyWithFit(fitListOf("demo-chat", FitLabelWillNotFit));
    await renderSetup(daemon);
    const load = stepOf("4. Load the model");
    expect(await within(load).findByText("Will not fit")).toBeInTheDocument();
    expect(within(load).getByText("Spork expects this load to fail. You can still load it.")).toBeInTheDocument();
    // One Models link only: the existing one.
    expect(within(load).getAllByRole("link", { name: /Models/ })).toHaveLength(1);
    await user.click(within(load).getByRole("button", { name: "Load Demo Chat 1B" }));
    await waitFor(() => expect(daemon.starts).toEqual([{ model: "demo-chat" }]));
  });

  test.each<[string, FitListResponse | null]>([
    ["the route is missing", null],
    ["the verdict is unavailable", fitListOf("demo-chat", null, FitUnavailableMachineSettling)],
    ["the list has no entry for the model", fitListOf("other-model", FitLabelWillNotFit)],
  ])("no verdict shows nothing and never blocks the step: %s", async (_name, list) => {
    const daemon = readyWithFit(list);
    await renderSetup(daemon);
    await waitFor(() => expect(daemon.fitReads).toBeGreaterThan(0));
    await act(() => Promise.resolve());
    const load = stepOf("4. Load the model");
    expect(load).not.toHaveTextContent(fitWords);
    expect(within(load).getByRole("button", { name: "Load Demo Chat 1B" })).toBeEnabled();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

describe("the setup page: a reply", () => {
  /** A machine with a loaded model that can reply. Invented values. */
  function loadedDaemon(stream: ChatStream): FakeDaemon {
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.instances = [fakeInstance({ state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" })];
    daemon.chatHandler = () => stream.response;
    return daemon;
  }

  test("the reply text stays under the done line, and the done line keeps the model name after an unload", async () => {
    const user = userEvent.setup();
    const stream = new ChatStream();
    const daemon = loadedDaemon(stream);
    await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    stream.send(chatEvent(textChunk("Hello there.")));
    stream.send(chatEnd(3));
    expect(await screen.findByText("Demo Chat 1B replied.")).toBeInTheDocument();
    expect(screen.getByText("Hello there.")).toBeInTheDocument();
    daemon.instances = [];
    act(() => daemon.publish(TopicFleetInstance, fakeInstance({ state: "stopped" })));
    await waitFor(() => expect(screen.queryByRole("button", { name: "Send" })).not.toBeInTheDocument());
    expect(screen.getByText("Demo Chat 1B replied.")).toBeInTheDocument();
  });

  test("unmounting the page aborts an open reply", async () => {
    const user = userEvent.setup();
    const stream = new ChatStream();
    const daemon = loadedDaemon(stream);
    const { unmount } = await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    unmount();
    await waitFor(() => expect(stream.cancelled).toBe(true));
  });

  test("a reply with no loaded model sends the person back to the load step", async () => {
    const user = userEvent.setup();
    const stream = new ChatStream();
    const daemon = loadedDaemon(stream);
    daemon.instances = [];
    await renderSetup(daemon);
    await user.click(within(stepOf("4. Load the model")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(within(stepOf("5. Get a first reply")).getByText("Load a model first.")).toBeInTheDocument());
    const reply = stepOf("5. Get a first reply");
    await user.click(within(reply).getByRole("button", { name: "Do this step" }));
    await waitFor(() => expect(stepOf("4. Load the model")).toHaveAttribute("data-state", "current"));
  });
});

describe("the setup page: skipped steps 3 to 6", () => {
  test("step 3 skipped shows Do this step, which brings it back", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    daemon.engines = [basalt];
    daemon.modelFolders = { dir: "/models/main", extra_dirs: [] };
    daemon.models = [];
    await renderSetup(daemon);
    await user.click(within(stepOf("3. Download a model")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("3. Download a model")).toHaveAttribute("data-state", "skipped"));
    await user.click(within(stepOf("3. Download a model")).getByRole("button", { name: "Do this step" }));
    await waitFor(() => expect(stepOf("3. Download a model")).toHaveAttribute("data-state", "current"));
  });

  test("step 4 skipped shows Do this step, which brings it back", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    await renderSetup(daemon);
    await user.click(within(stepOf("4. Load the model")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("4. Load the model")).toHaveAttribute("data-state", "skipped"));
    await user.click(within(stepOf("4. Load the model")).getByRole("button", { name: "Do this step" }));
    await waitFor(() => expect(stepOf("4. Load the model")).toHaveAttribute("data-state", "current"));
  });

  test("step 5 skipped shows Do this step, which brings it back", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.instances = [fakeInstance({ state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" })];
    await renderSetup(daemon);
    await user.click(within(stepOf("5. Get a first reply")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("5. Get a first reply")).toHaveAttribute("data-state", "skipped"));
    await user.click(within(stepOf("5. Get a first reply")).getByRole("button", { name: "Do this step" }));
    await waitFor(() => expect(stepOf("5. Get a first reply")).toHaveAttribute("data-state", "current"));
  });

  test("step 6 skipped shows Do this step, which brings it back", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.instances = [fakeInstance({ state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" })];
    await renderSetup(daemon);
    await user.click(within(stepOf("5. Get a first reply")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("5. Get a first reply")).toHaveAttribute("data-state", "skipped"));
    await user.click(within(stepOf("6. Connect a tool")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("6. Connect a tool")).toHaveAttribute("data-state", "skipped"));
    await user.click(within(stepOf("6. Connect a tool")).getByRole("button", { name: "Do this step" }));
    await waitFor(() => expect(stepOf("6. Connect a tool")).toHaveAttribute("data-state", "current"));
  });
});

describe("the setup page: Finish", () => {
  test("Finish saves finished and opens Home", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.instances = [fakeInstance({ state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" })];
    const { history } = await renderSetup(daemon);
    await user.click(within(stepOf("5. Get a first reply")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("6. Connect a tool")).toHaveAttribute("data-state", "current"));
    await user.click(screen.getByRole("button", { name: "Finish" }));
    await waitFor(() => expect(history[history.length - 1]).toBe("/"));
    expect(daemon.setupState.finished).toBe(true);
  });

  test("Finish is the one primary button only when Connect is current or no step is current", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    daemon.integrationList = { integrations: [fakeIntegration({ state: "applied" })], gateway_url: "", read_only: false };
    await renderSetup(daemon);
    // Connect is done, and the engine step is current: Finish shows, plain.
    expect(screen.getByRole("button", { name: "Finish" }).className).not.toMatch(/primary/);
    await user.click(within(stepOf("1. Install an engine")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "skipped"));
    await user.click(within(stepOf("2. Choose a models folder")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("2. Choose a models folder")).toHaveAttribute("data-state", "skipped"));
    await user.click(within(stepOf("3. Download a model")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("3. Download a model")).toHaveAttribute("data-state", "skipped"));
    await user.click(within(stepOf("4. Load the model")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("4. Load the model")).toHaveAttribute("data-state", "skipped"));
    await user.click(within(stepOf("5. Get a first reply")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("5. Get a first reply")).toHaveAttribute("data-state", "skipped"));
    // Connect is current now: Finish is primary.
    await waitFor(() => expect(screen.getByRole("button", { name: "Finish" }).className).toMatch(/primary/));
  });
});

describe("the setup page: the engine install", () => {
  /** One release of Basalt, with the fields that the page reads. Invented values. */
  function releaseOf(version: string, extra: Partial<EngineRelease> = {}): EngineRelease {
    return {
      checksum: EngineChecksumSigned, version, tag: `v${version}`, published_at: "2026-01-01T00:00:00Z", prerelease: false,
      notes: "", notes_cut: false, signed: true, archive_bytes: 97_051_989, installed: false, newer: true, verified: true,
      installable: true, blocked: "", ...extra,
    };
  }

  /** The checked releases of Basalt, from its verified repository. Invented values. */
  function basaltReleases(releases: EngineRelease[]): EngineReleases {
    return {
      channel: "", engine: "basalt", platform: "windows-arm64", checked_at: "2026-01-01T00:00:00Z", check_error: "",
      default_version: "", repository: "example/basalt", trust: "verified", default_comparable: true, latest: "",
      can_install: true,
      install: { advanced: false, needs_confirm: false, download_bytes: 0, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
      releases,
    };
  }

  /** One install of Basalt, running its first step. Invented values. */
  function jobOf(state: string, extra: Partial<EngineInstall> = {}): EngineInstall {
    return {
      id: "j-1a2b3c4d5e6f", engine: "basalt", version: "0.9.3", make_default: false, state,
      steps: [{ name: "release", state: "done", done_bytes: 0, total_bytes: 0, note: "" }, { name: "download", state: state === "running" ? "running" : "failed", done_bytes: 0, total_bytes: 0, note: "" }],
      log_tail: [], warnings: [], failed_step: "", code: "", message: "", detail: "", copy_id: "", folder: "",
      previous_default_version: "", made_default: false, default_error: "", running_on_previous: false,
      started_at: "2026-01-01T00:00:00Z", ended_at: state === "running" ? null : "2026-01-01T00:05:00Z", ...extra,
    };
  }

  /** A machine with the install feature on, and Basalt not installed. */
  function installDaemon(): FakeDaemon {
    return realMachine(new FakeDaemon(), ["engine_install"]);
  }

  /** An engine of the list other than Basalt. Invented values. */
  function otherEngine(id: string, name: string): Engine {
    return { ...fakeEngine, id, name, state: "not_found", folder: "", program: "", version: "" };
  }

  function llamaCpp(): Engine {
    return otherEngine("llamacpp", "llama.cpp");
  }

  function vLlm(): Engine {
    return otherEngine("vllm", "vLLM");
  }

  /** The daemon with the engines added to the list. */
  function withOthers(daemon: FakeDaemon, others: Engine[]): FakeDaemon {
    daemon.engines = [...daemon.engines, ...others];
    return daemon;
  }

  /** Waits until the page has the repository answer of each engine. A line that depends on the answer has had its chance to show then. */
  async function waitForRepositories(ids: readonly string[]): Promise<void> {
    await waitFor(() => {
      for (const id of ids) {
        expect(current?.api.queries.getQueryState([...queryKeys.engineRepository, id])?.status).toBe("success");
      }
    });
  }

  /** Sets whether the repository of an engine has a channel on this system. */
  function setChannel(daemon: FakeDaemon, engineId: string, channel: boolean): void {
    const saved = daemon.engineRepositories[engineId];
    if (saved === undefined) {
      throw new Error(`the fake daemon has no repository for ${engineId}`);
    }
    daemon.engineRepositories[engineId] = { ...saved, has_channel: channel };
  }

  test("a verified release installs with one press, and the request names the repository", async () => {
    const user = userEvent.setup();
    const daemon = installDaemon();
    daemon.engineReleases.basalt = basaltReleases([releaseOf("0.9.3")]);
    await renderSetup(daemon);
    await user.click(await within(stepOf("1. Install an engine")).findByRole("button", { name: "Install Basalt 0.9.3" }));
    await waitFor(() => expect(daemon.installRequests).toHaveLength(1));
    expect(daemon.installRequests[0]).toMatchObject({ repository: "example/basalt" });
  });

  test("an unverified release needs the dialog's confirmation before any request", async () => {
    const user = userEvent.setup();
    const daemon = installDaemon();
    daemon.engineReleases.basalt = basaltReleases([releaseOf("0.9.3", { verified: false })]);
    await renderSetup(daemon);
    await user.click(await within(stepOf("1. Install an engine")).findByRole("button", { name: "Install Basalt 0.9.3" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(daemon.installRequests).toHaveLength(0);
    await user.click(within(dialog).getByRole("button", { name: "Install Basalt 0.9.3" }));
    await waitFor(() => expect(daemon.installRequests).toHaveLength(1));
    expect(daemon.installRequests[0]).toMatchObject({ repository: "example/basalt" });
  });

  test("a running install shows its progress", async () => {
    const daemon = installDaemon();
    daemon.engineReleases.basalt = basaltReleases([releaseOf("0.9.3")]);
    daemon.engineInstalls.basalt = [jobOf("running")];
    await renderSetup(daemon);
    expect(await within(stepOf("1. Install an engine")).findByRole("button", { name: /cancel/i })).toBeInTheDocument();
  });

  test("a failed install shows its failure", async () => {
    const daemon = installDaemon();
    daemon.engineReleases.basalt = basaltReleases([releaseOf("0.9.3")]);
    daemon.engineInstalls.basalt = [jobOf("failed", { message: "The download stopped." })];
    await renderSetup(daemon);
    expect(await within(stepOf("1. Install an engine")).findByText("The download stopped.")).toBeInTheDocument();
  });

  test("with the install feature off the step shows the link to Engines and no install button", async () => {
    const daemon = realMachine(new FakeDaemon());
    await renderSetup(daemon);
    const step = stepOf("1. Install an engine");
    expect(within(step).getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/models/engines");
    expect(within(step).queryByRole("button", { name: /^Install Basalt/ })).not.toBeInTheDocument();
  });

  test("the other engines of the install step link to the Engines tab and its folders", async () => {
    const user = userEvent.setup();
    await renderSetup(withOthers(installDaemon(), [llamaCpp(), vLlm()]));
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Other engines and copies" }));
    expect(within(step).getByRole("link", { name: "Basalt is already on this laptop? Add its folder." })).toHaveAttribute(
      "href",
      "/models/engines#folders",
    );
    expect(await within(step).findByRole("link", { name: "Install llama.cpp or vLLM." })).toHaveAttribute("href", "/models/engines");
  });

  test("an engine without a channel is not named, and its releases and installs are not read", async () => {
    const user = userEvent.setup();
    const daemon = withOthers(installDaemon(), [llamaCpp(), vLlm()]);
    setChannel(daemon, "llamacpp", false);
    setChannel(daemon, "vllm", false);
    await renderSetup(daemon);
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Other engines and copies" }));
    await waitForRepositories(["llamacpp", "vllm"]);
    expect(within(step).getByRole("link", { name: "Basalt is already on this laptop? Add its folder." })).toBeInTheDocument();
    expect(within(step).queryByRole("link", { name: /^Install / })).not.toBeInTheDocument();
    expect(Object.keys(daemon.engineListReads).filter((key) => key !== "basalt/releases" && key !== "basalt/installs")).toEqual([]);
  });

  test("only an engine with a channel is named, and the other one is not asked for its releases or installs", async () => {
    const user = userEvent.setup();
    const daemon = withOthers(installDaemon(), [llamaCpp(), vLlm()]);
    setChannel(daemon, "vllm", false);
    await renderSetup(daemon);
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Other engines and copies" }));
    expect(await within(step).findByRole("link", { name: "Install llama.cpp." })).toHaveAttribute("href", "/models/engines");
    await waitForRepositories(["llamacpp", "vllm"]);
    expect(within(step).queryByRole("link", { name: /vLLM/ })).not.toBeInTheDocument();
    expect(daemon.engineListReads["vllm/releases"] ?? 0).toBe(0);
    expect(daemon.engineListReads["vllm/installs"] ?? 0).toBe(0);
  });

  test("the line of the other engines waits for a repository answer that is out, and shows after it", async () => {
    const user = userEvent.setup();
    const daemon = withOthers(installDaemon(), [llamaCpp()]);
    let answer: () => void = () => undefined;
    daemon.repositoryHold["llamacpp"] = new Promise<void>((resolve) => {
      answer = resolve;
    });
    await renderSetup(daemon);
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Other engines and copies" }));
    expect(within(step).getByRole("link", { name: "Basalt is already on this laptop? Add its folder." })).toBeInTheDocument();
    expect(within(step).queryByRole("link", { name: /^Install / })).not.toBeInTheDocument();
    expect(daemon.repositoryReads["llamacpp"]).toBeUndefined();
    answer();
    expect(await within(step).findByRole("link", { name: "Install llama.cpp." })).toHaveAttribute("href", "/models/engines");
  });

  /** Sets the problem that the repository of an engine reports. Invented values. */
  function setProblem(daemon: FakeDaemon, engineId: string, problem: string): void {
    const saved = daemon.engineRepositories[engineId];
    if (saved === undefined) {
      throw new Error(`the fake daemon has no repository for ${engineId}`);
    }
    daemon.engineRepositories[engineId] = { ...saved, problem };
  }

  test("an engine whose repository read fails is not named", async () => {
    const user = userEvent.setup();
    const daemon = withOthers(installDaemon(), [llamaCpp(), vLlm()]);
    delete daemon.engineRepositories.llamacpp;
    await renderSetup(daemon);
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Other engines and copies" }));
    await waitFor(() => {
      expect(current?.api.queries.getQueryState([...queryKeys.engineRepository, "llamacpp"])?.status).toBe("error");
      expect(current?.api.queries.getQueryState([...queryKeys.engineRepository, "vllm"])?.status).toBe("success");
    });
    expect(await within(step).findByRole("link", { name: "Install vLLM." })).toHaveAttribute("href", "/models/engines");
    expect(within(step).queryByRole("link", { name: /llama\.cpp/ })).not.toBeInTheDocument();
  });

  test("an engine whose repository has a problem is not named", async () => {
    const user = userEvent.setup();
    const daemon = withOthers(installDaemon(), [llamaCpp(), vLlm()]);
    setProblem(daemon, "llamacpp", "Invented problem.");
    await renderSetup(daemon);
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Other engines and copies" }));
    await waitForRepositories(["llamacpp", "vllm"]);
    expect(await within(step).findByRole("link", { name: "Install vLLM." })).toHaveAttribute("href", "/models/engines");
    expect(within(step).queryByRole("link", { name: /llama\.cpp/ })).not.toBeInTheDocument();
  });

  test("an engine whose answer changes to no leaves the line", async () => {
    const user = userEvent.setup();
    const daemon = withOthers(installDaemon(), [llamaCpp(), vLlm()]);
    await renderSetup(daemon);
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Other engines and copies" }));
    expect(await within(step).findByRole("link", { name: "Install llama.cpp or vLLM." })).toBeInTheDocument();
    setChannel(daemon, "llamacpp", false);
    const api = current?.api;
    if (api === undefined) {
      throw new Error("the page has no API");
    }
    await act(() => api.queries.invalidateQueries({ queryKey: queryKeys.engineRepository }));
    expect(await within(step).findByRole("link", { name: "Install vLLM." })).toHaveAttribute("href", "/models/engines");
    expect(within(step).queryByRole("link", { name: /llama\.cpp/ })).not.toBeInTheDocument();
  });

  test("on Linux the folder link names the machine, not the laptop", async () => {
    const user = userEvent.setup();
    await renderSetup(installDaemon(), true);
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Other engines and copies" }));
    expect(within(step).getByRole("link", { name: "Basalt is already on this machine? Add its folder." })).toBeInTheDocument();
    expect(within(step).queryByText(/laptop/)).not.toBeInTheDocument();
  });

  test("on Windows the folder link names the laptop", async () => {
    const user = userEvent.setup();
    await renderSetup(installDaemon(), false);
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Other engines and copies" }));
    expect(within(step).getByRole("link", { name: "Basalt is already on this laptop? Add its folder." })).toBeInTheDocument();
  });

  test("the accept button of a release from a repository that is not accepted leads to the Engines tab", async () => {
    const user = userEvent.setup();
    const daemon = installDaemon();
    daemon.engineReleases.basalt = basaltReleases([
      releaseOf("0.9.3", { installable: false, verified: false, blocked: EngineReleaseBlockedNotAccepted }),
    ]);
    const { history } = await renderSetup(daemon);
    const step = stepOf("1. Install an engine");
    await user.click(await within(step).findByRole("button", { name: "Open Details and sources to accept the repository" }));
    expect(history[history.length - 1]).toBe("/models/engines");
  });
});

describe("the setup page: the other models", () => {
  test("while one pick downloads, no other pick can start a second download", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad(["catalog", "downloads"]);
    daemon.models = [];
    const catalog = basaltCatalog();
    const first = catalog.families[0]?.variants[0];
    if (first === undefined) {
      throw new Error("the fake catalog has no variant");
    }
    const family = catalog.families[0];
    if (family === undefined) {
      throw new Error("the fake catalog has no family");
    }
    // A pick is one per family, so the second variant is a second family.
    catalog.families.push({
      ...family,
      id: "heron-7b-q8-family",
      variants: [
        {
          ...first,
          id: "heron-7b-q8",
          quant: "Q8_0",
          download: first.download === null ? null : { ...first.download, choice: "gguf:heron-7b-Q8_0.gguf" },
        },
      ],
    });
    daemon.catalog = catalog;
    await renderSetup(daemon);
    await user.click(await screen.findByRole("button", { name: /^Download Heron 7B/ }));
    await waitFor(() => expect(daemon.hubDownloads).toHaveLength(1));
    await user.click(screen.getByRole("button", { name: "Other models (1)" }));
    expect(screen.getByRole("button", { name: /^Download Heron 7B Q8_0/ })).toBeDisabled();
  });
});

describe("the setup page: no line ends with an empty value", () => {
  /** The states of the page whose text the table scans. Invented values. */
  const states: [string, () => FakeDaemon][] = [
    ["a first run", () => realMachine(new FakeDaemon())],
    ["the demo", () => demoDaemon()],
    [
      "a set folder",
      () => {
        const daemon = realMachine(new FakeDaemon());
        daemon.engines = [basalt];
        daemon.modelFolders = { dir: "/models/main", extra_dirs: [] };
        return daemon;
      },
    ],
    [
      "a folder the daemon does not offer",
      () => {
        const daemon = realMachine(new FakeDaemon());
        daemon.engines = [basalt];
        daemon.folderService = "off";
        return daemon;
      },
    ],
    [
      "a loaded model with no name",
      () => {
        const daemon = readyToLoad();
        daemon.models = [{ ...fakeModel, engine: "fake" }];
        daemon.engines = [fakeEngine];
        daemon.instances = [fakeInstance({ state: "ready", model: "demo-chat", model_name: "", served_name: "demo-chat" })];
        return daemon;
      },
    ],
  ];

  test.each(states)("%s: no line of the page ends with a colon", async (_name, build) => {
    const { container } = await renderSetup(build());
    const lines = [...container.querySelectorAll("p, span, h2, li, button, label")];
    expect(lines.length).toBeGreaterThan(0);
    for (const line of lines) {
      expect(line.textContent?.trim() ?? "", line.outerHTML.slice(0, 80)).not.toMatch(/:\s*$/);
    }
  });
});

describe("the setup page: saved choices", () => {
  /** A machine with a loaded model that can reply, and a stream for the reply. Invented values. */
  function replyDaemon(stream: ChatStream): FakeDaemon {
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.instances = [fakeInstance({ state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" })];
    daemon.chatHandler = () => stream.response;
    return daemon;
  }

  test("a finished reply saves replied", async () => {
    const user = userEvent.setup();
    const stream = new ChatStream();
    const daemon = replyDaemon(stream);
    await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(daemon.chats).toHaveLength(1));
    stream.send(chatEvent(textChunk("Hello there.")));
    stream.send(chatEnd(3));
    expect(await screen.findByText("Demo Chat 1B replied.")).toBeInTheDocument();
    await waitFor(() => expect(daemon.setupState.replied).toBe(true));
    expect(daemon.setupSaves).toEqual([{ dismissed: false, finished: false, replied: true, skipped: [] }]);
  });

  test("a saved reply shows the reply step done on a new visit", async () => {
    const stream = new ChatStream();
    const daemon = replyDaemon(stream);
    daemon.setupState = { ...daemon.setupState, replied: true };
    await renderSetup(daemon);
    expect(stepOf("5. Get a first reply")).toHaveAttribute("data-state", "done");
    expect(stepOf("6. Connect a tool")).toHaveAttribute("data-state", "current");
  });

  test("a failed save says so and keeps the step", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    daemon.refuseSetupSave = { status: 500, code: "internal_error", message: "Spork could not save the setup state." };
    await renderSetup(daemon);
    await user.click(screen.getByRole("button", { name: "Skip this step" }));
    expect(await screen.findByText("Spork could not save this choice.")).toBeInTheDocument();
    expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "current");
    expect(daemon.setupState.skipped).toEqual([]);
  });

  test("a failed Finish stays on the page and says so", async () => {
    const user = userEvent.setup();
    const daemon = readyToLoad();
    daemon.models = [{ ...fakeModel, engine: "fake" }];
    daemon.engines = [fakeEngine];
    daemon.instances = [fakeInstance({ state: "ready", model: "demo-chat", model_name: "Demo Chat 1B", served_name: "demo-chat" })];
    const { history } = await renderSetup(daemon);
    await user.click(within(stepOf("5. Get a first reply")).getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("6. Connect a tool")).toHaveAttribute("data-state", "current"));
    daemon.refuseSetupSave = { status: 500, code: "internal_error", message: "Spork could not save the setup state." };
    await user.click(screen.getByRole("button", { name: "Finish" }));
    expect(await screen.findByText("Spork could not save this choice.")).toBeInTheDocument();
    expect(history[history.length - 1]).toBe("/setup");
  });

  test("a failed read of the saved choices says so, and the steps still work", async () => {
    const daemon = realMachine(new FakeDaemon());
    daemon.refuseSetupRead = { status: 500, code: "internal_error", message: "Spork could not read the setup state." };
    await renderSetup(daemon);
    expect(screen.getByText("Spork could not read the saved setup choices.")).toBeInTheDocument();
    expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "current");
  });

  test("nothing goes into the storage of the browser", async () => {
    const user = userEvent.setup();
    const daemon = realMachine(new FakeDaemon());
    await renderSetup(daemon);
    // The sign-in of the test writes its session first; the page must add nothing after it.
    const localKeys = Object.keys(window.localStorage);
    const sessionKeys = Object.keys(window.sessionStorage);
    await user.click(screen.getByRole("button", { name: "Skip this step" }));
    await waitFor(() => expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "skipped"));
    expect(Object.keys(window.localStorage)).toEqual(localKeys);
    expect(Object.keys(window.sessionStorage)).toEqual(sessionKeys);
  });
});

/** The fit list of the catalog: one entry for each model ID. Invented values. */
function catalogFitOf(...entries: FitListResponse["models"]): FitListResponse {
  return { models: entries, truncated: false, basis: FitBasisCurrent };
}

/** A machine with Basalt working, no model, the catalog, the downloads and the fit feature. */
function readyToDownload(list: FitListResponse | null): FakeDaemon {
  const daemon = readyToLoad(["catalog", "downloads", "fit"]);
  daemon.models = [];
  daemon.catalog = basaltCatalog();
  daemon.catalogFit = list;
  return daemon;
}

/** The words of a tight pick larger than the GPU memory, for a 16 GB GPU as the card is sold: it reports 16,303 MiB. */
const largerText =
  "This download is larger than the 16 GB of GPU memory. If the model loads, a part of it stays outside the GPU memory. Spork cannot tell before the load whether it fits.";

/** Two measurements of the first variant: a machine with shared memory listed first, and the 16 GB GPU second. Invented values. */
function twoMeasurements(daemon: FakeDaemon): void {
  const variant = daemon.catalog.families[0]?.variants[0];
  if (variant === undefined) {
    throw new Error("the catalog has no variant");
  }
  variant.measurements = [
    {
      device: "Shared box",
      engine: "basalt",
      engine_version: "0.10.0",
      memory_kind: "unified",
      provenance: { field_note: "", source: "Test bench notes" },
      speeds: [{ workload: "conversation", tokens_per_second: 124, tokens_per_second_high: 0 }],
    },
    {
      device: "A WSL2 machine with an RTX 5080",
      engine: "basalt",
      engine_version: "0.10.0",
      memory_kind: "discrete",
      provenance: { field_note: "FN-85", source: "" },
      speeds: [{ workload: "conversation", tokens_per_second: 239, tokens_per_second_high: 244 }],
    },
  ];
}

/** A tight primary pick of 32 GB, and a machine whose GPU has 16 GB with the given kind of memory. Invented values. */
function largerThanGpuDaemon(kind: string): FakeDaemon {
  const daemon = readyToDownload(catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelTight, unavailable: null }));
  const download = daemon.catalog.families[0]?.variants[0]?.download;
  if (download === undefined || download === null) {
    throw new Error("the catalog has no download");
  }
  download.size_bytes = 34_359_738_368;
  daemon.meta = { ...daemon.meta, features: [...daemon.meta.features, "machine"] };
  daemon.machine = {
    ...fakeMachine,
    memory_kind: kind,
    gpu: { index: 0, name: "Example GPU", driver_version: "600.01", memory_share_bytes: 17_094_934_528 },
  };
  return daemon;
}

describe("the setup page: the fit of a pick", () => {
  const primary = /^Download Heron 7B/;

  test.each<[string, FitListResponse["models"][number], string]>([
    ["fits", { model: "heron-7b-q4-k-m", label: FitLabelFits, unavailable: null }, "Fits. Spork expects this model to load on this machine."],
    [
      "streams from disk",
      { model: "heron-7b-q4-k-m", label: "streams_from_disk", unavailable: null },
      "Streams from disk. Part of the model is read from the disk, so replies are slower.",
    ],
    ["tight", { model: "heron-7b-q4-k-m", label: FitLabelTight, unavailable: null }, "Memory is close to the limit for this model, or Spork cannot check a value. The load may fail."],
    [
      "will not fit",
      { model: "heron-7b-q4-k-m", label: FitLabelWillNotFit, unavailable: null },
      "Spork expects this model to fail to load. You can still download it.",
    ],
  ])("the primary pick shows its %s line, and Download stays enabled", async (_name, entry, sentence) => {
    await renderSetup(readyToDownload(catalogFitOf(entry)));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText(sentence)).toBeInTheDocument();
    expect(within(model).getByRole("button", { name: primary })).toBeEnabled();
  });

  test("the words of a tight pick are Tight, in caution, before its line", async () => {
    await renderSetup(readyToDownload(catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelTight, unavailable: null })));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText("Tight")).toBeInTheDocument();
    expect(within(model).getByText("Memory is close to the limit for this model, or Spork cannot check a value. The load may fail.")).toBeInTheDocument();
  });

  test("a tight pick larger than the GPU memory says so, and not that it is close to the limit", async () => {
    const daemon = largerThanGpuDaemon("discrete");
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText(largerText)).toBeInTheDocument();
    expect(within(model).queryByText("Memory is close to the limit for this model, or Spork cannot check a value. The load may fail.")).not.toBeInTheDocument();
    expect(within(model).getByText("Tight")).toBeInTheDocument();
  });

  test.each(["unified", "unknown"])("a machine with %s memory keeps the words of a tight pick", async (kind) => {
    await renderSetup(largerThanGpuDaemon(kind));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText("Memory is close to the limit for this model, or Spork cannot check a value. The load may fail.")).toBeInTheDocument();
    expect(within(model).queryByText(largerText)).not.toBeInTheDocument();
  });

  test("a tight pick that reads the same as the GPU memory keeps the words of a tight pick", async () => {
    const daemon = largerThanGpuDaemon("discrete");
    const download = daemon.catalog.families[0]?.variants[0]?.download;
    if (download === undefined || download === null) {
      throw new Error("the catalog has no download");
    }
    // Invented: 16.04 GB is a little larger than the card, and reads "16 GB", as the 16 GB card does.
    download.size_bytes = Math.round(16.04 * 2 ** 30);
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText("Memory is close to the limit for this model, or Spork cannot check a value. The load may fail.")).toBeInTheDocument();
    expect(within(model).queryByText(/larger than the 16 GB/)).not.toBeInTheDocument();
  });

  test("a tight pick between the reported and the sold size keeps the words of a tight pick", async () => {
    const daemon = largerThanGpuDaemon("discrete");
    const download = daemon.catalog.families[0]?.variants[0]?.download;
    if (download === undefined || download === null) {
      throw new Error("the catalog has no download");
    }
    // Invented: the card reports 16,303 MiB and reads "16 GB". A pick of 15.94 GB reads "15.9 GB", smaller than the card as sold.
    download.size_bytes = Math.round(15.94 * 2 ** 30);
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText("Memory is close to the limit for this model, or Spork cannot check a value. The load may fail.")).toBeInTheDocument();
    expect(within(model).queryByText(/larger than the/)).not.toBeInTheDocument();
  });

  test("no measured speed shows until the machine read answers", async () => {
    const daemon = largerThanGpuDaemon("discrete");
    twoMeasurements(daemon);
    // Holds the machine read until the test releases it.
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const original = daemon.fetch;
    (daemon as { fetch: FakeDaemon["fetch"] }).fetch = async (input, init) => {
      if (new URL(input, "http://daemon.test").pathname === "/api/v1/machine") {
        await gate;
      }
      return original(input, init);
    };
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText("Reading the catalog")).toBeInTheDocument();
    expect(within(model).queryByText(/^Measured on/)).not.toBeInTheDocument();
    release();
    expect(await within(model).findByText(/^Measured on A WSL2 machine with an RTX 5080: 239 to 244 tokens\/s/)).toBeInTheDocument();
  });

  test("a daemon without the machine route shows the first measurement", async () => {
    const daemon = readyToDownload(null);
    twoMeasurements(daemon);
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText(/^Measured on Shared box: 124 tokens\/s\./)).toBeInTheDocument();
  });

  test.each<[string, string]>([
    ["discrete", "Measured on A WSL2 machine with an RTX 5080: 239 to 244 tokens/s."],
    ["unified", "Measured on Shared box: 124 tokens/s."],
    ["unknown", "Measured on Shared box: 124 tokens/s."],
  ])("a %s machine shows the measured speed of its kind of memory", async (kind, line) => {
    const daemon = largerThanGpuDaemon(kind);
    twoMeasurements(daemon);
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText(new RegExp(`^${line.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`))).toBeInTheDocument();
  });

  test("a pick that will not fit yields the primary place to a pick that fits", async () => {
    const user = userEvent.setup();
    const daemon = readyToDownload(
      catalogFitOf(
        { model: "heron-7b-q4-k-m", label: FitLabelWillNotFit, unavailable: null },
        { model: "heron-7b-q8", label: FitLabelFits, unavailable: null },
      ),
    );
    const catalog = daemon.catalog;
    const first = catalog.families[0]?.variants[0];
    const family = catalog.families[0];
    if (first === undefined || family === undefined) {
      throw new Error("the catalog has no variant");
    }
    catalog.families.push({
      ...family,
      id: "heron-7b-q8-family",
      variants: [{ ...first, id: "heron-7b-q8", quant: "Q8_0", download: first.download === null ? null : { ...first.download, choice: "gguf:heron-7b-Q8_0.gguf" } }],
    });
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Heron 7B Q8_0/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (1)" }));
    expect(within(model).getByText("Will not fit")).toBeInTheDocument();
    expect(within(model).getByRole("button", { name: /^Download Heron 7B Q4_K_M/ })).toBeEnabled();
  });

  test("one pick that will not fit shows Open Discover and Download, and Download starts the download", async () => {
    const user = userEvent.setup();
    const daemon = readyToDownload(catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelWillNotFit, unavailable: null }));
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: "Open Discover" })).toBeInTheDocument();
    await user.click(within(model).getByRole("button", { name: primary }));
    await waitFor(() => expect(daemon.hubDownloads).toHaveLength(1));
  });

  test("Open Discover leads to the Discover tab of the Models page", async () => {
    const user = userEvent.setup();
    const daemon = readyToDownload(catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelWillNotFit, unavailable: null }));
    const { history } = await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    await user.click(await within(model).findByRole("button", { name: "Open Discover" }));
    expect(history[history.length - 1]).toBe("/models/discover");
  });

  test.each<[string, FitListResponse["models"][number], string]>([
    ["a settling reading", { model: "heron-7b-q4-k-m", label: null, unavailable: "machine_settling" }, "Spork has no fresh memory reading yet, so it cannot say whether this model fits."],
    [
      "no idle reading",
      { model: "heron-7b-q4-k-m", label: null, unavailable: "no_idle_reading" },
      "Spork has no memory reading from before the running load. Unload the model to check another one.",
    ],
  ])("%s shows its sentence and no label", async (_name, entry, sentence) => {
    await renderSetup(readyToDownload(catalogFitOf(entry)));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText(sentence)).toBeInTheDocument();
    expect(model).not.toHaveTextContent(/Fits|Tight|Will not fit|Streams from disk/);
  });

  test.each<[string, FitListResponse | null, FitListResponse["models"][number] | null]>([
    ["the route is missing", null, null],
    ["an unknown label", null, { model: "heron-7b-q4-k-m", label: "mystery", unavailable: null }],
    ["no copy of the engine is kept", null, { model: "heron-7b-q4-k-m", label: null, unavailable: "engine_not_checked" }],
  ])("%s shows no fit words, no alert, and Download stays enabled", async (_name, list, entry) => {
    await renderSetup(readyToDownload(entry === null ? list : catalogFitOf(entry)));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: primary })).toBeEnabled();
    expect(model).not.toHaveTextContent(/Fits|Tight|Will not fit|Streams from disk|cannot say whether|no memory reading/);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test.each<[string, boolean]>([
    ["with the same active instances", false],
    ["after the active instances changed", true],
  ])("shows no fit line while no engine works, %s", async (_name, changed) => {
    const tight = "Memory is close to the limit for this model, or Spork cannot check a value. The load may fail.";
    const daemon = readyToDownload(catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelTight, unavailable: null }));
    daemon.setupState = { ...daemon.setupState, skipped: ["engine"] };
    await renderSetup(daemon);
    expect(await within(stepOf("3. Download a model")).findByText(tight)).toBeInTheDocument();

    daemon.engines = [{ ...basalt, state: "failed" }];
    await act(async () => {
      await current?.api.queries.invalidateQueries({ queryKey: ["engines"] });
    });
    if (changed) {
      daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
      act(() => {
        daemon.publish(TopicFleetInstance, daemon.instances[0]);
      });
      await waitFor(() => expect(stepOf("4. Load the model")).toHaveAttribute("data-state", "done"));
    }
    await waitFor(() => expect(stepOf("1. Install an engine")).toHaveAttribute("data-state", "skipped"));
    await waitFor(() => expect(within(stepOf("3. Download a model")).queryByText(tight)).not.toBeInTheDocument());
    const model = stepOf("3. Download a model");
    expect(model).not.toHaveTextContent(/Fits|Tight|Will not fit|Streams from disk|Checking whether/);
    expect(within(model).getByRole("button", { name: primary })).toBeEnabled();
  });

  test("reads the labels again after an update of an engine that works", async () => {
    const daemon = readyToDownload(catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelWillNotFit, unavailable: null }));
    await renderSetup(daemon);
    expect(
      await within(stepOf("3. Download a model")).findByText("Spork expects this model to fail to load. You can still download it."),
    ).toBeInTheDocument();

    daemon.engines = [{ ...basalt, version: "0.9.3" }];
    daemon.catalogFit = catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelFits, unavailable: null });
    act(() => daemon.publish(TopicEngineInstallFinished, {}));
    expect(
      await within(stepOf("3. Download a model")).findByText("Fits. Spork expects this model to load on this machine."),
    ).toBeInTheDocument();
    expect(daemon.catalogFitReads).toBe(2);
  });

  test("reads the labels again when an engine works again", async () => {
    const tight = "Memory is close to the limit for this model, or Spork cannot check a value. The load may fail.";
    const daemon = readyToDownload(catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelTight, unavailable: null }));
    daemon.setupState = { ...daemon.setupState, skipped: ["engine"] };
    await renderSetup(daemon);
    expect(await within(stepOf("3. Download a model")).findByText(tight)).toBeInTheDocument();

    daemon.engines = [{ ...basalt, state: "failed" }];
    await act(async () => {
      await current?.api.queries.invalidateQueries({ queryKey: ["engines"] });
    });
    await waitFor(() => expect(within(stepOf("3. Download a model")).queryByText(tight)).not.toBeInTheDocument());

    daemon.catalogFit = catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelWillNotFit, unavailable: null });
    daemon.engines = [basalt];
    await act(async () => {
      await current?.api.queries.invalidateQueries({ queryKey: ["engines"] });
    });
    expect(
      await within(stepOf("3. Download a model")).findByText("Spork expects this model to fail to load. You can still download it."),
    ).toBeInTheDocument();
    expect(daemon.catalogFitReads).toBe(2);
  });

  test("without the fit feature the page never reads the fit", async () => {
    const daemon = readyToLoad(["catalog", "downloads"]);
    daemon.models = [];
    daemon.catalog = basaltCatalog();
    daemon.catalogFit = catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelFits, unavailable: null });
    await renderSetup(daemon);
    expect(await within(stepOf("3. Download a model")).findByRole("button", { name: primary })).toBeEnabled();
    expect(daemon.catalogFitReads).toBe(0);
  });

  test("reads the labels again when a second load starts", async () => {
    const daemon = readyToDownload(catalogFitOf({ model: "heron-7b-q4-k-m", label: FitLabelFits, unavailable: null }));
    await renderSetup(daemon);
    expect(await within(stepOf("3. Download a model")).findByText("Fits. Spork expects this model to load on this machine.")).toBeInTheDocument();

    // A load starts, then ends, then a second load starts: each change reads the labels again.
    const steps: [string, FitListResponse["models"][number], string][] = [
      ["tight", { model: "heron-7b-q4-k-m", label: FitLabelTight, unavailable: null }, "Memory is close to the limit for this model, or Spork cannot check a value. The load may fail."],
      ["will not fit", { model: "heron-7b-q4-k-m", label: FitLabelWillNotFit, unavailable: null }, "Spork expects this model to fail to load. You can still download it."],
      ["fits", { model: "heron-7b-q4-k-m", label: FitLabelFits, unavailable: null }, "Fits. Spork expects this model to load on this machine."],
    ];
    const states: [string, string][] = [
      ["i-a", "ready"],
      ["i-a", "stopped"],
      ["i-b", "ready"],
    ];
    for (const [index, [, entry, sentence]] of steps.entries()) {
      daemon.catalogFit = catalogFitOf(entry);
      const [id, state] = states[index] ?? ["i-a", "stopped"];
      daemon.instances = [fakeInstance({ id, state: state as "ready" | "stopped" })];
      act(() => daemon.publish(TopicFleetInstance, daemon.instances[0]));
      expect(await within(stepOf("3. Download a model")).findByText(sentence)).toBeInTheDocument();
    }
    expect(daemon.catalogFitReads).toBe(4);
  });
});

/** Two families of Heron 7B: Q4_K_M first, then Q8_0 in a second family. Invented values. */
function twoFamilyCatalog(): Catalog {
  const catalog = basaltCatalog();
  const family = catalog.families[0];
  const variant = family?.variants[0];
  if (family === undefined || variant === undefined) {
    throw new Error("the fake catalog has no variant");
  }
  catalog.families.push({
    ...family,
    id: "heron-7b-q8-family",
    variants: [{ ...variant, id: "heron-7b-q8", quant: "Q8_0", download: variant.download === null ? null : { ...variant.download, choice: "gguf:heron-7b-Q8_0.gguf" } }],
  });
  return catalog;
}

describe("the setup page: the held primary pick", () => {
  test("a press on Download under Other models keeps the primary pick first and the row in Other models", async () => {
    const user = userEvent.setup();
    const daemon = readyToDownload(
      catalogFitOf(
        { model: "heron-7b-q4-k-m", label: FitLabelWillNotFit, unavailable: null },
        { model: "heron-7b-q8", label: FitLabelFits, unavailable: null },
      ),
    );
    daemon.catalog = twoFamilyCatalog();
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Heron 7B Q8_0/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (1)" }));
    await user.click(within(model).getByRole("button", { name: /^Download Heron 7B Q4_K_M/ }));
    await waitFor(() => expect(daemon.hubDownloads).toHaveLength(1));
    // The first pick keeps its place, and the row that downloads stays in Other models.
    expect(within(model).getByText(/^Heron 7B Q8_0/, { selector: "p" })).toBeInTheDocument();
    // No second download starts while one runs, so the primary button waits disabled.
    expect(within(model).getByRole("button", { name: /^Download Heron 7B Q8_0/ })).toBeDisabled();
    expect(within(model).getByText(/^Heron 7B Q4_K_M/, { selector: "span" }).closest("li")).not.toBeNull();
  });

  test("a page opened while a download runs keeps that pick first when the labels arrive", async () => {
    const daemon = readyToDownload(null);
    daemon.catalog = twoFamilyCatalog();
    daemon.hubDownloads = [
      fakeDownload({
        repo: fakeHubRepo.id,
        commit: fakeHubRepo.commit,
        choice: "gguf:heron-7b-Q8_0.gguf",
        state: "queued",
      }),
    ];
    const first = await renderSetup(daemon);
    expect(await within(stepOf("3. Download a model")).findByText(/^Heron 7B Q8_0/, { selector: "p" })).toBeInTheDocument();
    first.unmount();
    current?.api.stop();
    // The labels arrive on a new page: the first pick would win by label, but the running download holds its place.
    daemon.catalogFit = catalogFitOf(
      { model: "heron-7b-q4-k-m", label: FitLabelFits, unavailable: null },
      { model: "heron-7b-q8", label: FitLabelWillNotFit, unavailable: null },
    );
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText(/^Heron 7B Q8_0/, { selector: "p" })).toBeInTheDocument();
    expect(within(model).getByRole("button", { name: "Other models (1)" })).toBeInTheDocument();
  });

  test("a pick with no room on the models disk shows no fit label under Other models", async () => {
    const user = userEvent.setup();
    const daemon = readyToDownload(
      catalogFitOf(
        { model: "heron-7b-q4-k-m", label: FitLabelFits, unavailable: null },
        { model: "heron-7b-q8", label: FitLabelFits, unavailable: null },
      ),
    );
    const catalog = twoFamilyCatalog();
    const second = catalog.families[1]?.variants[0];
    if (second === undefined || second.download === null) {
      throw new Error("the second family has no download");
    }
    second.download = { ...second.download, size_bytes: 1_000_000_000_000_000 };
    daemon.catalog = catalog;
    // The free space of the models disk is read only with the machine feature.
    daemon.meta = { ...daemon.meta, features: [...daemon.meta.features, "machine"] };
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Heron 7B Q4_K_M/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (1)" }));
    const row = within(model).getByText(/^Heron 7B Q8_0/, { selector: "span" }).closest("li");
    expect(row).not.toBeNull();
    expect(row).toHaveTextContent("Needs");
    expect(row).not.toHaveTextContent("Fits");
  });

  test("the first pick stays while the labels are read again, then follows the new labels", async () => {
    const daemon = readyToDownload(
      catalogFitOf(
        { model: "heron-7b-q4-k-m", label: FitLabelWillNotFit, unavailable: null },
        { model: "heron-7b-q8", label: FitLabelFits, unavailable: null },
      ),
    );
    daemon.catalog = twoFamilyCatalog();
    // Holds the list of labels once the test asks, and counts the requests that it holds.
    const original = daemon.fetch;
    let hold: Promise<void> | null = null;
    let release: () => void = () => undefined;
    let held = 0;
    (daemon as { fetch: FakeDaemon["fetch"] }).fetch = async (input, init) => {
      const path = new URL(input, "http://daemon.test").pathname;
      if (hold !== null && path === "/api/v1/catalog/fit") {
        held += 1;
        await hold;
      }
      return original(input, init);
    };
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText(/^Heron 7B Q8_0/, { selector: "p" })).toBeInTheDocument();

    // The labels change, and the list is read again while it is held.
    hold = new Promise<void>((resolve) => {
      release = resolve;
    });
    daemon.catalogFit = catalogFitOf(
      { model: "heron-7b-q4-k-m", label: FitLabelFits, unavailable: null },
      { model: "heron-7b-q8", label: FitLabelWillNotFit, unavailable: null },
    );
    daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
    act(() => daemon.publish(TopicFleetInstance, daemon.instances[0]));
    await waitFor(() => expect(held).toBeGreaterThan(0));

    // The first pick and its fit line stay: nothing moves while the labels are read.
    expect(within(model).getByText(/^Heron 7B Q8_0/, { selector: "p" })).toBeInTheDocument();
    expect(within(model).getByRole("button", { name: /^Download Heron 7B Q8_0/ })).toBeInTheDocument();

    // The list comes back: the first pick follows the new labels.
    release();
    hold = null;
    expect(await within(model).findByText(/^Heron 7B Q4_K_M/, { selector: "p" })).toBeInTheDocument();
  });
});

/**
 * Four picks in the catalog order, on a 16 GB GPU of the given kind of memory:
 * a pick that fits, a pick that will not fit, a pick that reads from the disk,
 * and a pick with a known failure that also reads from the disk. The fit list
 * is the same on every kind. The older daemon sends no reason and no known
 * failure. Invented names and sizes.
 */
function picksDaemon(kind: string, older = false): FakeDaemon {
  const daemon = largerThanGpuDaemon(kind);
  const base = daemon.catalog.families[0];
  const first = base?.variants[0];
  const download = first?.download ?? null;
  if (base === undefined || first === undefined || download === null) {
    throw new Error("the catalog has no variant with a download");
  }
  const pick = (id: string, name: string, failure: boolean): CatalogFamily => {
    const variant: CatalogVariant = {
      ...first,
      id,
      quant: "",
      download: { ...download, repo: `example/${id}`, choice: `gguf:${id}.gguf`, size_bytes: 2_000_000_000 },
      ...(failure && !older
        ? {
            known_failures: [
              {
                code: CatalogFailureLongPrompt,
                engine_version: "0.10.0",
                memory_kind: MachineMemoryDiscrete,
                provenance: { field_note: "", source: "Test bench notes" },
              },
            ],
          }
        : {}),
    };
    return { ...base, id, name, variants: [variant] };
  };
  const reason = older ? {} : { reason: FitReasonWeightsExceedMemory };
  daemon.catalog = { ...daemon.catalog, families: [pick("alder", "Alder 3B", false), pick("birch", "Birch 14B", false), pick("cedar", "Cedar 8B", false), pick("dune", "Dune 30B", true)] };
  daemon.catalogFit = catalogFitOf(
    { model: "alder", label: FitLabelFits, unavailable: null },
    { model: "birch", label: FitLabelWillNotFit, unavailable: null },
    { model: "cedar", label: FitLabelTight, unavailable: null, ...reason },
    { model: "dune", label: FitLabelTight, unavailable: null, ...reason },
  );
  return daemon;
}

/** The names of the rows of Other models, in the order they show: the family and the size, without the format. */
function rowNames(model: HTMLElement): string[] {
  return within(model)
    .getAllByRole("listitem")
    .map((row) => /^\S+ \S+/.exec(row.querySelector("span")?.textContent ?? "")?.[0] ?? "");
}

describe("the setup page: the order and the marks of the picks", () => {
  const slow = "Slow: reads from the disk";
  const longPrompt = "Fails on long prompts";

  test("on a GPU with memory of its own the picks that run well come first, then the marks, then will not fit", async () => {
    const user = userEvent.setup();
    await renderSetup(picksDaemon("discrete"));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Alder 3B/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (3)" }));
    expect(rowNames(model)).toEqual(["Cedar 8B", "Dune 30B", "Birch 14B"]);
  });

  test("each mark shows once, the failure wins over the disk, and the words are the owner's", async () => {
    const user = userEvent.setup();
    await renderSetup(picksDaemon("discrete"));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Alder 3B/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (3)" }));
    expect(within(model).getAllByText(slow)).toHaveLength(1);
    expect(within(model).getAllByText(longPrompt)).toHaveLength(1);
    const rows = within(model).getAllByRole("listitem");
    expect(rows[0]).toHaveTextContent(slow);
    expect(rows[0]).not.toHaveTextContent(longPrompt);
    expect(rows[1]).toHaveTextContent(longPrompt);
    expect(rows[1]).not.toHaveTextContent(slow);
  });

  test("a pick that will not fit shows its label and no mark, and every download stays enabled", async () => {
    const user = userEvent.setup();
    await renderSetup(picksDaemon("discrete"));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Alder 3B/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (3)" }));
    const refused = within(model).getAllByRole("listitem")[2];
    expect(refused).toHaveTextContent("Will not fit");
    expect(refused).not.toHaveTextContent(slow);
    expect(refused).not.toHaveTextContent(longPrompt);
    for (const name of [/^Download Alder 3B/, /^Download Birch 14B/, /^Download Cedar 8B/, /^Download Dune 30B/]) {
      expect(within(model).getByRole("button", { name })).toBeEnabled();
    }
  });

  test("a pick that reads from the disk is the primary pick when it is the only one", async () => {
    const daemon = picksDaemon("discrete");
    daemon.catalog = { ...daemon.catalog, families: daemon.catalog.families.slice(2, 3) };
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText("Tight")).toBeInTheDocument();
    expect(within(model).getAllByText(slow)).toHaveLength(1);
    expect(within(model).getByRole("button", { name: /^Download Cedar 8B/ })).toBeEnabled();
  });

  test.each(["unified", "unknown"])("a machine with %s memory keeps the catalog order and shows no mark", async (kind) => {
    const user = userEvent.setup();
    await renderSetup(picksDaemon(kind));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Alder 3B/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (3)" }));
    expect(rowNames(model)).toEqual(["Birch 14B", "Cedar 8B", "Dune 30B"]);
    expect(within(model).queryByText(slow)).not.toBeInTheDocument();
    expect(within(model).queryByText(longPrompt)).not.toBeInTheDocument();
  });

  test("an older daemon with no reason and no known failure shows no mark, and will not fit still comes last", async () => {
    const user = userEvent.setup();
    await renderSetup(picksDaemon("discrete", true));
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Alder 3B/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (3)" }));
    expect(rowNames(model)).toEqual(["Cedar 8B", "Dune 30B", "Birch 14B"]);
    expect(within(model).queryByText(slow)).not.toBeInTheDocument();
    expect(within(model).queryByText(longPrompt)).not.toBeInTheDocument();
  });
});

describe("the setup page: the rows of the other models keep their places", () => {
  const slow = "Slow: reads from the disk";
  const longPrompt = "Fails on long prompts";

  test("on a GPU with memory of its own the rows wait for the fit answer, then show in the sorted order", async () => {
    const user = userEvent.setup();
    const daemon = picksDaemon("discrete");
    // Holds the fit answer until the test releases it.
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const original = daemon.fetch;
    (daemon as { fetch: FakeDaemon["fetch"] }).fetch = async (input, init) => {
      if (new URL(input, "http://daemon.test").pathname === "/api/v1/catalog/fit") {
        await gate;
      }
      return original(input, init);
    };
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText("Reading the catalog")).toBeInTheDocument();
    expect(within(model).queryByRole("button", { name: "Other models (3)" })).not.toBeInTheDocument();
    release();
    await user.click(await within(model).findByRole("button", { name: "Other models (3)" }));
    expect(rowNames(model)).toEqual(["Cedar 8B", "Dune 30B", "Birch 14B"]);
  });

  test("a later answer with labels changes the marks, and the rows keep the places of the first answer", async () => {
    const user = userEvent.setup();
    const daemon = picksDaemon("discrete");
    const labelled = picksDaemon("discrete").catalogFit;
    // The first answer has no labels, so the order is the catalog order without marks.
    daemon.catalogFit = catalogFitOf(
      { model: "alder", label: null, unavailable: "engine_not_checked" },
      { model: "birch", label: null, unavailable: "engine_not_checked" },
      { model: "cedar", label: null, unavailable: "engine_not_checked" },
      { model: "dune", label: null, unavailable: "engine_not_checked" },
    );
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    await user.click(await within(model).findByRole("button", { name: "Other models (3)" }));
    expect(rowNames(model)).toEqual(["Birch 14B", "Cedar 8B", "Dune 30B"]);
    expect(within(model).queryByText(slow)).not.toBeInTheDocument();

    // A new load reads the labels again. The answer now has labels and marks.
    daemon.catalogFit = labelled;
    daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
    act(() => daemon.publish(TopicFleetInstance, daemon.instances[0]));
    expect(await within(model).findByText(slow)).toBeInTheDocument();
    expect(within(model).getByText(longPrompt)).toBeInTheDocument();
    expect(within(model).getByText("Will not fit")).toBeInTheDocument();
    expect(rowNames(model)).toEqual(["Birch 14B", "Cedar 8B", "Dune 30B"]);
  });
});

/** Holds the answers of one path until the returned function releases them. */
function holdPath(daemon: FakeDaemon, path: string): () => void {
  let release: () => void = () => undefined;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const original = daemon.fetch;
  (daemon as { fetch: FakeDaemon["fetch"] }).fetch = async (input, init) => {
    if (new URL(input, "http://daemon.test").pathname === path) {
      await gate;
    }
    return original(input, init);
  };
  return () => release();
}

describe("the setup page: the picks wait until their order is settled", () => {
  const slow = "Slow: reads from the disk";
  const longPrompt = "Fails on long prompts";
  const reading = "Reading the catalog";

  test("on a GPU of its own the picks wait for the machine read, then show sorted with the first pick first", async () => {
    const user = userEvent.setup();
    const daemon = picksDaemon("discrete");
    const release = holdPath(daemon, "/api/v1/machine");
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText(reading)).toBeInTheDocument();
    expect(within(model).queryByRole("button", { name: /^Download/ })).not.toBeInTheDocument();
    expect(within(model).queryByRole("button", { name: "Other models (3)" })).not.toBeInTheDocument();
    release();
    expect(await within(model).findByRole("button", { name: /^Download Alder 3B/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (3)" }));
    expect(rowNames(model)).toEqual(["Cedar 8B", "Dune 30B", "Birch 14B"]);
    expect(within(model).getByText(slow)).toBeInTheDocument();
    expect(within(model).getByText(longPrompt)).toBeInTheDocument();
  });

  test("on a GPU of its own the picks wait for the fit answer, then show sorted with the first pick first", async () => {
    const user = userEvent.setup();
    const daemon = picksDaemon("discrete");
    const release = holdPath(daemon, "/api/v1/catalog/fit");
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByText(reading)).toBeInTheDocument();
    expect(within(model).queryByRole("button", { name: /^Download/ })).not.toBeInTheDocument();
    expect(within(model).queryByRole("button", { name: "Other models (3)" })).not.toBeInTheDocument();
    release();
    expect(await within(model).findByRole("button", { name: /^Download Alder 3B/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (3)" }));
    expect(rowNames(model)).toEqual(["Cedar 8B", "Dune 30B", "Birch 14B"]);
  });

  test("a machine read that fails settles the picks, in catalog order, with no mark", async () => {
    const user = userEvent.setup();
    const daemon = picksDaemon("discrete");
    const original = daemon.fetch;
    (daemon as { fetch: FakeDaemon["fetch"] }).fetch = async (input, init) =>
      new URL(input, "http://daemon.test").pathname === "/api/v1/machine"
        ? new Response(JSON.stringify({ error: { code: "internal", message: "The machine read failed." } }), {
            status: 500,
            headers: { "Content-Type": "application/json" },
          })
        : original(input, init);
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Alder 3B/ })).toBeEnabled();
    await user.click(within(model).getByRole("button", { name: "Other models (3)" }));
    expect(rowNames(model)).toEqual(["Birch 14B", "Cedar 8B", "Dune 30B"]);
    expect(within(model).queryByText(slow)).not.toBeInTheDocument();
    expect(within(model).queryByText(longPrompt)).not.toBeInTheDocument();
  });

  test("a daemon without the machine route shows the picks without a wait, while the fit answer is held", async () => {
    const daemon = picksDaemon("discrete");
    daemon.meta = { ...daemon.meta, features: daemon.meta.features.filter((feature) => feature !== "machine") };
    holdPath(daemon, "/api/v1/catalog/fit");
    await renderSetup(daemon);
    const model = stepOf("3. Download a model");
    expect(await within(model).findByRole("button", { name: /^Download Alder 3B/ })).toBeEnabled();
    expect(within(model).queryByText(reading)).not.toBeInTheDocument();
  });
});
