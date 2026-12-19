import { describe, expect, test } from "vitest";

import { sparkPath, sparkRange, sparkTop, type SparkOptions } from "./sparkLine";

const box: SparkOptions = { width: 120, height: 24, start: 0, end: 120_000, top: 100, maxGapMs: 6000 };

// A sample at the given second, with a reading or null.
const p = (seconds: number, value: number | null) => ({ at: seconds * 1000, value });

describe("sparkPath", () => {
  test("draws a run to scale", () => {
    expect(sparkPath([p(0, 0), p(2, 50), p(4, 100)], box)).toBe("M0 23L2 12L4 1");
  });

  test("leaves a gap at a sample without a reading", () => {
    expect(sparkPath([p(0, 100), p(2, 100), p(4, null), p(6, 0), p(8, 0)], box)).toBe("M0 1L2 1M6 23L8 23");
  });

  test("leaves a gap where samples are further apart than maxGapMs", () => {
    expect(sparkPath([p(0, 50), p(2, 50), p(10, 50), p(12, 50)], box)).toBe("M0 12L2 12M10 12L12 12");
  });

  test("draws a lone reading as a short dash", () => {
    expect(sparkPath([p(60, 25)], box)).toBe("M59 17.5H61");
  });

  test("clamps a value to the edges", () => {
    expect(sparkPath([p(0, 150), p(2, -10)], box)).toBe("M0 1L2 23");
  });

  test("leaves out samples outside the span and values that are not finite", () => {
    expect(sparkPath([p(-2, 50), p(0, Number.NaN), p(2, 50), p(4, 50), p(130, 50)], box)).toBe("M2 12L4 12");
  });

  test("draws nothing without a span, a top or a sample", () => {
    expect(sparkPath([p(0, 50)], { ...box, end: 0 })).toBe("");
    expect(sparkPath([p(0, 50)], { ...box, top: 0 })).toBe("");
    expect(sparkPath([], box)).toBe("");
  });
});

describe("sparkTop", () => {
  test("uses the fixed top when it is given", () => {
    expect(sparkTop([p(0, 40)], 100)).toBe(100);
  });

  test("uses the highest reading, skipping the gaps", () => {
    expect(sparkTop([p(0, 40), p(2, null), p(4, 55.5)])).toBe(55.5);
  });

  test("returns null without a reading", () => {
    expect(sparkTop([p(0, null)])).toBeNull();
  });

  test("returns 1 when the highest reading is not above zero", () => {
    expect(sparkTop([p(0, 0)])).toBe(1);
  });
});

describe("sparkRange", () => {
  test("returns the lowest and the highest finite reading", () => {
    expect(sparkRange([p(0, 40), p(2, null), p(4, 55.5), p(6, Number.NaN)])).toEqual({ low: 40, high: 55.5 });
  });

  test("returns null without a reading", () => {
    expect(sparkRange([p(0, null)])).toBeNull();
  });
});
