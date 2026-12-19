import { describe, expect, test } from "vitest";

import { layoutPlate, plateTicks, type PlateSegment } from "./plateLayout";

const model: PlateSegment = { id: "a", label: "sample-chat-12b", bytes: 16 };
const second: PlateSegment = { id: "b", label: "sample-code-7b", bytes: 8 };
const reserved: PlateSegment = { id: "r", label: "Reserved for context", bytes: 8, fill: "reserved" };

describe("layoutPlate", () => {
  test("places the segments in order and to scale", () => {
    const layout = layoutPlate(64, [model, second, reserved]);
    expect(layout.segments.map((segment) => [segment.start, segment.width])).toEqual([
      [0, 25],
      [25, 12.5],
      [37.5, 12.5],
    ]);
    expect(layout.used).toBe(32);
    expect(layout.free).toBe(32);
    expect(layout.over).toBe(0);
  });

  test("leaves the bar empty when nothing uses the limit", () => {
    const layout = layoutPlate(64, []);
    expect(layout.segments).toEqual([]);
    expect(layout).toMatchObject({ used: 0, free: 64, over: 0, partial: false });
  });

  test("fills the bar exactly at the limit", () => {
    const layout = layoutPlate(24, [model, second]);
    expect(layout).toMatchObject({ used: 24, free: 0, over: 0 });
    const last = layout.segments[1];
    expect((last?.start ?? 0) + (last?.width ?? 0)).toBeCloseTo(100, 10);
  });

  test("cuts a segment at the limit and reports how far the sum is over", () => {
    const layout = layoutPlate(20, [model, second]);
    expect(layout.segments.map((segment) => [segment.start, segment.width])).toEqual([
      [0, 80],
      [80, 20],
    ]);
    expect(layout.used).toBe(24);
    expect(layout.free).toBe(0);
    expect(layout.over).toBe(4);
  });

  test("gives no width to a segment that starts past the limit", () => {
    const layout = layoutPlate(16, [model, second, reserved]);
    expect(layout.segments.map((segment) => segment.width)).toEqual([100, 0, 0]);
    expect(layout.over).toBe(16);
  });

  test("never lets the widths add up to more than the bar", () => {
    for (const limit of [1, 7.5, 16, 24, 64, 96]) {
      const layout = layoutPlate(limit, [model, second, reserved]);
      const total = layout.segments.reduce((sum, segment) => sum + segment.width, 0);
      expect(total).toBeLessThanOrEqual(100 + 1e-9);
      for (const segment of layout.segments) {
        expect(segment.start).toBeGreaterThanOrEqual(0);
        expect(segment.width).toBeGreaterThanOrEqual(0);
        expect(segment.start + segment.width).toBeLessThanOrEqual(100 + 1e-9);
      }
    }
  });

  test("keeps used, free and over consistent", () => {
    for (const limit of [8, 24, 32, 64]) {
      const layout = layoutPlate(limit, [model, second, reserved]);
      expect(layout.used - layout.over + layout.free).toBeCloseTo(limit, 10);
      expect(layout.free === 0 || layout.over === 0).toBe(true);
    }
  });

  test.each([null, Number.NaN, -3, Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY])(
    "gives an amount of %s no reading and no room, and says that the sum is partial",
    (bytes) => {
      const layout = layoutPlate(64, [{ id: "x", label: "Broken", bytes }, second]);
      expect(layout.segments[0]).toMatchObject({ bytes: null, start: 0, width: 0 });
      expect(layout.segments[1]).toMatchObject({ bytes: 8, start: 0, width: 12.5 });
      expect(layout).toMatchObject({ used: 8, free: 56, over: 0, partial: true });
    },
  );

  test("keeps an amount of zero a reading", () => {
    const layout = layoutPlate(64, [{ id: "z", label: "sample-empty", bytes: 0 }, second]);
    expect(layout.segments[0]).toMatchObject({ bytes: 0, width: 0 });
    expect(layout.partial).toBe(false);
  });

  test("says that the sum is whole when every amount has a reading", () => {
    expect(layoutPlate(64, [model, second, reserved]).partial).toBe(false);
    expect(layoutPlate(64, []).partial).toBe(false);
  });

  test("gives a segment without a reading no turn in the two inks", () => {
    // The two segments around it are neighbours on the bar, so they must not
    // share an ink.
    const layout = layoutPlate(64, [model, { id: "x", label: "Broken", bytes: null }, second]);
    expect(layout.segments.map((segment) => segment.width > 0)).toEqual([true, false, true]);
    expect(layout.segments[0]?.alternate).toBe(false);
    expect(layout.segments[2]?.alternate).toBe(true);
  });

  test.each([0, -1, Number.NaN, Number.POSITIVE_INFINITY])(
    "draws nothing for a limit of %s",
    (limit) => {
      const layout = layoutPlate(limit, [model]);
      expect(layout.segments[0]).toMatchObject({ start: 0, width: 0 });
      expect(layout.free).toBe(0);
      expect(layout.over).toBe(0);
      expect(layout.used).toBe(16);
    },
  );

  test("draws a segment solid unless it says otherwise", () => {
    const layout = layoutPlate(64, [model, reserved]);
    expect(layout.segments.map((segment) => segment.fill)).toEqual(["solid", "reserved"]);
  });

  test("alternates the ink of solid neighbours, and of nothing else", () => {
    const layout = layoutPlate(96, [
      model,
      second,
      reserved,
      { id: "c", label: "sample-vision-4b", bytes: 4 },
      { id: "o", label: "Other programs", bytes: 4, fill: "other" },
      { id: "d", label: "sample-embed-small", bytes: 1 },
    ]);
    expect(layout.segments.map((segment) => segment.alternate)).toEqual([
      false,
      true,
      false,
      false,
      false,
      true,
    ]);
  });

  test("gives no turn to a solid segment that is not drawn", () => {
    // The middle segment has no amount. The two around it are neighbours on
    // the bar, so they must not share an ink.
    const layout = layoutPlate(64, [
      model,
      { id: "z", label: "sample-empty", bytes: 0 },
      second,
    ]);
    expect(layout.segments.map((segment) => segment.width > 0)).toEqual([true, false, true]);
    expect(layout.segments[0]?.alternate).toBe(false);
    expect(layout.segments[2]?.alternate).toBe(true);
  });
});

