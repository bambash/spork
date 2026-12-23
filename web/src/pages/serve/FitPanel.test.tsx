import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";

import type { FitAnswer, FitLimit, FitVerdict } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { translate, type StringKey } from "../../strings";
import { formatAmount } from "../../ui/format";
import { unavailableWords } from "./fit";
import { FitPanel } from "./FitPanel";

const MODEL = "demo-chat";

// Invented numbers: a limit with a sum below its tight threshold, and its capacity.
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

const FIVE: FitLimit["code"][] = ["gpu_memory", "windows_ram", "locked_ram", "commit_limit", "disk"];

function verdictOf(label: string, overrides: Partial<FitVerdict> = {}): FitVerdict {
  return {
    label,
    binding: null,
    limits: FIVE.map((code) => limitOf(code)),
    streamed_bytes: 0,
    engine_plan: "none",
    reasons: [],
    largest_context: [],
    ...overrides,
  };
}

function answerOf(overrides: Partial<FitAnswer> = {}): FitAnswer {
  return {
    model: MODEL,
    engine: "basalt",
    basis: "current",
    verdict: verdictOf("fits"),
    unavailable: null,
    shown: { limit: null, reason: null, next_step: null, tokens: null, context_tokens: 8192 },
    ...overrides,
  };
}

const t = (key: StringKey, vars?: Record<string, string | number>): string => translate(key, false, vars);

function panel(answer: FitAnswer | undefined, busy = false, model = MODEL) {
  return render(
    <PrefsProvider>
      <FitPanel model={model} answer={answer} busy={busy} />
    </PrefsProvider>,
  );
}

