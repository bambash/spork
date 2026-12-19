import { describe, expect, test } from "vitest";

// The cases of a size. The test of the Go formatter, internal/units, reads
// the same file, so the command line and the workbench write a size the same
// way. Neither test holds a case of its own.
import sizes from "../../../internal/units/testdata/sizes.json";
import { translate, type Translate } from "../strings";
import { formatAmount, formatBytes, formatDate, formatPercent, sizeText, wholePercent } from "./format";

const MB = 2 ** 20;
const GB = 2 ** 30;

const t: Translate = (key, vars) => translate(key, false, vars);

// JavaScript does not hold every whole number above 2^53, so the file marks a
// count above 2^53 for Go only.
const shared = sizes.filter((size) => !size.go_only);

describe("formatAmount", () => {
  test.each([
    [0, "0"],
    [8, "8"],
    [8.04, "8"],
    [19.6, "19.6"],
    [19.64, "19.6"],
    [19.65, "19.7"],
    [2.9000000000000004, "2.9"],
    [0.05, "0.1"],
    [0.94, "0.9"],
    [0.95, "1"],
    [999.94, "999.9"],
    [999.95, "1,000"],
    [1023, "1,023"],
    [1023.94, "1,023.9"],
    [1023.95, "1,024"],
    [12345, "12,345"],
    [12345.67, "12,345.7"],
  ])("writes %s as %s", (value, text) => {
    expect(formatAmount(value)).toBe(text);
  });

  test.each([0.04, 0.049, 0.001, Number.MIN_VALUE])(
    "writes %s as less than a tenth, never as zero",
    (value) => {
      expect(formatAmount(value)).toBe("<0.1");
    },
  );
});

describe("formatBytes", () => {
  const shown = shared.filter((size) => size.amount !== null);
  const none = shared.filter((size) => size.amount === null);

  test("the cases of the file are found", () => {
    expect(shown.length).toBeGreaterThan(40);
    expect(none.length).toBeGreaterThan(0);
  });

  test.each(shown)("writes $bytes bytes as $amount $unit: $note", ({ bytes, amount, unit }) => {
    expect(formatBytes(bytes)).toEqual({ amount, unit });
  });

  test.each(none)("gives nothing for $bytes bytes: $note", ({ bytes }) => {
    expect(formatBytes(bytes)).toBeNull();
  });

  // These values are not counts, so the file cannot hold them.
  test.each([Number.NaN, Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY])(
    "gives nothing for %s bytes, because no size has that value",
    (bytes) => {
      expect(formatBytes(bytes)).toBeNull();
    },
  );
});

describe("sizeText", () => {
  test("joins the amount and its unit with a space that does not break", () => {
    expect(sizeText(t, 19.6 * GB)).toBe("19.6\u00a0GB");
    expect(sizeText(t, 310 * MB)).toBe("310\u00a0MB");
    expect(sizeText(t, 0)).toBe("0\u00a0MB");
    expect(sizeText(t, 1)).toBe("<1\u00a0MB");
  });

  test.each([null, undefined, -1, Number.NaN, Number.POSITIVE_INFINITY])(
    "gives no text for a size of %s",
    (bytes) => {
      expect(sizeText(t, bytes)).toBeNull();
    },
  );
});

describe("formatPercent", () => {
  test.each([
    [0, 0, "0%"],
    [0.004, 0, "0%"],
    [0.01, 1, "1%"],
    [0.29, 29, "29%"],
    [0.42, 42, "42%"],
    [0.57, 57, "57%"],
    [0.999, 99, "99%"],
    [1, 100, "100%"],
    [1.5, 100, "100%"],
    [-0.2, 0, "0%"],
    [Number.NaN, 0, "0%"],
    [Number.POSITIVE_INFINITY, 100, "100%"],
  ])("writes %s as %s percent", (fraction, whole, text) => {
    expect(wholePercent(fraction)).toBe(whole);
    expect(formatPercent(fraction)).toBe(text);
  });

  test("rounds down at every step, so work that is not done never reads as done", () => {
    for (let step = 0; step <= 100; step += 1) {
      expect(wholePercent(step / 100), `${step} of 100`).toBe(step);
    }
    expect(wholePercent(0.9999)).toBe(99);
  });
});

describe("formatDate", () => {
  test("writes the date in full", () => {
    expect(formatDate(new Date(2026, 2, 14))).toBe("March 14, 2026");
  });

  test("gives no text for a date that is not valid", () => {
    expect(formatDate(new Date("not a date"))).toBeNull();
  });
});
