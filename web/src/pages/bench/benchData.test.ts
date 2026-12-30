import { describe, expect, test } from "vitest";

import type { BenchCaseResult, BenchListResponse, BenchMachine, BenchRun, BenchTarget } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { benchSummaryOf, fakeBenchRun } from "../../test/fakeDaemon";
import { formatAmount, sizeText } from "../../ui/format";
// The Go side reads the same file (internal/bench/machines_test.go), so the
// page and the device report judge two machines the same way.
import shared from "../../../../internal/bench/testdata/machine_comparison.json";
import {
  archText,
  BENCH_POLL_MS,
  caseLabel,
  choiceLabel,
  compareRows,
  engineText,
  machineDifferences,
  machineFacts,
  type MachineFact,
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

interface SharedCase {
  readonly name: string;
  readonly first: BenchMachine;
  readonly second: BenchMachine;
  readonly kind: string;
  readonly differs: readonly string[];
}
const sharedCases = shared as unknown as readonly SharedCase[];

/** The label key of each name of a fact in the shared cases. */
const FACT_KEYS: Readonly<Record<string, "bench.fact.device" | "bench.fact.gpu" | "bench.fact.system" | "bench.fact.gpuMemory" | "bench.fact.ram" | "bench.fact.memoryKind">> = {
  device: "bench.fact.device",
  gpu: "bench.fact.gpu",
  system: "bench.fact.system",
  gpu_memory: "bench.fact.gpuMemory",
  ram: "bench.fact.ram",
  memory_kind: "bench.fact.memoryKind",
};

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

describe("machineDifferences and the device report", () => {
  test("the shared cases are read", () => {
    expect(sharedCases.length).toBeGreaterThan(0);
  });

  test.each(sharedCases.map((c) => [c.name, c] as const))("judges %s as the device report does", (_name, c) => {
    const got = machineDifferences(literal, c.first, c.second);
    expect(got.kind).toBe(c.kind);
    expect(got.differences.map((d) => d.label)).toEqual(
      c.differs.map((name) => {
        const key = FACT_KEYS[name];
        if (key === undefined) {
          throw new Error(`the shared cases name an unknown fact: ${name}`);
        }
        return literal(key);
      }),
    );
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

/** A run of a laptop with memory shared by the CPU and the GPU, saved by a version that records the system. Invented values. */
const sharedLaptop: BenchMachine = {
  maker: "Example Maker",
  product: "Example Laptop 14",
  gpu: "Example GPU",
  driver_version: "600.01",
  gpu_memory_share_bytes: 64 * GIB,
  os: "windows",
  arch: "arm64",
  wsl2: false,
  ram_bytes: 128 * GIB,
  memory_kind: "unified",
};

/** A run of a tower with a GPU of its own memory, on Linux on x86-64. Invented values. */
const discreteTower: BenchMachine = {
  maker: "Example Maker",
  product: "Example Tower 1",
  gpu: "Example GPU 16",
  driver_version: "600.01",
  gpu_memory_share_bytes: 16 * GIB,
  os: "linux",
  arch: "amd64",
  wsl2: false,
  ram_bytes: 64 * GIB,
  memory_kind: "discrete",
};

/** A machine of a run that an older version saved: none of the five fields of this version. */
const oldMachine: BenchMachine = fakeBenchRun().machine;

/** Returns the value of a fact by its label, in English. */
function factValue(facts: readonly MachineFact[], label: string): string | undefined {
  return facts.find((fact) => fact.label === label)?.value;
}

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

  test("keeps the GPU name out of the line of a shared memory", () => {
    expect(machineText(literal, sharedLaptop)).toBe(`Example Laptop 14, ${sizeText(literal, 64 * GIB)} GPU memory, driver 600.01`);
  });

  test("names a discrete GPU beside its product", () => {
    expect(machineText(literal, discreteTower)).toBe(
      `Example Tower 1, Example GPU 16, ${sizeText(literal, 16 * GIB)} GPU memory, driver 600.01`,
    );
  });

  test("names a discrete GPU alone when the product is not known", () => {
    expect(machineText(literal, { ...discreteTower, product: "" })).toBe(
      `Example GPU 16, ${sizeText(literal, 16 * GIB)} GPU memory, driver 600.01`,
    );
  });

  test("names a run of an older version with no product by its GPU, once", () => {
    expect(machineText(literal, { ...oldMachine, product: "" })).toBe(
      `Example GPU, ${sizeText(literal, 64 * GIB)} GPU memory, driver 600.01`,
    );
  });

  test("shows a product that equals the GPU name once", () => {
    const text = machineText(literal, { ...discreteTower, product: "Example GPU 16" });
    expect(text).toBe(`Example GPU 16, ${sizeText(literal, 16 * GIB)} GPU memory, driver 600.01`);
  });
});

describe("machineFacts", () => {
  test("names each fact of a run on Windows on Arm with a shared memory", () => {
    const facts = machineFacts(literal, sharedLaptop);
    expect(facts.map((fact) => fact.label)).toEqual([
      "Device", "GPU", "GPU memory", "NVIDIA driver", "System", "RAM", "Kind of memory",
    ]);
    expect(factValue(facts, "Device")).toBe("Example Maker, Example Laptop 14");
    expect(factValue(facts, "GPU")).toBe("Example GPU");
    expect(factValue(facts, "System")).toBe("Windows, Arm64");
    expect(factValue(facts, "RAM")).toBe(sizeText(literal, 128 * GIB));
    expect(factValue(facts, "Kind of memory")).toBe("Unified: the CPU and the GPU share it");
  });

  test("names Linux, and Linux under WSL2 with its RAM", () => {
    const linux = machineFacts(literal, discreteTower);
    expect(factValue(linux, "System")).toBe("Linux, x86-64");
    expect(factValue(linux, "Kind of memory")).toBe("Discrete: the GPU has its own");
    const wsl2 = machineFacts(literal, { ...discreteTower, wsl2: true });
    expect(factValue(wsl2, "System")).toBe("Linux under WSL2, x86-64");
    expect(factValue(wsl2, "RAM")).toBe(`${sizeText(literal, 64 * GIB)} in WSL2`);
  });

  test("reads Not recorded for the system, the RAM and the kind of memory of an older run", () => {
    const facts = machineFacts(literal, oldMachine);
    expect(factValue(facts, "System")).toBe("Not recorded");
    expect(factValue(facts, "RAM")).toBe("Not recorded");
    expect(factValue(facts, "Kind of memory")).toBe("Not recorded");
    expect(factValue(facts, "Device")).toBe("Example Maker, Example Laptop 14");
  });

  test("names an unknown kind of memory as unknown, not as not recorded", () => {
    expect(factValue(machineFacts(literal, { ...sharedLaptop, memory_kind: "unknown" }), "Kind of memory")).toBe("Unknown");
  });

  test("shows a value that this workbench does not know as it is", () => {
    const facts = machineFacts(literal, { ...sharedLaptop, os: "freebsd", memory_kind: "novel" });
    expect(factValue(facts, "System")).toBe("freebsd, Arm64");
    expect(factValue(facts, "Kind of memory")).toBe("novel");
  });

  test("passes an architecture that this workbench does not know, and leaves out a missing one", () => {
    expect(archText(literal, "riscv64")).toBe("riscv64");
    expect(archText(literal, "")).toBeNull();
    expect(archText(literal, undefined)).toBeNull();
    expect(factValue(machineFacts(literal, { ...discreteTower, arch: "riscv64" }), "System")).toBe("Linux, riscv64");
    const noArch: BenchMachine = { ...discreteTower };
    delete noArch.arch;
    expect(factValue(machineFacts(literal, noArch), "System")).toBe("Linux");
  });
});

describe("machineDifferences", () => {
  test("finds the same machine when the two runs hold the same values", () => {
    expect(machineDifferences(literal, sharedLaptop, { ...sharedLaptop })).toEqual({
      kind: "same",
      differences: [],
      incomplete: false,
    });
  });

  test("finds a different machine when the GPU differs", () => {
    const result = machineDifferences(literal, discreteTower, { ...discreteTower, gpu: "Example GPU 8" });
    expect(result.kind).toBe("machine");
    expect(result.differences.map((d) => d.label)).toEqual(["GPU"]);
    expect(result.differences[0]).toEqual({ label: "GPU", first: "Example GPU 16", second: "Example GPU 8" });
  });

  test("finds a different machine when the architecture differs", () => {
    const result = machineDifferences(literal, sharedLaptop, { ...sharedLaptop, arch: "amd64" });
    expect(result.kind).toBe("machine");
    expect(result.differences.map((d) => d.label)).toEqual(["System"]);
  });

  test("finds a different machine when the product differs, or the maker when both have one", () => {
    expect(machineDifferences(literal, sharedLaptop, { ...sharedLaptop, product: "Example Laptop 16" }).kind).toBe("machine");
    expect(machineDifferences(literal, sharedLaptop, { ...sharedLaptop, maker: "Other Maker" }).kind).toBe("machine");
  });

  test("compares no device when one run names no product", () => {
    const result = machineDifferences(literal, sharedLaptop, { ...sharedLaptop, product: "" });
    expect(result.kind).toBe("same");
  });

  test("finds a different setup for the two memory splits of one laptop, never a different machine", () => {
    const split = { ...sharedLaptop, ram_bytes: 96 * GIB, gpu_memory_share_bytes: 32 * GIB };
    const result = machineDifferences(literal, sharedLaptop, split);
    expect(result.kind).toBe("setup");
    expect(result.differences.map((d) => d.label)).toEqual(["GPU memory", "RAM"]);
  });

  test("finds a different setup for Windows and Linux under WSL2 on one laptop", () => {
    const result = machineDifferences(literal, sharedLaptop, { ...sharedLaptop, os: "linux", wsl2: true });
    expect(result.kind).toBe("setup");
    expect(result.differences).toEqual([
      { label: "System", first: "Windows, Arm64", second: "Linux under WSL2, Arm64" },
    ]);
  });

  test("ignores a RAM size that is 1 % apart, and marks one that is 10 % apart", () => {
    const base = { ...sharedLaptop, ram_bytes: 100 * GIB };
    expect(machineDifferences(literal, base, { ...base, ram_bytes: 101 * GIB }).kind).toBe("same");
    expect(machineDifferences(literal, base, { ...base, ram_bytes: 110 * GIB }).kind).toBe("setup");
  });

  test("leaves a kind of memory that is unknown out of the comparison", () => {
    expect(machineDifferences(literal, sharedLaptop, { ...sharedLaptop, memory_kind: "unknown" }).kind).toBe("same");
  });

  test("never compares the driver", () => {
    expect(machineDifferences(literal, sharedLaptop, { ...sharedLaptop, driver_version: "601.00" })).toEqual({
      kind: "same",
      differences: [],
      incomplete: false,
    });
  });

  test("compares one older run and one new run on the values that both hold, and says it is incomplete", () => {
    const result = machineDifferences(literal, oldMachine, { ...sharedLaptop });
    expect(result).toEqual({ kind: "same", differences: [], incomplete: true });
  });

  test("finds a different machine between two older runs with other GPUs, and says it is incomplete", () => {
    const result = machineDifferences(literal, oldMachine, { ...oldMachine, gpu: "Example GPU 8" });
    expect(result.kind).toBe("machine");
    expect(result.incomplete).toBe(true);
  });

  test("finds the same machine when one run has no maker and the product is the same", () => {
    const result = machineDifferences(literal, sharedLaptop, { ...sharedLaptop, maker: "" });
    expect(result).toEqual({ kind: "same", differences: [], incomplete: false });
  });

  test("compares no WSL2 mark when one run holds none", () => {
    const noMark: BenchMachine = { ...sharedLaptop };
    delete (noMark as { wsl2?: boolean }).wsl2;
    expect(machineDifferences(literal, { ...sharedLaptop, wsl2: true }, noMark)).toEqual({
      kind: "same",
      differences: [],
      incomplete: false,
    });
  });

  test("ignores a GPU memory that is less than 2 % apart, and marks one that is more", () => {
    const base = { ...sharedLaptop, gpu_memory_share_bytes: 100 * GIB };
    expect(machineDifferences(literal, base, { ...base, gpu_memory_share_bytes: 99 * GIB }).kind).toBe("same");
    const apart = machineDifferences(literal, base, { ...base, gpu_memory_share_bytes: 97 * GIB });
    expect(apart.kind).toBe("setup");
    expect(apart.differences.map((d) => d.label)).toEqual(["GPU memory"]);
  });

  test("finds a different setup, and no other device, for a WSL2 run with no maker and no product against a Windows run", () => {
    const wsl2 = { ...sharedLaptop, maker: "", product: "", os: "linux", wsl2: true };
    const result = machineDifferences(literal, wsl2, sharedLaptop);
    expect(result.kind).toBe("setup");
    expect(result.differences).toEqual([
      { label: "System", first: "Linux under WSL2, Arm64", second: "Windows, Arm64" },
    ]);
    expect(result.incomplete).toBe(false);
  });
});

describe("choiceLabel", () => {
  const morning = benchSummaryOf(fakeBenchRun({ id: "b-20260102-090000-0a0b0c0d", started_at: "2026-01-02T09:00:00Z" }));
  const later = benchSummaryOf(fakeBenchRun({ id: "b-20260102-090107-0a0b0c0e", started_at: "2026-01-02T09:01:07Z" }));

  test("starts with the start of the run to the second, then the model, the engine and the ID", () => {
    const label = choiceLabel(literal, morning);
    expect(label).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{4}, \d{2}:\d{2}:\d{2} · /);
    const parts = label.split(" · ");
    expect(parts.slice(1)).toEqual([
      morning.target.model_name || morning.target.model,
      engineText(morning.target),
      morning.id,
    ]);
  });

  test("tells two runs of one day and one model apart in the part that a narrow select shows", () => {
    // A select at 360 px shows about 30 characters. The time ends at character 21.
    const shown = (label: string): string => label.slice(0, 21);
    expect(morning.target).toEqual(later.target);
    expect(shown(choiceLabel(literal, morning))).not.toBe(shown(choiceLabel(literal, later)));
  });

  test("says that the time is not known for a start that cannot be read", () => {
    const label = choiceLabel(literal, { ...morning, started_at: "not a time" });
    expect(label.startsWith(`${literal("reading.none")} · `)).toBe(true);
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
