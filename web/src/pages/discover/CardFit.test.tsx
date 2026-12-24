import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import {
  FitBasisCurrent,
  FitLabelFits,
  FitLabelStreams,
  FitLabelTight,
  FitLabelWillNotFit,
  FitUnavailableEngineNotChecked,
  FitUnavailableMachineSettling,
  FitUnavailableNoIdleReading,
  TopicEngineInstallFinished,
  TopicFleetInstance,
  type Engine,
  type EngineInstallation,
  type FitAnswer,
  type FitLimit,
  type FitListResponse,
  type FitVerdict,
} from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { translate, type StringKey } from "../../strings";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeCatalog, fakeEngine, fakeInstance, fakeMeta } from "../../test/fakeDaemon";
import { fitKey } from "./catalogFit";
import { Discover } from "./Discover";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

const t = (key: StringKey): string => translate(key, false);

/** A daemon whose meta lists these features after those of fakeMeta. */
function daemonWith(...features: string[]): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, ...features] };
  return daemon;
}

/** The features of the catalog cards with the memory fit. */
const FIT_FEATURES = ["hub", "catalog", "downloads", "fit"];

/**
 * Wraps the fake daemon's answers, so a test can hold the answers of the routes that
 * start with a prefix until it releases them, and count the answers of each path.
 * It must run before the test API is made. Test-only: the fake daemon is unchanged.
 */
function routeGate(daemon: FakeDaemon) {
  const answered = new Map<string, number>();
  let hold: Promise<void> | null = null;
  let prefix = "";
  let exact = false;
  let failing: string | null = null;
  let open: () => void = () => undefined;
  const original = daemon.fetch;
  (daemon as { fetch: FakeDaemon["fetch"] }).fetch = async (input, init) => {
    const path = new URL(input, "http://daemon.test").pathname;
    const gate = hold;
    if (gate !== null && (exact ? path === prefix : path.startsWith(prefix))) {
      await gate;
    }
    const response =
      path === failing
        ? new Response(JSON.stringify({ error: { code: "internal", message: "Invented failure.", detail: {} } }), {
            status: 500,
            headers: { "content-type": "application/json" },
          })
        : await original(input, init);
    answered.set(path, (answered.get(path) ?? 0) + 1);
    return response;
  };
  return {
    /** Holds the answers of the paths that start with the text, or of the exact path when exact is true. */
    hold(startsWith: string, isExact = false): void {
      prefix = startsWith;
      exact = isExact;
      hold = new Promise<void>((resolve) => {
        open = resolve;
      });
    },
    /** Answers the exact path with a failure, as a daemon that cannot read it. */
    fail(path: string): void {
      failing = path;
    },
    release(): void {
      open();
      hold = null;
    },
    /** Ends the failure of fail(). */
    mend(): void {
      failing = null;
    },
    answered(path: string): number {
      return answered.get(path) ?? 0;
    },
  };
}

/** The key of the labels while the instance with this ID is active, or while none is, with the engine of the fake daemon. */
const keyOf = (loaded: string): string =>
  fitKey(loaded === "" ? [] : [fakeInstance({ id: loaded, state: "ready" })], [fakeEngine]);

/** The key of the list of labels, and of the numbers of one variant, for the instances that are active. */
const LIST_KEY = (loaded: string) => ["catalog.fit", keyOf(loaded)];
const ANSWER_KEY = (model: string, loaded: string) => ["catalog.fit.model", model, keyOf(loaded)];

