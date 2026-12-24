import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../../api/provider";
import { SESSION_KEY } from "../../../api/session";
import {
  PrepJobDone,
  PrepJobFailed,
  PrepJobRunning,
  type PrepBlocker,
  type PrepJob,
  type PrepOverview,
  type PrepPlan,
  type PrepRequest,
} from "../../../api/types.gen";
import { PrefsProvider } from "../../../app/prefs";
import { testApi, type TestApi } from "../../../test/api";
import { FakeDaemon } from "../../../test/fakeDaemon";
import { settleUntil } from "../../../test/sessionEnv";
import { PrepSection } from "./PrepSection";

const GB = 1_073_741_824;

/** A job of the fake daemon. Invented values. */
function job(overrides: Partial<PrepJob> = {}): PrepJob {
  return {
    id: "p-0a1b2c3d4e5f",
    model_id: "gguf-tern-9b-0a1b2c3d",
    source_title: "Tern 9B",
    recipe_id: "gguf-deepseek41",
    engine_version: "0.10.0",
    output_name: "tern-9b-basalt",
    output_path: "/models/main/tern-9b-basalt.basalt",
    state: PrepJobRunning,
    phase: "convert",
    done_bytes: 30 * GB,
    total_bytes: 100 * GB,
    section: "",
    log_tail: [],
    warnings: [],
    code: "",
    message: "",
    detail: "",
    pack_bytes: 0,
    started_at: "2026-12-20T10:00:00Z",
    ended_at: null,
    ...overrides,
  };
}

/** The overview of the fake daemon: two GGUF models with recipes, and a checkpoint without one. Invented values. */
function overview(overrides: Partial<PrepOverview> = {}): PrepOverview {
  return {
    engine: { version: "0.10.0", converter: "ready" },
    recipes: [
      { id: "gguf-deepseek41", source: "gguf", architectures: ["deepseek"], engine_versions: ["0.10.0"], measured: false, field_notes: [] },
      { id: "gguf-glm5next", source: "gguf", architectures: ["glm"], engine_versions: ["0.10.0"], measured: false, field_notes: [] },
      { id: "checkpoint-qwen4moe", source: "checkpoint", architectures: ["qwen4"], engine_versions: ["0.10.0"], measured: false, field_notes: [] },
    ],
    sources: [
      {
        model_id: "gguf-tern-9b-0a1b2c3d",
        title: "Tern 9B",
        source: "gguf",
        size_bytes: 5 * GB,
        architecture: "deepseek",
        recipes: ["gguf-deepseek41", "gguf-glm5next"],
      },
      {
        model_id: "gguf-wren-4b-1a2b3c4d",
        title: "Wren 4B",
        source: "gguf",
        size_bytes: 3 * GB,
        architecture: "glm",
        recipes: ["gguf-glm5next"],
      },
      { model_id: "checkpoint-fen-7b", title: "Fen 7B", source: "checkpoint", size_bytes: 14 * GB, architecture: "qwen4", recipes: [] },
    ],
    jobs: [],
    ...overrides,
  };
}

/** The plan of the fake daemon for a choice. Invented values. */
function plan(request: PrepRequest, blockers: PrepBlocker[] = []): PrepPlan {
  return {
    model_id: request.model_id,
    recipe_id: request.recipe_id,
    engine_version: "0.10.0",
    output_name: "tern-9b-basalt",
    output_path: "/models/main/tern-9b-basalt.basalt",
    source_bytes: 5 * GB,
    estimate_bytes: 4 * GB,
    need_free_bytes: 8 * GB,
    free_bytes: 200 * GB,
    need_ram_bytes: 12 * GB,
    available_ram_bytes: 20 * GB,
    estimate_seconds: null,
    loaded_models: 0,
    command: ["python", "tools/convert/convert.py", "--out", "/models/main/tern-9b-basalt.basalt"],
    notices: ["unmeasured_recipe"],
    blockers,
  };
}

/**
 * The prep routes of the fake daemon. Every other route goes to the fake
 * daemon of the tests. It records each call in order.
 */