describe("plateTicks", () => {
  test("puts the ticks of a limit in bytes at whole GB", () => {
    const GB = 2 ** 30;
    // 64 GB: a tick at every 4 GB.
    expect(plateTicks(64 * GB).map((tick) => (tick.at / 100) * 64)).toEqual([
      4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 44, 48, 52, 56, 60,
    ]);
    // A limit that is not a round number: a tick at every 8 GB, up to the limit.
    const share = 95.4 * GB;
    expect(plateTicks(share).map((tick) => Math.round((tick.at / 100) * share) / GB)).toEqual([
      8, 16, 24, 32, 40, 48, 56, 64, 72, 80, 88,
    ]);
  });

  test.each([
    [8, 0.5],
    [16, 1],
    [24, 2],
    [32, 2],
    [64, 4],
    [96, 8],
    [128, 8],
  ])("steps a limit of %s by %s", (limit, step) => {
    const ticks = plateTicks(limit);
    expect(ticks[0]?.at).toBeCloseTo((step / limit) * 100, 10);
    expect(ticks.length).toBe(Math.ceil(limit / step) - 1);
  });

  test("uses at most the given number of steps", () => {
    for (const limit of [1, 3, 7.5, 12, 16, 20, 24, 48, 64, 96, 128, 256, 1000]) {
      for (const maxTicks of [4, 8, 16]) {
        const ticks = plateTicks(limit, maxTicks);
        expect(ticks.length, `${limit} with ${maxTicks}`).toBeLessThanOrEqual(maxTicks);
      }
    }
  });

  test("keeps every tick inside the bar, in rising order", () => {
    const ticks = plateTicks(96);
    let previous = 0;
    for (const tick of ticks) {
      expect(tick.at).toBeGreaterThan(previous);
      expect(tick.at).toBeLessThan(100);
      previous = tick.at;
    }
  });

  test("makes every fourth tick a long one", () => {
    const ticks = plateTicks(64);
    expect(ticks.map((tick) => tick.major)).toEqual(
      ticks.map((_tick, index) => (index + 1) % 4 === 0),
    );
    expect(ticks.filter((tick) => tick.major).map((tick) => tick.at)).toEqual([25, 50, 75]);
  });

  test.each([0, -8, Number.NaN, Number.POSITIVE_INFINITY])("has no ticks for a limit of %s", (limit) => {
    expect(plateTicks(limit)).toEqual([]);
  });

  test("has no ticks when no steps are allowed", () => {
    expect(plateTicks(64, 0)).toEqual([]);
  });

  test.each([Number.POSITIVE_INFINITY, Number.NaN])(
    "ends, without ticks, for a count of steps of %s",
    (maxTicks) => {
      expect(plateTicks(64, maxTicks)).toEqual([]);
    },
  );
});
