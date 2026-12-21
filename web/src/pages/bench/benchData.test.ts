import { describe, expect, test } from "vitest";

import type { BenchCaseResult, BenchListResponse, BenchRun, BenchTarget } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { benchSummaryOf, fakeBenchRun } from "../../test/fakeDaemon";
import { formatAmount, sizeText } from "../../ui/format";
import {
  BENCH_POLL_MS,
  caseLabel,
  compareRows,
  measuredOn,
  machineText,
  pollInterval,
  progressText,
  REPORT_MAX_RUNS,
  reportChoices,
  secondsText,
  settingsText,
  speedText,
} from "./benchData";

const literal: Translate = (key, vars) => translate(key, true, vars);
const GIB = 2 ** 30;

/** A list with one run that measures, and none that is saved. */
function listWith(running: BenchRun | null): BenchListResponse {
  return { running, results: [], keep: 200 };
}

describe("pollInterval", () => {
  test("polls each second while a run measures and the page is shown", () => {
    expect(pollInterval(listWith(fakeBenchRun({ state: "running" })), true)).toBe(BENCH_POLL_MS);
    expect(BENCH_POLL_MS).toBe(1000);
  });

  test("does not poll while the page is hidden", () => {
    expect(pollInterval(listWith(fakeBenchRun({ state: "running" })), false)).toBe(false);
  });

  test("does not poll when no run measures", () => {
    expect(pollInterval(listWith(null), true)).toBe(false);
  });

  test("does not poll before the list has arrived", () => {
    expect(pollInterval(undefined, true)).toBe(false);
  });
});

describe("speedText and secondsText", () => {
  test("shows a speed with its unit and a time with its unit", () => {
    expect(speedText(literal, 25)).toBe(literal("amount.unit", { amount: formatAmount(25), unit: "tok/s" }));
    expect(secondsText(literal, 0.2)).toBe(literal("amount.unit", { amount: formatAmount(0.2), unit: "s" }));
  });

  test.each([null, undefined, Number.NaN, -1])("shows the words for a value that was not measured: %s", (value) => {
    expect(speedText(literal, value)).toBe("Not measured");
    expect(secondsText(literal, value)).toBe("Not measured");
  });
});

describe("caseLabel", () => {
  const item = (id: string, kind: string, promptWords = 0): Pick<BenchCaseResult, "id" | "kind" | "prompt_words"> => ({
    id,
    kind,
    prompt_words: promptWords,
  });

  test("names the known cases", () => {
    expect(caseLabel(literal, item("conversation", "generation"))).toBe("Conversation turn");
    expect(caseLabel(literal, item("prose", "generation"))).toBe("Prose");
  });

  test("names a prompt case by its length in words", () => {
    expect(caseLabel(literal, item("prompt-500", "prompt", 500))).toBe(
      `Prompt of ${formatAmount(500)} words`,
    );
  });

  test("shows the ID of a case that the page does not know", () => {
    expect(caseLabel(literal, item("unknown-case", "generation"))).toBe("unknown-case");
  });
});

describe("settingsText", () => {
  function targetWith(launch_settings: BenchTarget["launch_settings"]): BenchTarget {
    return { ...fakeBenchRun().target, launch_settings };
  }

  test("lists the settings by name", () => {
    expect(settingsText(literal, targetWith({ threads: 8, context: 8192 }))).toBe("context 8192, threads 8");
  });

  test("says the engine defaults when no setting is given", () => {
    expect(settingsText(literal, targetWith({}))).toBe("engine defaults");
  });
});

describe("machineText", () => {
  test("names the product, the GPU memory share and the driver", () => {
    const machine = fakeBenchRun().machine;
    const share = sizeText(literal, 64 * GIB);
    expect(machineText(literal, machine)).toBe(`Example Laptop 14, ${share} GPU memory, driver 600.01`);
  });

  test("says an unknown machine when the product is empty and nothing else is known", () => {
    const machine = { maker: "", product: "", gpu: "", driver_version: "", gpu_memory_share_bytes: 0 };
    expect(machineText(literal, machine)).toBe("an unknown machine");
  });
});

describe("measuredOn", () => {
  test("names the machine, the model, the engine with its version and the settings", () => {
    const line = measuredOn(literal, fakeBenchRun());
    expect(line).toContain("Example Laptop 14");
    expect(line).toContain("Demo Chat 1B");
    expect(line).toContain("Fake engine 0.0.1");
    expect(line).toContain("context 8192");
  });
});

describe("progressText", () => {
  test("says the warm-up of the first step", () => {
    const run = fakeBenchRun({ state: "running", progress: { step: 1, steps: 7, case: "conversation", run: 0, runs: 3 } });
    expect(progressText(literal, run)).toBe("Step 1 of 7: warm-up, not counted");
  });

  test("says the case and the run of a measured step", () => {
    const run = fakeBenchRun({ state: "running", progress: { step: 3, steps: 7, case: "conversation", run: 2, runs: 3 } });
    expect(progressText(literal, run)).toBe("Step 3 of 7: Conversation turn, run 2 of 3");
  });
});

describe("compareRows", () => {
  test("lines up the cases of two runs, with a null where a run lacks the case", () => {
    const base = fakeBenchRun();
    const [conversation, prompt] = base.cases;
    const prose = { ...conversation!, id: "prose" };
    const a = fakeBenchRun({ cases: [conversation!, prompt!] });
    const b = fakeBenchRun({ cases: [prose, conversation!] });
    const rows = compareRows(a, b);
    expect(rows.map((row) => row.id)).toEqual(["conversation", "prompt-500", "prose"]);
    expect(rows[0]?.a?.id).toBe("conversation");
    expect(rows[0]?.b?.id).toBe("conversation");
    expect(rows[1]?.b).toBeNull();
    expect(rows[2]?.a).toBeNull();
    expect(rows[2]?.b?.id).toBe("prose");
  });
});

describe("reportChoices", () => {
  test("keeps the finished runs, newest first, at most ten", () => {
    const done = Array.from({ length: 12 }, (_, i) =>
      benchSummaryOf(fakeBenchRun({ id: `b-done-${String(i).padStart(2, "0")}`, state: "done" })),
    ).reverse();
    const cancelled = [
      benchSummaryOf(fakeBenchRun({ id: "b-cancelled-a", state: "cancelled" })),
      benchSummaryOf(fakeBenchRun({ id: "b-cancelled-b", state: "cancelled" })),
    ];
    const results = [...cancelled, ...done];
    const choices = reportChoices(results);
    expect(choices).toHaveLength(REPORT_MAX_RUNS);
    expect(choices.map((c) => c.id)).toEqual(done.slice(0, REPORT_MAX_RUNS).map((c) => c.id));
    expect(choices.every((c) => c.state === "done")).toBe(true);
  });
});
