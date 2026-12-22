import { describe, expect, test } from "vitest";

import { fakeUsageHour } from "../../test/fakeDaemon";
import {
  formatSpeed,
  apiKey,
  byModel,
  cacheShare,
  formatRequestTime,
  shareOf,
  spanStart,
  totalsOf,
} from "./usageData";

describe("spanStart", () => {
  const now = new Date(2026, 0, 10, 15, 30);
  test.each([
    ["today", new Date(2026, 0, 10)],
    ["week", new Date(2026, 0, 4)],
    ["month", new Date(2025, 11, 12)],
  ] as const)("%s starts at local midnight of the right day", (span, want) => {
    expect(spanStart(span, now)).toEqual(want);
  });
});

describe("totals", () => {
  test("totalsOf sums the hours", () => {
    const hours = [fakeUsageHour(), fakeUsageHour({ hour: "2026-01-01T01:00:00Z", model: "other-chat" })];
    expect(totalsOf(hours)).toEqual({ requests: 8, errors: 2, prompt: 960, cached: 480, output: 240 });
  });

  test("totalsOf of no hours is zero", () => {
    expect(totalsOf([])).toEqual({ requests: 0, errors: 0, prompt: 0, cached: 0, output: 0 });
  });
});

describe("byModel", () => {
  test("merges the hours of a model and orders by tokens, then by name", () => {
    const rows = byModel([
      fakeUsageHour({ hour: "2026-01-01T00:00:00Z", model: "zeta", prompt_tokens: 10, output_tokens: 10 }),
      fakeUsageHour({ hour: "2026-01-01T01:00:00Z", model: "zeta", prompt_tokens: 10, output_tokens: 10 }),
      fakeUsageHour({ model: "alpha", prompt_tokens: 20, output_tokens: 0 }),
      fakeUsageHour({ model: "beta", prompt_tokens: 20, output_tokens: 0 }),
      fakeUsageHour({ model: "big", prompt_tokens: 500, output_tokens: 0 }),
    ]);
    expect(rows.map((row) => row.model)).toEqual(["big", "zeta", "alpha", "beta"]);
    expect(rows[1]?.prompt).toBe(20);
    expect(rows[1]?.output).toBe(20);
  });
});

describe("shares", () => {
  test("cacheShare is null without prompt tokens and a share otherwise", () => {
    expect(cacheShare(0, 0)).toBeNull();
    expect(cacheShare(240, 480)).toBe(0.5);
  });

  test("shareOf is 0 when the whole is 0", () => {
    expect(shareOf(1, 0)).toBe(0);
    expect(shareOf(1, 4)).toBe(0.25);
  });
});

describe("labels", () => {
  test("apiKey names each API and falls back to other", () => {
    expect(apiKey("openai_chat")).toBe("usage.api.openaiChat");
    expect(apiKey("openai_completions")).toBe("usage.api.openaiCompletions");
    expect(apiKey("anthropic_messages")).toBe("usage.api.anthropicMessages");
    expect(apiKey("other")).toBe("usage.api.other");
    expect(apiKey("something_new")).toBe("usage.api.other");
  });

  test("formatRequestTime returns null for a time that cannot be read", () => {
    expect(formatRequestTime("nope")).toBeNull();
    expect(formatRequestTime("2026-01-01T00:09:00Z")).not.toBeNull();
  });
});

describe("formatSpeed", () => {
  test.each([
    [7.44, "7.4"],
    [9.96, "10"],
    [45.3, "45"],
    [129.8, "130"],
    [1233.5, "1,234"],
    [0.01, "<0.1"],
  ])("formats %s as %s", (value, text) => {
    expect(formatSpeed(value)).toBe(text);
  });
});
