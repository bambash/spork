import { describe, expect, test } from "vitest";

import { fakeVitals } from "../test/fakeDaemon";
import {
  appendSample,
  commitCharge,
  gpuMemory,
  isStaleSince,
  onLinux,
  seriesOf,
  usedOf,
  VITALS_MAX_GAP_MS,
  windowsRam,
} from "./vitalsData";

const GIB = 2 ** 30;

describe("appendSample", () => {
  test("adds a newer sample at the end", () => {
    const s0 = fakeVitals();
    const s1 = fakeVitals({ at: "2026-01-01T00:10:02Z" });
    expect(appendSample([s0], s1)).toEqual([s0, s1]);
    expect(appendSample([], s0)).toEqual([s0]);
  });

  test("keeps the same history for a sample that is not newer or has no time", () => {
    const history = [fakeVitals()];
    expect(appendSample(history, fakeVitals())).toBe(history);
    expect(appendSample(history, fakeVitals({ at: "2026-01-01T00:09:59Z" }))).toBe(history);
    expect(appendSample(history, fakeVitals({ at: "not a time" }))).toBe(history);
  });

  test("drops the samples older than the window", () => {
    const old = fakeVitals({ at: "2026-01-01T00:00:00Z" });
    const kept = fakeVitals({ at: "2026-01-01T00:09:00Z" });
    const latest = fakeVitals({ at: "2026-01-01T00:10:01Z" });
    expect(appendSample([old, kept], latest)).toEqual([kept, latest]);
  });
});

describe("seriesOf", () => {
  test("maps the time and the value of each sample", () => {
    const samples = [fakeVitals(), fakeVitals({ at: "2026-01-01T00:10:02Z", cpu_use_percent: null })];
    expect(seriesOf(samples, (sample) => sample.cpu_use_percent)).toEqual([
      { at: Date.parse("2026-01-01T00:10:00Z"), value: 22 },
      { at: Date.parse("2026-01-01T00:10:02Z"), value: null },
    ]);
  });
});

describe("the plate readings", () => {
  test("gpuMemory reads the used memory against the total", () => {
    expect(gpuMemory(fakeVitals())).toEqual({ used: 12 * GIB, total: 64 * GIB });
    expect(gpuMemory(null)).toBeNull();
    expect(gpuMemory(fakeVitals({ gpu: { ...fakeVitals().gpu, memory_used_bytes: null } }))).toBeNull();
    expect(gpuMemory(fakeVitals({ gpu: { ...fakeVitals().gpu, memory_total_bytes: 0 } }))).toBeNull();
  });

  test("windowsRam is the total less what is available", () => {
    expect(windowsRam(fakeVitals())).toEqual({ used: 12 * GIB, total: 32 * GIB });
    expect(windowsRam(fakeVitals({ memory: { ...fakeVitals().memory, available_bytes: null } }))).toBeNull();
    expect(windowsRam(fakeVitals({ memory: { ...fakeVitals().memory, available_bytes: 40 * GIB } }))).toBeNull();
  });

  test("commitCharge reads the charge against the limit", () => {
    expect(commitCharge(fakeVitals())).toEqual({ used: 18 * GIB, total: 40 * GIB });
    expect(commitCharge(fakeVitals({ memory: { ...fakeVitals().memory, commit_limit_bytes: null } }))).toBeNull();
  });

  test("usedOf refuses a negative use", () => {
    expect(usedOf(-1, 10)).toBeNull();
    expect(usedOf(0, 10)).toEqual({ used: 0, total: 10 });
  });
});

describe("isStaleSince", () => {
  // Both times are on the browser's clock. The daemon's clock is not read here.
  const arrived = 5_000;

  test("a sample that arrived within the gap is current", () => {
    expect(isStaleSince(arrived, arrived)).toBe(false);
    expect(isStaleSince(arrived, arrived + VITALS_MAX_GAP_MS)).toBe(false);
  });

  test("a sample that arrived longer ago than the gap is stale", () => {
    expect(isStaleSince(arrived, arrived + VITALS_MAX_GAP_MS + 1)).toBe(true);
  });
});

describe("onLinux", () => {
  test("is true when a sample names Linux, and false for a sample with no system", () => {
    const linux = fakeVitals({ memory: { ...fakeVitals().memory, system: "linux" } });
    expect(onLinux([])).toBe(false);
    expect(onLinux([fakeVitals()])).toBe(false);
    expect(onLinux([fakeVitals(), linux])).toBe(true);
    expect(onLinux([linux, fakeVitals()])).toBe(true);
  });
});
