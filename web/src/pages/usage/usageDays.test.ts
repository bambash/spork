import { describe, expect, test } from "vitest";

import { fakeUsageHour } from "../../test/fakeDaemon";
import { dayStarts, floorToHour, formatCompact, outputByDay } from "./usageDays";

describe("floorToHour", () => {
  test("keeps a whole hour", () => {
    const at = Date.UTC(2026, 0, 2, 9, 0);
    expect(floorToHour(at)).toBe(at);
  });

  test("cuts 18:30 UTC down to 18:00", () => {
    expect(floorToHour(Date.UTC(2026, 0, 2, 18, 30))).toBe(Date.UTC(2026, 0, 2, 18, 0));
  });
});

describe("dayStarts", () => {
  test("gives the count of days, oldest first, with today last", () => {
    const now = new Date(2026, 2, 10, 15, 20);
    const starts = dayStarts(now, 7);
    expect(starts).toHaveLength(7);
    expect(starts.every((start, i) => i === 0 || start > (starts[i - 1] ?? 0))).toBe(true);
    expect(starts[6]).toBe(floorToHour(new Date(2026, 2, 10).getTime()));
    expect(starts[0]).toBe(floorToHour(new Date(2026, 2, 4).getTime()));
  });

  test("steps across a month end", () => {
    const starts = dayStarts(new Date(2026, 0, 2, 12), 4);
    expect(starts).toEqual([
      floorToHour(new Date(2025, 11, 30).getTime()),
      floorToHour(new Date(2025, 11, 31).getTime()),
      floorToHour(new Date(2026, 0, 1).getTime()),
      floorToHour(new Date(2026, 0, 2).getTime()),
    ]);
  });
});

describe("outputByDay", () => {
  const starts = [Date.UTC(2026, 0, 1, 0), Date.UTC(2026, 0, 2, 0), Date.UTC(2026, 0, 3, 0)];

  test("counts an hour that starts at a day's start for that day, and the hour before for the day before", () => {
    const hours = [
      fakeUsageHour({ hour: "2026-01-02T00:00:00Z", output_tokens: 10 }),
      fakeUsageHour({ hour: "2026-01-01T23:00:00Z", output_tokens: 7 }),
    ];
    const days = outputByDay(hours, starts);
    expect(days.map((day) => day.output)).toEqual([7, 10, 0]);
  });

  test("gives a day without hours zero", () => {
    const days = outputByDay([fakeUsageHour({ hour: "2026-01-01T05:00:00Z", output_tokens: 3 })], starts);
    expect(days[2]?.output).toBe(0);
  });

  test("adds the two models of one hour together", () => {
    const hours = [
      fakeUsageHour({ hour: "2026-01-02T05:00:00Z", model: "a", output_tokens: 4 }),
      fakeUsageHour({ hour: "2026-01-02T05:00:00Z", model: "b", output_tokens: 6 }),
    ];
    expect(outputByDay(hours, starts)[1]?.output).toBe(10);
  });

  test("leaves out an hour before the range", () => {
    const hours = [fakeUsageHour({ hour: "2025-12-31T23:00:00Z", output_tokens: 99 })];
    expect(outputByDay(hours, starts).map((day) => day.output)).toEqual([0, 0, 0]);
  });
});

describe("formatCompact", () => {
  test.each([
    [0, "0"],
    [999, "999"],
    [12_345, "12.3K"],
    [212_640, "213K"],
    [1_420_000, "1.42M"],
  ])("formats %i as %s", (value, text) => {
    expect(formatCompact(value)).toBe(text);
  });
});