class PrepFake {
  overview: PrepOverview = overview();
  /** Set to answer the overview route as a daemon without the prep service. */
  missing = false;
  /** Set to answer the overview route with this error. */
  overviewError: { status: number; code: string; message: string } | null = null;
  /** The blockers that the plan route answers. */
  blockers: PrepBlocker[] = [];
  /** Fields that the plan route changes in the plan it answers. */
  planPatch: Partial<PrepPlan> = {};
  /** Set to refuse the start with this error. */
  refuseStart: { status: number; code: string; detail?: Record<string, unknown> } | null = null;
  /** Set to hold every start and cancel until the promise resolves. */
  gate: Promise<void> | null = null;
  readonly plans: PrepRequest[] = [];
  readonly starts: PrepRequest[] = [];
  readonly cancels: string[] = [];

  wrap(next: (input: string, init: RequestInit) => Promise<Response>) {
    return async (input: string, init: RequestInit): Promise<Response> => {
      const url = new URL(input, "http://workbench.invalid");
      if (!url.pathname.startsWith("/api/v1/prep")) {
        return next(input, init);
      }
      const route = `${init.method ?? "GET"} ${url.pathname}`;
      const body = typeof init.body === "string" ? (JSON.parse(init.body) as PrepRequest) : null;
      if (route === "GET /api/v1/prep") {
        if (this.missing) {
          return error(503, "not_available", "Prep is not available.", {});
        }
        if (this.overviewError !== null) {
          return error(this.overviewError.status, this.overviewError.code, this.overviewError.message, {});
        }
        return json(200, this.overview);
      }
      if (route === "POST /api/v1/prep/plan" && body !== null) {
        this.plans.push(body);
        return json(200, { ...plan(body, this.blockers), ...this.planPatch });
      }
      if (route === "POST /api/v1/prep/jobs" && body !== null) {
        if (this.gate !== null) {
          await this.gate;
        }
        this.starts.push(body);
        if (this.refuseStart !== null) {
          return error(this.refuseStart.status, this.refuseStart.code, "Refused.", this.refuseStart.detail ?? {});
        }
        return json(202, job({ id: "p-new", state: PrepJobRunning, phase: "preflight", done_bytes: 0, total_bytes: 0 }));
      }
      const cancel = /^\/api\/v1\/prep\/jobs\/([^/]+)\/cancel$/.exec(url.pathname);
      if (route.startsWith("POST ") && cancel !== null) {
        if (this.gate !== null) {
          await this.gate;
        }
        const id = decodeURIComponent(cancel[1] ?? "");
        this.cancels.push(id);
        return json(200, job({ id, state: "cancelled", ended_at: "2026-12-20T10:05:00Z" }));
      }
      return error(404, "not_found", "The admin API has no such route.", {});
    };
  }
}

function json(status: number, value: unknown): Response {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}

function error(status: number, code: string, message: string, detail: Record<string, unknown>): Response {
  return json(status, { error: { code, message, detail } });
}

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  window.localStorage.clear();
});

/** Renders the Prep section for a signed-in API that talks to the prep fake. */
async function renderPrep(prep: PrepFake, daemon = new FakeDaemon()) {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const made = testApi(daemon, { fetch: prep.wrap(daemon.fetch) });
  current = made;
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  const { hook } = memoryLocation({ path: "/models" });
  const view = render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={made.api}>
          <PrepSection />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return { ...view, daemon, api: made.api };
}

/** The role of the element that holds a text: a live notice has role status or alert. */
function roleOf(text: string): string | null {
  return screen.getByText(text).closest('[role="status"], [role="alert"]')?.getAttribute("role") ?? null;
}

const DRAFTER = /A pack converted on this machine has no tuned drafter/;
const LONG = /A conversion can take hours/;