/** Renders the Discover tab signed in to a fake daemon. */
async function renderDiscover(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/discover" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Discover />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/** Waits for the catalog to show its family, and returns the catalog section. */
async function findCatalog(): Promise<HTMLElement> {
  const catalog = await screen.findByRole("region", { name: "Verified models" });
  await within(catalog).findByRole("heading", { name: "Heron 7B", level: 3 });
  return catalog;
}

/** The article of the first variant of the fake catalog, which has a download source. */
function firstCard(catalog: HTMLElement): HTMLElement {
  return within(catalog).getByRole("article", { name: "Q4_K_M, GGUF" });
}

/** The fit button of a card: its name, then its label. */
function fitButton(card: HTMLElement): HTMLElement {
  return within(card).getByRole("button", { name: /^Memory fit/ });
}

/** A catalog with a second variant that also has a download source. */
function catalogWithTwoDownloads() {
  const family = fakeCatalog.families[0];
  const first = family?.variants[0];
  if (!family || !first || !first.download) {
    throw new Error("the fake catalog has no variant with a download source");
  }
  const second = {
    ...first,
    id: "heron-7b-q8-0",
    quant: "Q8_0",
    download: { ...first.download, choice: "gguf:heron-7b-Q8_0.gguf", size_bytes: 8_000_000_000 },
  };
  return { ...fakeCatalog, families: [{ ...family, variants: [first, second] }] };
}

/** The fit list with one entry for the model. Invented values. */
function listWith(model: string, label: string | null, unavailable: string | null = null): FitListResponse {
  return { models: [{ model, label, unavailable }], truncated: false, basis: FitBasisCurrent };
}

const FIRST = "heron-7b-q4-k-m";

/** Two copies of the fake engine. Invented values. */
const COPY_A: EngineInstallation = {
  id: "c-a", folder: "/engines/sample-a", program: "/engines/sample-a/sample", version: "1.0.0",
  adopted: true, health: "ok", problems: [], default: true,
  added_at: "2026-01-01T00:00:00Z", checked_at: "2026-01-01T00:00:00Z",
};
const COPY_B: EngineInstallation = {
  ...COPY_A, id: "c-b", folder: "/engines/sample-b", program: "/engines/sample-b/sample", version: "1.1.0", default: false,
};

/** The fake engine, which works, with these copies. */
function engineWith(...installations: EngineInstallation[]): Engine {
  return { ...fakeEngine, installations };
}

/** One limit of the arithmetic. Invented values. */
function limitOf(code: FitLimit["code"], overrides: Partial<FitLimit> = {}): FitLimit {
  return {
    code,
    status: "pass",
    capacity_bytes: 8_000_000_000,
    capacity_source: "measured",
    tight_above_bytes: 6_000_000_000,
    sum_bytes: 2_000_000_000,
    margin_bytes: 6_000_000_000,
    page_file_below_share: false,
    terms: [],
    ...overrides,
  };
}

/** A verdict with the five limits of a load, all passing unless overridden. */
function verdictOf(label: string, overrides: Partial<FitVerdict> = {}): FitVerdict {
  const codes: FitLimit["code"][] = ["gpu_memory", "windows_ram", "locked_ram", "commit_limit", "disk"];
  return {
    label,
    binding: null,
    limits: codes.map((code) => limitOf(code)),
    streamed_bytes: 0,
    engine_plan: "none",
    reasons: [],
    largest_context: [],
    ...overrides,
  };
}

/** The numbers of one catalog variant. Invented values. */
function answerOf(model: string, verdict: FitVerdict | null, unavailable: string | null = null): FitAnswer {
  return {
    model,
    engine: "basalt",
    basis: "current",
    verdict,
    unavailable,
    shown: verdict === null ? null : { limit: null, reason: null, next_step: null, tokens: null, context_tokens: 8192 },
  };
}

/** Numbers with one passing GPU limit: its row is the text that a test looks for. */
const GPU_PASSES = "GPU memory: Passes";

describe("the memory fit on the catalog cards", () => {
  test.each<[string, string, string]>([
    ["fits", FitLabelFits, "Fits"],
    ["streams from disk", FitLabelStreams, "Streams from disk"],
    ["tight", FitLabelTight, "Tight"],
    ["will not fit", FitLabelWillNotFit, "Will not fit"],
  ])("shows the label of the %s state on a closed section, with no read of the numbers", async (_name, label, word) => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, label);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent(word));
    expect(fitButton(card)).toHaveAttribute("aria-expanded", "false");
    expect(daemon.catalogFitAnswerReads).toEqual([]);
  });

  test.each<[string, string | null, string]>([
    ["a settling reading", FitUnavailableMachineSettling, t("setup.model.fit.settling")],
    ["no idle reading", FitUnavailableNoIdleReading, t("serve.fit.unavailable.noIdleReading")],
    ["no copy of the engine", FitUnavailableEngineNotChecked, t("catalog.fit.noEngineCopy")],
    ["a prep that runs", "prep_running", t("serve.fit.unavailable.prepRunning")],
    ["an engine that does not model the pack", "engine_not_modeled", t("serve.fit.unavailable.engineNotModeled")],
    ["a check that failed", "check_failed", t("serve.fit.unavailable.checkFailed")],
    ["no entry for the variant", null, t("catalog.fit.noFacts")],
  ])("shows Not known with the reason for %s, and sends no request on open", async (_name, code, sentence) => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = code === null ? { models: [], truncated: false, basis: null } : listWith(FIRST, null, code);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Not known"));
    await userEvent.setup().click(fitButton(card));
    expect(within(card).getByText(sentence)).toBeInTheDocument();
    expect(daemon.catalogFitAnswerReads).toEqual([]);
  });

  test("opens the numbers with one press, and shows the arithmetic, the basis and no passing disk limit", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(
      FIRST,
      verdictOf(FitLabelTight, { limits: [limitOf("gpu_memory"), limitOf("disk", { status: "pass" })] }),
    );
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    await userEvent.setup().click(fitButton(card));
    expect(daemon.catalogFitAnswerReads).toEqual([FIRST]);
    expect(await within(card).findByText(t("catalog.fit.basis"))).toBeInTheDocument();
    expect(within(card).getByText(GPU_PASSES)).toBeInTheDocument();
    expect(within(card).queryByText("Free disk space: Passes")).not.toBeInTheDocument();
  });

  test("shows a disk limit that is not a pass", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelWillNotFit);
    daemon.catalogFitAnswers[FIRST] = answerOf(
      FIRST,
      verdictOf(FitLabelWillNotFit, { limits: [limitOf("disk", { status: "over" })] }),
    );
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Will not fit"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText("Free disk space: Over")).toBeInTheDocument();
  });

  test("the label comes from the list, not from the numbers", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelTight, { limits: [limitOf("gpu_memory")] }));
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();
    expect(fitButton(card)).toHaveTextContent("Fits");
  });

  test("a failed read of the numbers shows a notice, and the label stays", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(t("catalog.fit.failed"))).toBeInTheDocument();
    expect(fitButton(card)).toHaveTextContent("Fits");
  });

  test("a failed read after a good one shows no numbers of the earlier read", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();

    // The numbers of the next load fail: the old numbers go, and the failure shows.
    delete daemon.catalogFitAnswers[FIRST];
    act(() => {
      daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
      daemon.publish(TopicFleetInstance, daemon.instances[0]);
    });
    expect(await within(card).findByText(t("catalog.fit.failed"))).toBeInTheDocument();
    expect(within(card).queryByText(GPU_PASSES)).not.toBeInTheDocument();
  });

  test("a second open of a section reads the numbers again", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    const user = userEvent.setup();
    await user.click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();
    await user.click(fitButton(card));
    await user.click(fitButton(card));
    await waitFor(() => expect(daemon.catalogFitAnswerReads).toEqual([FIRST, FIRST]));
  });

  test.each<[string, (daemon: FakeDaemon) => void, number]>([
    [
      "without the fit feature",
      (daemon) => (daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "hub", "catalog", "downloads"] }),
      0,
    ],
    ["with no working engine", (daemon) => (daemon.engines = []), 0],
    // The route answers 404 once, and the page shows nothing.
    ["when the route is missing", (daemon) => (daemon.catalogFit = null), 1],
    // A truncated list with no entry for the variant: nothing to show.
    ["when the list is truncated without the variant", (daemon) => (daemon.catalogFit = { models: [], truncated: true, basis: null }), 1],
  ])("shows no section %s, once the engines and the fleet are read", async (_name, setup, reads) => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    setup(daemon);
    const gate = routeGate(daemon);
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    await waitFor(() => expect(gate.answered("/api/v1/engines")).toBeGreaterThan(0));
    await waitFor(() => expect(gate.answered("/api/v1/fleet")).toBeGreaterThan(0));
    await waitFor(() => expect(within(catalog).queryByRole("button", { name: /^Memory fit/ })).not.toBeInTheDocument());
    expect(daemon.catalogFitReads).toBe(reads);
  });

  test("shows no section for a variant with no download source", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    // The first variant has a download source, the second has none: one section for the two.
    await waitFor(() => expect(within(catalog).getAllByRole("button", { name: /^Memory fit/ })).toHaveLength(1));
    expect(fitButton(firstCard(catalog))).toBeInTheDocument();
  });

  test("reads one list for all cards", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalog = catalogWithTwoDownloads();
    daemon.catalogFit = {
      models: [
        { model: FIRST, label: FitLabelFits, unavailable: null },
        { model: "heron-7b-q8-0", label: FitLabelTight, unavailable: null },
      ],
      truncated: false,
      basis: FitBasisCurrent,
    };
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    await waitFor(() =>
      expect(
        within(catalog).getByRole("button", { name: "Memory fit Tight for Heron 7B, Q8_0, GGUF" }),
      ).toBeInTheDocument(),
    );
    expect(
      within(catalog).getByRole("button", { name: "Memory fit Fits for Heron 7B, Q4_K_M, GGUF" }),
    ).toBeInTheDocument();
    expect(daemon.catalogFitReads).toBe(1);
  });

  test("each fit button names its model", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalog = catalogWithTwoDownloads();
    daemon.catalogFit = {
      models: [
        { model: FIRST, label: FitLabelFits, unavailable: null },
        { model: "heron-7b-q8-0", label: FitLabelTight, unavailable: null },
      ],
      truncated: false,
      basis: FitBasisCurrent,
    };
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    await waitFor(() =>
      expect(
        within(catalog).getByRole("button", { name: "Memory fit Fits for Heron 7B, Q4_K_M, GGUF" }),
      ).toBeInTheDocument(),
    );
    expect(
      within(catalog).getByRole("button", { name: "Memory fit Tight for Heron 7B, Q8_0, GGUF" }),
    ).toBeInTheDocument();
  });

  test("a failed read of the labels keeps the section and says that the fit is not known", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    const gate = routeGate(daemon);
    gate.fail("/api/v1/catalog/fit");
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Not known"));
    await userEvent.setup().click(fitButton(card));
    expect(within(card).getByText(t("catalog.fit.listFailed"))).toBeInTheDocument();
    expect(daemon.catalogFitAnswerReads).toEqual([]);
    await waitFor(() => expect(within(card).getByRole("button", { name: "Download Heron 7B, Q4_K_M, GGUF" })).toBeEnabled());
  });

  test("a failed read after a good one keeps the section", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    const gate = routeGate(daemon);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));

    gate.fail("/api/v1/catalog/fit");
    act(() => {
      daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
      daemon.publish(TopicFleetInstance, daemon.instances[0]);
    });
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Not known"));
    expect(within(card).getByRole("button", { name: /^Memory fit Not known/ })).toBeInTheDocument();
  });

  test("new numbers wait for the label", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    const gate = routeGate(daemon);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();

    // The list holds. The numbers of the new key answer at once, and wait with the label.
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelTight, { limits: [limitOf("disk", { status: "over" })] }));
    gate.hold("/api/v1/catalog/fit", true);
    act(() => {
      daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
      daemon.publish(TopicFleetInstance, daemon.instances[0]);
    });
    await waitFor(() => expect(current?.api.queries.getQueryState(ANSWER_KEY(FIRST, "i-a"))?.status).toBe("success"));
    expect(fitButton(card)).toHaveTextContent("Checking…");
    expect(within(card).getByText(GPU_PASSES)).toBeInTheDocument();
    expect(within(card).queryByText("Free disk space: Over")).not.toBeInTheDocument();

    // The list comes back. The new label and the new numbers show together.
    gate.release();
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    expect(await within(card).findByText("Free disk space: Over")).toBeInTheDocument();
    expect(within(card).queryByText(GPU_PASSES)).not.toBeInTheDocument();
  });

  test("a new label waits for the numbers", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    const gate = routeGate(daemon);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();

    // The numbers hold. The list of the new key answers at once, with a new label.
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelTight, { limits: [limitOf("disk", { status: "over" })] }));
    gate.hold("/api/v1/catalog/fit/", false);
    act(() => {
      daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
      daemon.publish(TopicFleetInstance, daemon.instances[0]);
    });
    await waitFor(() => expect(current?.api.queries.getQueryState(LIST_KEY("i-a"))?.status).toBe("success"));
    expect(fitButton(card)).toHaveTextContent("Checking…");
    expect(within(card).getByText(GPU_PASSES)).toBeInTheDocument();

    // The numbers come back. Both are new.
    gate.release();
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    expect(await within(card).findByText("Free disk space: Over")).toBeInTheDocument();
    expect(within(card).queryByText(GPU_PASSES)).not.toBeInTheDocument();
  });

  test("a second open keeps the label while the numbers are read", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    const gate = routeGate(daemon);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    const user = userEvent.setup();
    await user.click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();
    await user.click(fitButton(card));
    expect(fitButton(card)).toHaveAttribute("aria-expanded", "false");

    gate.hold("/api/v1/catalog/fit/", false);
    await user.click(fitButton(card));
    await waitFor(() => expect(current?.api.queries.getQueryState(ANSWER_KEY(FIRST, ""))?.fetchStatus).toBe("fetching"));
    expect(fitButton(card)).toHaveTextContent("Fits");
    gate.release();
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();
  });

  test("an unknown reason shows a sentence, with no name of the code and no Advanced settings", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, null, "mystery_state");
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Not known"));
    await userEvent.setup().click(fitButton(card));
    expect(within(card).getByText(t("serve.fit.unknown.line"))).toBeInTheDocument();
    expect(within(card).queryByText(/mystery/)).not.toBeInTheDocument();
    expect(within(card).queryByText(/Advanced settings/)).not.toBeInTheDocument();
  });

  test("an unknown limit shows a sentence and no status", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(
      FIRST,
      verdictOf(FitLabelTight, { limits: [limitOf("mystery_limit" as FitLimit["code"], { status: "tight" })] }),
    );
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(t("serve.fit.unknown.line"))).toBeInTheDocument();
    expect(within(card).queryByText(/Not known: Tight/)).not.toBeInTheDocument();
  });

  test("reads the labels again after a load and an unload", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));

    // A load starts: the labels read again, with the new list.
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
    act(() => daemon.publish(TopicFleetInstance, daemon.instances[0]));
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));

    // The load ends: the machine has no active instance, the labels read again.
    daemon.catalogFit = listWith(FIRST, FitLabelWillNotFit);
    daemon.instances = [fakeInstance({ id: "i-a", state: "stopped" })];
    act(() => daemon.publish(TopicFleetInstance, daemon.instances[0]));
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Will not fit"));

    // A second load starts: a new set of active instances, read again.
    daemon.catalogFit = listWith(FIRST, FitLabelStreams);
    daemon.instances = [fakeInstance({ id: "i-b", state: "ready" })];
    act(() => daemon.publish(TopicFleetInstance, daemon.instances[0]));
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Streams from disk"));
    expect(daemon.catalogFitReads).toBe(4);
  });

  test("the section shows Checking before the fleet answer arrives, and the labels come after it", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    const gate = routeGate(daemon);
    gate.hold("/api/v1/fleet");
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    expect(fitButton(card)).toHaveTextContent("Checking…");
    expect(daemon.catalogFitReads).toBe(0);
    gate.release();
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    expect(daemon.catalogFitReads).toBe(1);
  });

  test("an open section keeps its numbers while the labels are read again, then shows the new ones", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    const gate = routeGate(daemon);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();

    // A load starts. Both reads wait. The numbers stay, and the label reads Checking.
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelTight, { limits: [limitOf("disk", { status: "over" })] }));
    gate.hold("/api/v1/catalog/fit");
    act(() => {
      daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
      daemon.publish(TopicFleetInstance, daemon.instances[0]);
    });
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Checking…"));
    expect(within(card).getByText(GPU_PASSES)).toBeInTheDocument();

    // The reads come back. The new label and the new numbers show; the old numbers go.
    gate.release();
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    expect(await within(card).findByText("Free disk space: Over")).toBeInTheDocument();
    expect(within(card).queryByText(GPU_PASSES)).not.toBeInTheDocument();
  });

  test("with a new list that has no label, Not known shows and the numbers are gone", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    const gate = routeGate(daemon);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();

    daemon.catalogFit = listWith(FIRST, null, "no_idle_reading");
    gate.hold("/api/v1/catalog/fit");
    act(() => {
      daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
      daemon.publish(TopicFleetInstance, daemon.instances[0]);
    });
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Checking…"));
    gate.release();
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Not known"));
    expect(within(card).getByText(t("serve.fit.unavailable.noIdleReading"))).toBeInTheDocument();
    expect(within(card).queryByText(GPU_PASSES)).not.toBeInTheDocument();
  });

  test("Download does not depend on the fit", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelWillNotFit);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Will not fit"));
    expect(within(card).getByRole("button", { name: "Download Heron 7B, Q4_K_M, GGUF" })).toBeEnabled();
  });

  test("a second open keeps the label when the numbers answered before the list", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    const gate = routeGate(daemon);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    const user = userEvent.setup();
    await user.click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();

    // The list holds. The numbers of the new key answer first, and the list follows.
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelTight, { limits: [limitOf("disk", { status: "over" })] }));
    gate.hold("/api/v1/catalog/fit", true);
    act(() => {
      daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
      daemon.publish(TopicFleetInstance, daemon.instances[0]);
    });
    await waitFor(() => expect(current?.api.queries.getQueryState(ANSWER_KEY(FIRST, "i-a"))?.status).toBe("success"));
    // The list must come after the numbers in time, or both reads can share one millisecond.
    await waitFor(() =>
      expect(Date.now()).toBeGreaterThan(current?.api.queries.getQueryState(ANSWER_KEY(FIRST, "i-a"))?.dataUpdatedAt ?? 0),
    );
    gate.release();
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    expect(await within(card).findByText("Free disk space: Over")).toBeInTheDocument();

    // The section closes and opens again. The numbers read again, and the label stays.
    await user.click(fitButton(card));
    gate.hold("/api/v1/catalog/fit/", false);
    await user.click(fitButton(card));
    await waitFor(() => expect(current?.api.queries.getQueryState(ANSWER_KEY(FIRST, "i-a"))?.fetchStatus).toBe("fetching"));
    expect(fitButton(card)).toHaveTextContent("Tight");
    gate.release();
    await waitFor(() => expect(current?.api.queries.getQueryState(ANSWER_KEY(FIRST, "i-a"))?.fetchStatus).toBe("idle"));
    expect(fitButton(card)).toHaveTextContent("Tight");
  });

  test("after missed events, a new label still waits for its numbers", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    const gate = routeGate(daemon);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();
    // The numbers and the list must come before the change in time, or both reads can share one millisecond.
    await waitFor(() => expect(Date.now()).toBeGreaterThan(current?.api.queries.getQueryState(LIST_KEY(""))?.dataUpdatedAt ?? 0));
    await waitFor(() =>
      expect(Date.now()).toBeGreaterThan(current?.api.queries.getQueryState(ANSWER_KEY(FIRST, ""))?.dataUpdatedAt ?? 0),
    );

    // The list and the numbers change. Only the numbers hold, and the missed events read both again.
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelTight, { limits: [limitOf("disk", { status: "over" })] }));
    gate.hold("/api/v1/catalog/fit/", false);
    act(() => {
      void current?.api.queries.invalidateQueries();
    });
    await waitFor(() => expect(daemon.catalogFitReads).toBe(2));
    await waitFor(() => expect(current?.api.queries.getQueryState(LIST_KEY(""))?.fetchStatus).toBe("idle"));
    expect(fitButton(card)).toHaveTextContent("Checking…");
    expect(within(card).getByText(GPU_PASSES)).toBeInTheDocument();

    gate.release();
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    expect(await within(card).findByText("Free disk space: Over")).toBeInTheDocument();
    expect(within(card).queryByText(GPU_PASSES)).not.toBeInTheDocument();
  });

  test.each<[string, boolean]>([
    ["a failed first read", false],
    ["a failed later read", true],
  ])("a card recovers at the next load after %s", async (_name, laterRead) => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    const gate = routeGate(daemon);
    if (!laterRead) {
      gate.fail("/api/v1/catalog/fit");
    }
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    if (laterRead) {
      await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
      gate.fail("/api/v1/catalog/fit");
      act(() => {
        daemon.instances = [fakeInstance({ id: "i-a", state: "ready" })];
        daemon.publish(TopicFleetInstance, daemon.instances[0]);
      });
    }
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Not known"));
    const user = userEvent.setup();
    await user.click(fitButton(card));
    expect(within(card).getByText(t("catalog.fit.listFailed"))).toBeInTheDocument();

    // The daemon answers again. The next load reads the labels and the numbers.
    gate.mend();
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelTight, { limits: [limitOf("disk", { status: "over" })] }));
    act(() => {
      daemon.instances = [fakeInstance({ id: "i-b", state: "ready" })];
      daemon.publish(TopicFleetInstance, daemon.instances[0]);
    });
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    expect(await within(card).findByText("Free disk space: Over")).toBeInTheDocument();
    expect(within(card).queryByText(t("catalog.fit.listFailed"))).not.toBeInTheDocument();
  });

  test("a card recovers after missed events, with the same active instances", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    const gate = routeGate(daemon);
    gate.fail("/api/v1/catalog/fit");
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Not known"));

    gate.mend();
    act(() => {
      void current?.api.queries.invalidateQueries();
    });
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
  });

  test("reads the labels again when an engine works again", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));

    daemon.engines = [{ ...fakeEngine, state: "failed" }];
    await act(async () => {
      await current?.api.queries.invalidateQueries({ queryKey: ["engines"] });
    });
    await waitFor(() => expect(within(card).queryByRole("button", { name: /^Memory fit/ })).not.toBeInTheDocument());

    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.engines = [fakeEngine];
    await act(async () => {
      await current?.api.queries.invalidateQueries({ queryKey: ["engines"] });
    });
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    expect(daemon.catalogFitReads).toBe(2);
  });

  test.each<[string, Engine[], Engine[]]>([
    [
      "a new default copy",
      [engineWith(COPY_A, COPY_B)],
      [engineWith({ ...COPY_A, default: false }, { ...COPY_B, default: true })],
    ],
    ["an update of a copy", [engineWith(COPY_A)], [engineWith({ ...COPY_A, version: "1.1.0" })]],
    [
      "the first copy of another engine",
      [engineWith(COPY_A), { ...fakeEngine, id: "other", state: "not_found", version: "" }],
      [engineWith(COPY_A), { ...fakeEngine, id: "other", installations: [COPY_B] }],
    ],
    ["a check of a copy", [engineWith(COPY_A)], [engineWith({ ...COPY_A, checked_at: "2026-01-01T00:10:00Z" })]],
  ])("reads the labels once after %s, without a load", async (_name, before, after) => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.engines = before;
    daemon.catalogFit = listWith(FIRST, null, FitUnavailableEngineNotChecked);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Not known"));
    expect(daemon.catalogFitReads).toBe(1);

    daemon.engines = after;
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    act(() => daemon.publish(TopicEngineInstallFinished, {}));
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    expect(daemon.catalogFitReads).toBe(2);
  });

  test("a read of the engines that changed nothing does not read the labels", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.engines = [engineWith(COPY_A)];
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    const reads = daemon.engineReads;
    act(() => daemon.publish(TopicEngineInstallFinished, {}));
    await waitFor(() => expect(daemon.engineReads).toBeGreaterThan(reads));
    await waitFor(() => expect(current?.api.queries.getQueryState(["engines"])?.fetchStatus).toBe("idle"));
    expect(fitButton(card)).toHaveTextContent("Fits");
    expect(daemon.catalogFitReads).toBe(1);
  });

  test("an open section shows the new label with its new numbers, without a load", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.engines = [engineWith(COPY_A)];
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelFits, { limits: [limitOf("gpu_memory")] }));
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Fits"));
    await userEvent.setup().click(fitButton(card));
    expect(await within(card).findByText(GPU_PASSES)).toBeInTheDocument();

    daemon.engines = [engineWith({ ...COPY_A, default: false }, { ...COPY_B, default: true })];
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelTight, { limits: [limitOf("disk", { status: "over" })] }));
    act(() => daemon.publish(TopicEngineInstallFinished, {}));
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
    expect(await within(card).findByText("Free disk space: Over")).toBeInTheDocument();
    expect(within(card).queryByText(GPU_PASSES)).not.toBeInTheDocument();
    expect(daemon.catalogFitReads).toBe(2);
    expect(daemon.catalogFitAnswerReads).toEqual([FIRST, FIRST]);
  });
});
