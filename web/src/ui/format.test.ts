import { describe, expect, test } from "vitest";

import { translate, type Translate } from "../strings";
import { formatAmount, formatBytes, formatDate, formatPercent, sizeText, wholePercent } from "./format";

const MB = 2 ** 20;
const GB = 2 ** 30;

const t: Translate = (key, vars) => translate(key, false, vars);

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
  test.each([
    [0, "0", "MB"],
    [0.5 * MB, "1", "MB"],
    [0.95 * MB, "1", "MB"],
    [310 * MB, "310", "MB"],
    [999.95 * MB, "1,000", "MB"],
    [1023 * MB, "1,023", "MB"],
    [GB, "1", "GB"],
    [1.04 * GB, "1", "GB"],
    [1.5 * GB, "1.5", "GB"],
    [19.6 * GB, "19.6", "GB"],
    [96 * GB, "96", "GB"],
    [999.95 * GB, "1,000", "GB"],
    [12345 * GB, "12,345", "GB"],
  ])("writes %s bytes as %s %s", (bytes, amount, unit) => {
    expect(formatBytes(bytes)).toEqual({ amount, unit });
  });

  test.each([
    [310.4 * MB, "310"],
    [310.5 * MB, "311"],
    [1.5 * MB, "2"],
    [1023.4 * MB, "1,023"],
  ])("writes %s bytes as %s MB: an amount in MB has no decimal", (bytes, amount) => {
    expect(formatBytes(bytes)).toEqual({ amount, unit: "MB" });
  });

  test.each([1, 4096, 0.04 * MB, 0.49 * MB])(
    "writes %s bytes as less than 1 MB, never as zero",
    (bytes) => {
      expect(formatBytes(bytes)).toEqual({ amount: "<1", unit: "MB" });
    },
  );

  test("counts in units of 2^10 bytes, as Windows does", () => {
    // A size that is 17.2 GB in units of 1000 bytes.
    expect(formatBytes(17_179_869_184)).toEqual({ amount: "16", unit: "GB" });
    expect(formatBytes(524_288_000)).toEqual({ amount: "500", unit: "MB" });
  });

  test.each([1023.5 * MB, 1023.95 * MB, GB - 1])(
    "writes %s bytes as 1 GB, because 1,024 MB is not a size anyone reads",
    (bytes) => {
      expect(formatBytes(bytes)).toEqual({ amount: "1", unit: "GB" });
    },
  );

  test.each([-1, -GB, Number.NaN, Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY])(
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