describe("PrepSection", () => {
  test("says that there is nothing to convert when no source has a recipe", async () => {
    const prep = new PrepFake();
    prep.overview = overview({ sources: overview().sources.slice(2) });
    await renderPrep(prep);
    expect(await screen.findByText("No model to convert")).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Model" })).not.toBeInTheDocument();
  });

  test("lists the sources that have a recipe, and the recipes of the chosen one", async () => {
    await renderPrep(new PrepFake());
    const model = await screen.findByRole("combobox", { name: "Model" });
    expect(within(model).getByRole("option", { name: "Tern 9B" })).toBeInTheDocument();
    expect(within(model).queryByRole("option", { name: "Fen 7B" })).not.toBeInTheDocument();
    const recipe = screen.getByRole("combobox", { name: "Recipe" });
    expect(within(recipe).getByRole("option", { name: "DeepSeek V4.1 GGUF to a Basalt pack (not tested on an RTX Spark)" })).toBeInTheDocument();
  });

  test("checks a choice with the plan route, and always shows the notices of a plan", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    await waitFor(() => expect(prep.plans).toEqual([{ model_id: "gguf-tern-9b-0a1b2c3d", recipe_id: "gguf-deepseek41" }]));
    expect(await screen.findByText(DRAFTER)).toBeInTheDocument();
    expect(screen.getByText(LONG)).toBeInTheDocument();
    expect(screen.getByText("This recipe has not been tested on an RTX Spark yet.")).toBeInTheDocument();
    expect(screen.getByText("The source model files do not change.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Start prep" })).toBeEnabled();
  });

  test("on Linux the need of the RAM is not known, and the start stays enabled", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    prep.planPatch = { need_ram_bytes: 0, notices: ["ram_floor_unmeasured"] };
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    expect(
      await screen.findByText(
        "Little memory is free. Spork has not measured how much a conversion needs on Linux, so it can run out of memory.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("Free memory needed").closest("div")).toHaveTextContent("Not known");
    expect(screen.getByRole("button", { name: "Start prep" })).toBeEnabled();
  });

  test("a blocker disables the start and shows its text", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    prep.blockers = [{ code: "prep_model_loaded", detail: { instances: 1 } }];
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    expect(await screen.findByText("A model is loaded. Unload it on the Models page first.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Start prep" })).toBeDisabled();
  });

  test("shows a blocker code that this workbench does not know as the general text", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    prep.blockers = [{ code: "prep_from_a_newer_daemon", detail: {} }];
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    expect(await screen.findByText("Spork cannot start prep now. The daemon log has the cause.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Start prep" })).toBeDisabled();
  });

  test("changing the model after a check disables the start until a new check", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    expect(await screen.findByRole("button", { name: "Start prep" })).toBeEnabled();
    await user.selectOptions(screen.getByRole("combobox", { name: "Model" }), "gguf-wren-4b-1a2b3c4d");
    expect(screen.queryByRole("button", { name: "Start prep" })).not.toBeInTheDocument();
    expect(screen.queryByText(DRAFTER)).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Check" }));
    expect(await screen.findByRole("button", { name: "Start prep" })).toBeEnabled();
  });

  test("changing the recipe after a check disables the start", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    expect(await screen.findByRole("button", { name: "Start prep" })).toBeEnabled();
    await user.selectOptions(screen.getByRole("combobox", { name: "Recipe" }), "gguf-glm5next");
    expect(screen.queryByRole("button", { name: "Start prep" })).not.toBeInTheDocument();
  });

  test("a refetch that removes the checked model disables the start, and no start can be sent", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    const { daemon } = await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    expect(await screen.findByRole("button", { name: "Start prep" })).toBeEnabled();

    prep.overview = overview({ sources: overview().sources.slice(1) });
    daemon.publish("prep.job.finished", job({ state: "cancelled", ended_at: "2026-12-20T10:05:00Z" }));

    expect(await screen.findByText("The choice changed. Check again before you start.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Start prep" })).not.toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Model" })).toHaveValue("gguf-wren-4b-1a2b3c4d");
    expect(prep.starts).toEqual([]);
  });

  test("starts a job only after the confirm dialog, and Back sends nothing", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    await user.click(await screen.findByRole("button", { name: "Start prep" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Start prep?" });
    expect(prep.starts).toEqual([]);
    await user.click(within(dialog).getByRole("button", { name: "Back" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog", { name: "Start prep?" })).not.toBeInTheDocument());
    expect(prep.starts).toEqual([]);

    await user.click(screen.getByRole("button", { name: "Start prep" }));
    const again = await screen.findByRole("alertdialog", { name: "Start prep?" });
    await user.click(within(again).getByRole("button", { name: "Start prep" }));
    await waitFor(() => expect(prep.starts).toEqual([{ model_id: "gguf-tern-9b-0a1b2c3d", recipe_id: "gguf-deepseek41" }]));
  });

  test("the confirm dialog also shows the power notice", async () => {
    const user = userEvent.setup();
    await renderPrep(new PrepFake());
    await user.click(await screen.findByRole("button", { name: "Check" }));
    await user.click(await screen.findByRole("button", { name: "Start prep" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Start prep?" });
    expect(within(dialog).getByText("Keep the laptop plugged in and awake until the conversion ends. Spork does not keep Windows awake.")).toBeInTheDocument();
  });

  test("a double click on the start in the dialog sends one request, and Esc does not close the dialog while it runs", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    let release: () => void = () => {};
    prep.gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    await user.click(await screen.findByRole("button", { name: "Start prep" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Start prep?" });
    const startButton = within(dialog).getByRole("button", { name: "Start prep" });
    await user.dblClick(startButton);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("alertdialog", { name: "Start prep?" })).toBeInTheDocument();
    release();
    await waitFor(() => expect(prep.starts).toHaveLength(1));
    await waitFor(() => expect(screen.queryByRole("alertdialog", { name: "Start prep?" })).not.toBeInTheDocument());
    expect(prep.starts).toHaveLength(1);
  });

  test("a double click on the cancel in the dialog sends one request", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    let release: () => void = () => {};
    prep.gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    prep.overview = overview({ jobs: [job()] });
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Cancel the prep of Tern 9B" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel prep?" });
    await user.dblClick(within(dialog).getByRole("button", { name: "Cancel prep" }));
    await user.keyboard("{Escape}");
    expect(screen.getByRole("alertdialog", { name: "Cancel prep?" })).toBeInTheDocument();
    release();
    await waitFor(() => expect(prep.cancels).toHaveLength(1));
    expect(prep.cancels).toEqual(["p-0a1b2c3d4e5f"]);
  });

  test("shows the reason when the daemon refuses the start", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    prep.refuseStart = {
      status: 409,
      code: "prep_ram_low",
      detail: { available_bytes: 2 * GB, need_bytes: 9 * GB },
    };
    await renderPrep(prep);
    await user.click(await screen.findByRole("button", { name: "Check" }));
    await user.click(await screen.findByRole("button", { name: "Start prep" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Start prep?" });
    await user.click(within(dialog).getByRole("button", { name: "Start prep" }));
    expect(await within(dialog).findByText("Prep did not start")).toBeInTheDocument();
    expect(within(dialog).getByText(/Windows has 2\sGB of free memory\. Prep needs 9\sGB\./)).toBeInTheDocument();
  });

  test("shows a running job with its phase, its progress and Cancel, and cancels after the dialog", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    prep.overview = overview({ jobs: [job({ section: "stage 3 of 4" })] });
    await renderPrep(prep);
    expect(await screen.findByText("Converting Tern 9B")).toBeInTheDocument();
    const phases = screen.getByRole("list", { name: "Phases of the prep" });
    expect(within(phases).getByText("Convert")).toHaveAttribute("aria-current", "step");
    expect(screen.getByRole("status")).toHaveTextContent("Now: Convert");
    expect(screen.getByRole("meter")).toBeInTheDocument();
    expect(screen.getByText("Section: stage 3 of 4")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Cancel the prep of Tern 9B" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Cancel prep?" });
    expect(prep.cancels).toEqual([]);
    await user.click(within(dialog).getByRole("button", { name: "Cancel prep" }));
    await waitFor(() => expect(prep.cancels).toEqual(["p-0a1b2c3d4e5f"]));
  });

  test("announces a change of phase from a job event", async () => {
    const prep = new PrepFake();
    prep.overview = overview({ jobs: [job()] });
    const { daemon } = await renderPrep(prep);
    expect(await screen.findByRole("status")).toHaveTextContent("Now: Convert");
    daemon.publish("prep.job", job({ phase: "verify", section: "stage 4 of 4", done_bytes: 60 * GB }));
    expect(await screen.findByText("Section: stage 4 of 4")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Now: Check the section hashes");
  });

  test("announces a job that ends while the page is open", async () => {
    const prep = new PrepFake();
    prep.overview = overview({ jobs: [job()] });
    const { daemon } = await renderPrep(prep);
    expect(await screen.findByText("Converting Tern 9B")).toBeInTheDocument();
    const endedAt = new Date(Date.now() + 60_000).toISOString();
    const done = job({ state: PrepJobDone, phase: "", pack_bytes: 4 * GB, ended_at: endedAt });
    prep.overview = overview({ jobs: [done] });
    daemon.publish("prep.job.finished", done);
    expect(await screen.findByText("tern-9b-basalt is in the library")).toBeInTheDocument();
    expect(roleOf("tern-9b-basalt is in the library")).toBe("status");
  });

  test("shows without an announcement a result that ended before the page opened", async () => {
    const prep = new PrepFake();
    prep.overview = overview({
      jobs: [job({ state: PrepJobFailed, phase: "", code: "converter_failed", ended_at: "2000-01-01T00:00:00Z" })],
    });
    await renderPrep(prep);
    expect(await screen.findByText("The prep of Tern 9B failed")).toBeInTheDocument();
    expect(roleOf("The prep of Tern 9B failed")).toBeNull();
  });

  test("shows a failed job with its failure text and its output as plain text", async () => {
    const prep = new PrepFake();
    prep.overview = overview({
      jobs: [
        job({
          state: PrepJobFailed,
          phase: "",
          code: "converter_failed",
          message: "tensor blk.3 has an unknown type <img src=x>",
          detail: "last line of the converter",
          output_path: "/models/main/<b>x</b>.basalt",
          ended_at: "2026-12-20T10:20:00Z",
        }),
      ],
    });
    await renderPrep(prep);
    expect(await screen.findByText("The prep of Tern 9B failed")).toBeInTheDocument();
    expect(
      screen.getByText(
        "The converter stopped with an error. If the text below names a model file, replace that file or use another download of the model. Then start prep again.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("tensor blk.3 has an unknown type <img src=x>")).toBeInTheDocument();
    expect(document.querySelector("img")).toBeNull();
  });

  test("shows the general text for a failure code that this workbench does not know", async () => {
    const prep = new PrepFake();
    prep.overview = overview({ jobs: [job({ state: PrepJobFailed, code: "from_a_newer_daemon" })] });
    await renderPrep(prep);
    expect(await screen.findByText("Spork could not finish prep. The daemon log has the cause.")).toBeInTheDocument();
  });

  test("shows a job in a state that this workbench does not know without a failure", async () => {
    const prep = new PrepFake();
    prep.overview = overview({ jobs: [job({ state: "paused_by_a_newer_daemon", phase: "" })] });
    await renderPrep(prep);
    expect(await screen.findByText("Spork cannot show the state of this job.")).toBeInTheDocument();
    expect(screen.queryByText(/has failed|failed$/)).not.toBeInTheDocument();
  });

  test("shows the drafter notice of a done job that the history holds, even when a later job ended", async () => {
    const prep = new PrepFake();
    prep.overview = overview({
      jobs: [
        job({ id: "p-newer", state: PrepJobFailed, phase: "", code: "verify_failed", ended_at: "2026-12-20T12:00:00Z" }),
        job({
          id: "p-older",
          state: PrepJobDone,
          phase: "",
          pack_bytes: 4 * GB,
          warnings: ["slower_pack"],
          ended_at: "2026-12-20T11:00:00Z",
        }),
      ],
    });
    await renderPrep(prep);
    expect(await screen.findByText("The prep of Tern 9B failed")).toBeInTheDocument();
    expect(screen.getByText(DRAFTER)).toBeInTheDocument();
  });

  test("shows a done job and the drafter notice of a slower pack", async () => {
    const prep = new PrepFake();
    prep.overview = overview({
      jobs: [
        job({
          state: PrepJobDone,
          phase: "",
          pack_bytes: 4 * GB,
          warnings: ["slower_pack"],
          ended_at: "2026-12-20T12:00:00Z",
        }),
      ],
    });
    await renderPrep(prep);
    expect(await screen.findByText("tern-9b-basalt is in the library")).toBeInTheDocument();
    expect(screen.getByText(DRAFTER)).toBeInTheDocument();
  });

  test("shows the not-available text when the daemon has no prep service", async () => {
    const prep = new PrepFake();
    prep.missing = true;
    await renderPrep(prep);
    expect(await screen.findByText("Prep is not available in this build")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Check" })).not.toBeInTheDocument();
  });

  test("shows not available for a 404 whose code is not a prep code", async () => {
    const prep = new PrepFake();
    prep.overviewError = { status: 404, code: "not_found", message: "The admin API has no such route." };
    await renderPrep(prep);
    expect(await screen.findByText("Prep is not available in this build")).toBeInTheDocument();
  });

  test("shows its own text for a 404 with a prep code", async () => {
    const prep = new PrepFake();
    prep.overviewError = { status: 404, code: "prep_source_not_found", message: "Spork knows no model with this ID." };
    await renderPrep(prep);
    expect(await screen.findByText("Spork could not read what it can convert.")).toBeInTheDocument();
    expect(screen.getByText("Spork knows no model with this ID.")).toBeInTheDocument();
    expect(screen.queryByText("Prep is not available in this build")).not.toBeInTheDocument();
  });

  test("an unread prep state shows the reason and no empty history", async () => {
    const prep = new PrepFake();
    prep.overviewError = {
      status: 503,
      code: "state_unreadable",
      message: "Spork cannot read the file state\\prep.json in its home folder.",
    };
    await renderPrep(prep);
    expect(await screen.findByText("Spork could not read what it can convert.")).toBeInTheDocument();
    expect(screen.getByText("Spork cannot read the file state\\prep.json in its home folder.")).toBeInTheDocument();
    expect(screen.queryByText("No prep job has run yet.")).not.toBeInTheDocument();

    prep.overviewError = null;
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("No prep job has run yet.")).toBeInTheDocument();
  });
});

/**
 * The overview that the daemon sends for a version with no recipe: no source lists one.
 * The supported versions are invented.
 */
function unsupported(overrides: Partial<PrepOverview> = {}): PrepOverview {
  const base = overview();
  return {
    ...base,
    engine: { version: "0.12.0", converter: "not_supported" },
    recipes: base.recipes.map((recipe) => ({ ...recipe, engine_versions: ["0.8.0", "0.9.0"] })),
    sources: base.sources.map((source) => ({ ...source, recipes: [] })),
    ...overrides,
  };
}

describe("PrepSection, a version of Basalt that no recipe supports", () => {
  const NOTICE_012 =
    "This version of Spork cannot convert with Basalt 0.12.0. On the Engines tab, select Make default on a Basalt copy of a supported version (0.8.0, 0.9.0), or update Spork.";

  test("names the reason and the way out, and leaves out the form and the old lines", async () => {
    const prep = new PrepFake();
    prep.overview = unsupported();
    await renderPrep(prep);
    expect(await screen.findByText(NOTICE_012)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/models/engines");
    expect(screen.queryByText("No model to convert")).not.toBeInTheDocument();
    expect(screen.queryByText("Basalt 0.12.0 is installed.")).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Model" })).not.toBeInTheDocument();
    expect(screen.getByText("Recent prep jobs")).toBeInTheDocument();
  });

  test("keeps a running job beside the notice", async () => {
    const prep = new PrepFake();
    prep.overview = unsupported({ jobs: [job()] });
    await renderPrep(prep);
    expect(await screen.findByText(NOTICE_012)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Cancel the prep of Tern 9B" })).toBeInTheDocument();
  });

  test("a Check that meets the new version shows the notice, moves the focus to it, and shows no plan", async () => {
    const user = userEvent.setup();
    const prep = new PrepFake();
    await renderPrep(prep);
    // The page has read the overview with 0.10.0. The default copy changes before the check.
    prep.overview = unsupported();
    prep.blockers = [{ code: "prep_converter_missing", detail: { version: "0.12.0" } }];
    await user.click(await screen.findByRole("button", { name: "Check" }));
    expect(await screen.findByText(NOTICE_012)).toBeInTheDocument();
    expect(roleOf(NOTICE_012)).toBe("alert");
    expect(screen.queryByText("The choice changed. Check again before you start.")).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Model" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Start prep" })).not.toBeInTheDocument();
    expect(screen.queryByText("Spork has no converter for Basalt 0.12.0.")).not.toBeInTheDocument();
    expect(screen.getByText(NOTICE_012).closest('[tabindex="-1"]')).toBe(document.activeElement);
  });

  test("the focus does not move on the first load", async () => {
    const prep = new PrepFake();
    prep.overview = unsupported();
    await renderPrep(prep);
    expect(await screen.findByText(NOTICE_012)).toBeInTheDocument();
    expect(document.activeElement).toBe(document.body);
  });

  test("reads the overview again on each visit", async () => {
    const prep = new PrepFake();
    const first = await renderPrep(prep);
    expect(await screen.findByRole("combobox", { name: "Model" })).toBeInTheDocument();
    first.unmount();

    // Another copy became the default while the page was away.
    prep.overview = unsupported();
    const { hook } = memoryLocation({ path: "/models" });
    const api = first.api;
    render(
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={api}>
            <PrepSection />
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    expect(await screen.findByText(NOTICE_012)).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Model" })).not.toBeInTheDocument();
  });

  test("another repository keeps the converter line and the form", async () => {
    const prep = new PrepFake();
    prep.overview = overview({ engine: { version: "0.10.0", converter: "not_supported" } });
    await renderPrep(prep);
    expect(await screen.findByText("Spork has no converter for Basalt 0.10.0.")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Model" })).toBeInTheDocument();
    expect(screen.queryByText(NOTICE_012)).not.toBeInTheDocument();
  });
});
