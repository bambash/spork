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
  TopicFleetInstance,
  type FitAnswer,
  type FitLimit,
  type FitListResponse,
  type FitVerdict,
} from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { translate, type StringKey } from "../../strings";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeCatalog, fakeInstance, fakeMeta } from "../../test/fakeDaemon";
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

/** Renders the Discover page signed in to a fake daemon. */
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

/** The fit list of the fake catalog's first variant, with one label. Invented values. */
function listWith(model: string, label: string | null, unavailable: string | null = null): FitListResponse {
  return { models: [{ model, label, unavailable }], truncated: false, basis: FitBasisCurrent };
}

const FIRST = "heron-7b-q4-k-m";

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
    const button = await waitFor(() => fitButton(card));
    expect(button).toHaveTextContent(word);
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(daemon.catalogFitAnswerReads).toEqual([]);
  });

  test.each<[string, string | null, string, string]>([
    ["a settling reading", FitUnavailableMachineSettling, t("setup.model.fit.settling"), "Machine"],
    ["no idle reading", FitUnavailableNoIdleReading, t("serve.fit.unavailable.noIdleReading"), "Machine"],
    ["no copy of the engine", FitUnavailableEngineNotChecked, t("catalog.fit.noEngineCopy"), "Machine"],
    ["no entry for the variant", null, t("catalog.fit.noFacts"), "Machine"],
  ])("shows Not known with the reason for %s, and sends no request on open", async (_name, code, sentence) => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = code === null ? { models: [], truncated: false, basis: null } : listWith(FIRST, null, code);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    const button = await waitFor(() => fitButton(card));
    expect(button).toHaveTextContent("Not known");
    const user = userEvent.setup();
    await user.click(button);
    expect(within(card).getByText(sentence)).toBeInTheDocument();
    expect(daemon.catalogFitAnswerReads).toEqual([]);
  });

  test("opens the numbers with one press, and shows the arithmetic, the basis and no passing disk limit", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelTight);
    daemon.catalogFitAnswers[FIRST] = answerOf(
      FIRST,
      verdictOf(FitLabelTight, {
        limits: [
          limitOf("gpu_memory", { status: "pass", sum_bytes: 2_000_000_000 }),
          limitOf("disk", { status: "pass" }),
        ],
      }),
    );
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    const user = userEvent.setup();
    await user.click(await waitFor(() => fitButton(card)));
    expect(daemon.catalogFitAnswerReads).toEqual([FIRST]);
    expect(await within(card).findByText(t("catalog.fit.basis"))).toBeInTheDocument();
    expect(within(card).getByText("GPU memory: Passes")).toBeInTheDocument();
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
    await userEvent.setup().click(await waitFor(() => fitButton(card)));
    expect(await within(card).findByText("Free disk space: Over")).toBeInTheDocument();
  });

  test("the label follows the numbers once they are read", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    daemon.catalogFitAnswers[FIRST] = answerOf(FIRST, verdictOf(FitLabelTight));
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await userEvent.setup().click(await waitFor(() => fitButton(card)));
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Tight"));
  });

  test("a failed read of the numbers shows a notice, and the label stays", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await userEvent.setup().click(await waitFor(() => fitButton(card)));
    expect(await within(card).findByText(t("catalog.fit.failed"))).toBeInTheDocument();
    expect(fitButton(card)).toHaveTextContent("Fits");
  });

  test.each<[string, (daemon: FakeDaemon) => void, number]>([
    ["without the fit feature", (daemon) => (daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "hub", "catalog", "downloads"] }), 0],
    ["with no working engine", (daemon) => (daemon.engines = []), 0],
    // The route answers 404 once, and the page shows nothing.
    ["when the route is missing", (daemon) => (daemon.catalogFit = null), 1],
  ])("shows no section %s", async (_name, setup, reads) => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    setup(daemon);
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    expect(within(catalog).queryByRole("button", { name: /^Memory fit/ })).not.toBeInTheDocument();
    expect(daemon.catalogFitReads).toBe(reads);
  });

  test("shows no section for a variant with no download source", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelFits);
    await renderDiscover(daemon);
    const catalog = await findCatalog();
    await waitFor(() => expect(fitButton(firstCard(catalog))).toBeInTheDocument());
    expect(within(catalog).getAllByRole("button", { name: /^Memory fit/ })).toHaveLength(1);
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
    await waitFor(() => expect(within(catalog).getAllByRole("button", { name: /^Memory fit/ })).toHaveLength(2));
    expect(daemon.catalogFitReads).toBe(1);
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

    // The load ends: the empty machine is the state of the first read, and the label changes again.
    daemon.catalogFit = listWith(FIRST, FitLabelWillNotFit);
    daemon.instances = [fakeInstance({ id: "i-a", state: "stopped" })];
    act(() => daemon.publish(TopicFleetInstance, daemon.instances[0]));
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Will not fit"));

    // A second load starts: a new machine state, read again.
    daemon.catalogFit = listWith(FIRST, FitLabelStreams);
    daemon.instances = [fakeInstance({ id: "i-b", state: "ready" })];
    act(() => daemon.publish(TopicFleetInstance, daemon.instances[0]));
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Streams from disk"));
    expect(daemon.catalogFitReads).toBe(4);
  });

  test("Download does not depend on the fit", async () => {
    const daemon = daemonWith(...FIT_FEATURES);
    daemon.catalogFit = listWith(FIRST, FitLabelWillNotFit);
    await renderDiscover(daemon);
    const card = firstCard(await findCatalog());
    await waitFor(() => expect(fitButton(card)).toHaveTextContent("Will not fit"));
    expect(within(card).getByRole("button", { name: "Download Heron 7B, Q4_K_M, GGUF" })).toBeEnabled();
  });
});