describe("FitPanel", () => {
  test("a fits verdict shows the longest conversation that fits, when the whole context does not", () => {
    panel(answerOf({ shown: { limit: null, reason: null, next_step: null, tokens: 202752, context_tokens: 1048576 } }));
    expect(screen.getByText(t("serve.fit.line.fits"))).toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.line.room", { tokens: formatAmount(202752) }))).toBeInTheDocument();
    expect(screen.queryByText(t("serve.fit.nextStep"), { exact: false })).not.toBeInTheDocument();
  });

  test("a fits verdict shows no conversation length when the whole context fits", () => {
    panel(answerOf({ shown: { limit: null, reason: null, next_step: null, tokens: null, context_tokens: 8192 } }));
    expect(screen.getByText(t("serve.fit.line.fits"))).toBeInTheDocument();
    expect(screen.queryByText(t("serve.fit.line.room", { tokens: formatAmount(202752) }), { exact: false })).not.toBeInTheDocument();
  });

  test("a fits verdict is one quiet line, with the arithmetic closed", () => {
    panel(answerOf());
    expect(screen.getByText(t("serve.fit.line.fits"))).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "How Spork checked" })).toHaveAttribute("aria-expanded", "false");
  });

  test("a streaming verdict shows its streamed size and the next step", () => {
    panel(
      answerOf({
        verdict: verdictOf("streams_from_disk", { streamed_bytes: 1_500_000_000 }),
        shown: { limit: null, reason: null, next_step: "expect_slower", tokens: null, context_tokens: 8192 },
      }),
    );
    expect(screen.getByText(/is read from the disk while it runs/)).toBeInTheDocument();
    expect(screen.getByText(/Next step:/)).toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.step.expect_slower"))).toBeInTheDocument();
  });

  test("a reason replaces the limit sentence when the verdict is tight", () => {
    panel(
      answerOf({
        verdict: verdictOf("tight", { binding: "gpu_memory", reasons: ["setting_not_modeled"] }),
        shown: {
          limit: "gpu_memory",
          reason: "setting_not_modeled",
          next_step: "remove_setting",
          tokens: null,
          context_tokens: 8192,
        },
      }),
    );
    expect(screen.getByText("Tight")).toBeInTheDocument();
    expect(screen.getByText("This load may fail.")).toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.reason.setting_not_modeled"))).toBeInTheDocument();
    expect(screen.queryByText(t("serve.fit.limit.gpu_memory.tight"))).not.toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.step.remove_setting"))).toBeInTheDocument();
  });

  test("a tight limit shows its sentence and the shorter context", () => {
    panel(
      answerOf({
        verdict: verdictOf("tight", {
          binding: "gpu_memory",
          limits: [limitOf("gpu_memory", { status: "tight" }), ...FIVE.slice(1).map((code) => limitOf(code))],
        }),
        shown: { limit: "gpu_memory", reason: null, next_step: "shorter_context", tokens: 4096, context_tokens: 8192 },
      }),
    );
    expect(screen.getByText(t("serve.fit.limit.gpu_memory.tight"))).toBeInTheDocument();
    expect(screen.getByText("Set the context to 4,096 tokens or fewer.")).toBeInTheDocument();
  });

  test("the longest context shows for a verdict that gives one", () => {
    panel(
      answerOf({
        verdict: verdictOf("tight", {
          largest_context: [
            { k_type: "f16", v_type: "f16", tokens: 4096, label: "tight", reason: null, bound_by: "gpu_memory" },
          ],
        }),
        shown: { limit: null, reason: "kv_type_unknown", next_step: "check_settings", tokens: null, context_tokens: 8192 },
      }),
    );
    expect(screen.getByText("Longest context with f16: 4,096 tokens")).toBeInTheDocument();
  });

  test("will not fit says so beside Load, and shows no error", () => {
    panel(
      answerOf({
        verdict: verdictOf("will_not_fit", {
          binding: "gpu_memory",
          limits: [limitOf("gpu_memory", { status: "over" }), ...FIVE.slice(1).map((code) => limitOf(code))],
        }),
        shown: { limit: "gpu_memory", reason: null, next_step: "smaller_model", tokens: null, context_tokens: 8192 },
      }),
    );
    expect(screen.getByText("Will not fit")).toBeInTheDocument();
    expect(screen.getByText("This load needs more memory than the machine has.")).toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.besideLoad"))).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("weights larger than the GPU memory say why, and the next step is another model", () => {
    panel(
      answerOf({
        verdict: verdictOf("will_not_fit", {
          binding: "gpu_memory",
          reasons: ["weights_gpu_only"],
          limits: [limitOf("gpu_memory", { status: "over" }), ...FIVE.slice(1).map((code) => limitOf(code))],
        }),
        shown: {
          limit: "gpu_memory",
          reason: "weights_gpu_only",
          next_step: "choose_model",
          tokens: null,
          context_tokens: 8192,
        },
      }),
    );
    expect(screen.getByText("Will not fit")).toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.reason.weights_gpu_only"))).toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.step.choose_model"))).toBeInTheDocument();
    expect(screen.queryByText(t("serve.fit.limit.gpu_memory.over"))).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("a pack larger than the memory says why and what to expect, and the label stays tight", () => {
    panel(
      answerOf({
        verdict: verdictOf("tight", { binding: "gpu_memory", reasons: ["weights_exceed_memory"] }),
        shown: { limit: null, reason: "weights_exceed_memory", next_step: "expect_slow_replies", tokens: null, context_tokens: 8192 },
      }),
    );
    expect(screen.getByText("Tight")).toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.reason.weights_exceed_memory"))).toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.step.expect_slow_replies"))).toBeInTheDocument();
    expect(screen.queryByText(t("serve.fit.limit.gpu_memory.over"))).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test.each(Object.keys(unavailableWords))("the unavailable code %s has its line", (code) => {
    panel(answerOf({ verdict: null, unavailable: code, shown: null }));
    expect(screen.getByText(t(unavailableWords[code] as StringKey))).toBeInTheDocument();
  });

  test("no answer, an answer for another model, or no verdict and no reason shows nothing", () => {
    const { container: none } = panel(undefined);
    expect(none).toBeEmptyDOMElement();
    const { container: other } = panel(answerOf({ model: "other" }));
    expect(other).toBeEmptyDOMElement();
    const { container: blank } = panel(answerOf({ verdict: null, unavailable: null, shown: null }));
    expect(blank).toBeEmptyDOMElement();
  });

  test("an unknown label shows the fallback, and never the code as the only text", () => {
    panel(answerOf({ verdict: verdictOf("mystery_fit"), shown: null }));
    expect(screen.getByText("Not known")).toBeInTheDocument();
    expect(screen.getByText(t("serve.fit.unknown.line"))).toBeInTheDocument();
    expect(screen.queryByText("mystery_fit")).not.toBeInTheDocument();
  });

  test("a limit that the page does not know shows a sentence, and no status", () => {
    panel(answerOf({ verdict: verdictOf("fits", { limits: [limitOf("mystery_limit" as FitLimit["code"], { status: "tight" })] }) }));
    fireEvent.click(screen.getByRole("button", { name: "How Spork checked" }));
    expect(screen.getByText(t("serve.fit.unknown.line"))).toBeInTheDocument();
    expect(screen.queryByText(/Not known: Tight/)).not.toBeInTheDocument();
  });

  test("a before_load verdict shows its note, and a current one does not", () => {
    const note = t("serve.fit.basis.before_load");
    const { unmount } = panel(answerOf({ basis: "before_load" }));
    expect(screen.getByText(note)).toBeInTheDocument();
    unmount();
    panel(answerOf({ basis: "current" }));
    expect(screen.queryByText(note)).not.toBeInTheDocument();
  });

  test("the arithmetic shows Not known for a null, never a zero", async () => {
    const user = userEvent.setup();
    const { container } = panel(
      answerOf({
        verdict: verdictOf("fits", {
          limits: [limitOf("gpu_memory", { capacity_bytes: null, tight_above_bytes: null }), ...FIVE.slice(1).map((code) => limitOf(code))],
        }),
      }),
    );
    await user.click(screen.getByRole("button", { name: "How Spork checked" }));
    // The capacity of the limit is not known: the sum reads "of Not known", never "of 0 B".
    expect(screen.getByText(/ of Not known$/)).toBeInTheDocument();
    expect(container.textContent).not.toMatch(/\b0 (B|KB|MB|GB)\b/);
  });

  test("a refetch keeps the last verdict and marks the panel busy", () => {
    const { container } = panel(answerOf(), true);
    expect(screen.getByText(t("serve.fit.line.fits"))).toBeInTheDocument();
    expect(container.firstElementChild).toHaveAttribute("aria-busy", "true");
  });

  test("an answer for other settings is covered by Checking, and keeps its box", () => {
    const { container } = render(
      <PrefsProvider>
        <FitPanel model={MODEL} answer={answerOf()} busy checking />
      </PrefsProvider>,
    );
    expect(screen.getByText(t("serve.fit.checking"))).toBeInTheDocument();
    // The verdict stays in the box, hidden from the reader: it is not shown as current.
    const covered = container.querySelector('div[aria-hidden="true"]');
    expect(covered).not.toBeNull();
    expect(covered).toHaveTextContent(t("serve.fit.line.fits"));
  });

  test("the panel shows no Checking line while the answer is current", () => {
    const { container } = panel(answerOf());
    expect(screen.queryByText(t("serve.fit.checking"))).not.toBeInTheDocument();
    expect(container.querySelector('div[aria-hidden="true"]')).toBeNull();
  });

  test("the field note of a part of a sum is not on the page", () => {
    const limits = FIVE.map((code) =>
      limitOf(code, {
        terms: [{ code: "weights_gpu", bytes: 1_000, source: "measured", refuses: false, field_note: "FN-46" }],
      }),
    );
    const { container } = panel(answerOf({ verdict: verdictOf("fits", { limits }) }));
    fireEvent.click(screen.getByRole("button", { name: "How Spork checked" }));
    expect(container.textContent).not.toContain("FN-46");
    expect(container.textContent).not.toContain("Field note");
  });
});
