// The arithmetic of the plate: where each segment lies on the bar, what is
// free, and where the ruler ticks go. It has no React in it, so the tests can
// check it directly.

/**
 * How a segment is drawn. "solid" is memory in use by one thing. "reserved"
 * is hatched and "locked" is cross-hatched (docs/brand.md 3.3). "other" is
 * dotted: memory that a process outside Spork holds.
 */
export type PlateFill = "solid" | "reserved" | "locked" | "other";

/** One thing that uses part of a limit. */
export interface PlateSegment {
  readonly id: string;
  /** The name in the legend. */
  readonly label: string;
  /** The amount, in bytes. Null means that it is not read yet. */
  readonly bytes: number | null;
  readonly fill?: PlateFill;
}

/** A segment with its place on the bar. */
export interface PlacedSegment extends PlateSegment {
  /**
   * The amount that counts, in bytes. It is null for a reading that is
   * missing or cannot be right: a negative number, or one that is not finite.
   */
  readonly bytes: number | null;
  readonly fill: PlateFill;
  /** The left edge, in percent of the bar. */
  readonly start: number;
  /** The width, in percent of the bar. A segment past the limit is cut. */
  readonly width: number;
  /** Solid segments alternate between two inks, so neighbours stay apart. */
  readonly alternate: boolean;
}

/** The layout of one bar. */
export interface PlateLayout {
  readonly segments: readonly PlacedSegment[];
  /** The sum of the amounts that have a reading, in bytes. */
  readonly used: number;
  /**
   * True when a segment has no reading. The sum is then a part of the truth:
   * `used` and `over` are the least they can be, and `free` is the most.
   */
  readonly partial: boolean;
  /** What is left under the limit, in bytes. Never negative. */
  readonly free: number;
  /** How far the sum is past the limit, in bytes. Zero when it fits. */
  readonly over: number;
}

function reading(bytes: number | null): number | null {
  return bytes !== null && Number.isFinite(bytes) && bytes >= 0 ? bytes : null;
}

/**
 * Places the segments on a bar that stands for the limit, in the given order
 * and to scale. The bar never shows more than the limit: a segment that
 * passes it is cut there, and `over` tells by how much the sum passes.
 *
 * A segment without a reading takes no room, and the layout says that the
 * sum is partial. A limit that is not a positive number gives every segment
 * zero width.
 */
export function layoutPlate(limit: number, segments: readonly PlateSegment[]): PlateLayout {
  const valid = Number.isFinite(limit) && limit > 0;
  let used = 0;
  let solids = 0;
  let partial = false;
  const placed = segments.map((segment): PlacedSegment => {
    const bytes = reading(segment.bytes);
    const amount = bytes ?? 0;
    partial ||= bytes === null;
    const fill = segment.fill ?? "solid";
    const start = valid ? Math.min(100, (used / limit) * 100) : 0;
    const end = valid ? Math.min(100, ((used + amount) / limit) * 100) : 0;
    used += amount;
    const width = end - start;
    const alternate = fill === "solid" && solids % 2 === 1;
    // A segment without width is not drawn, so it does not take a turn.
    if (fill === "solid" && width > 0) {
      solids += 1;
    }
    return { ...segment, bytes, fill, start, width, alternate };
  });
  return {
    segments: placed,
    used,
    partial,
    free: valid ? Math.max(0, limit - used) : 0,
    over: valid ? Math.max(0, used - limit) : 0,
  };
}

/** One tick of the ruler under the bar. */
export interface PlateTick {
  /** The position, in percent of the bar. */
  readonly at: number;
  /** Every fourth tick is longer. */
  readonly major: boolean;
}

/**
 * Returns the ruler ticks for a limit. The step is a power of two (memory
 * sizes are), chosen so the bar gets at most `maxTicks` steps: a bar of
 * 64 GB has a tick at every 4 GB. The two ends of the bar carry numbers, not
 * ticks.
 */
export function plateTicks(limit: number, maxTicks = 16): PlateTick[] {
  if (!Number.isFinite(limit) || limit <= 0 || maxTicks < 1) {
    return [];
  }
  const step = 2 ** Math.ceil(Math.log2(limit / maxTicks));
  // No step that the loop below can count with: no ticks.
  if (!Number.isFinite(step) || step <= 0) {
    return [];
  }
  const ticks: PlateTick[] = [];
  for (let k = 1; k * step < limit; k += 1) {
    ticks.push({ at: ((k * step) / limit) * 100, major: k % 4 === 0 });
  }
  return ticks;
}
