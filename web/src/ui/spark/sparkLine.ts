// The arithmetic of a history line: where each sample lies in the box, where
// the line breaks, and the scale and the range of the readings. It has no
// React in it, so the tests can check it directly.

/** One sample of a history line. */
export interface SparkPoint {
  /** The time of the sample, in milliseconds since the epoch. */
  readonly at: number;
  /** The reading. Null means that there is none. */
  readonly value: number | null;
}

/** Where and how a line is drawn. */
export interface SparkOptions {
  /** The width of the box, in SVG units. */
  readonly width: number;
  /** The height of the box, in SVG units. */
  readonly height: number;
  /** The time at the left edge, in milliseconds. */
  readonly start: number;
  /** The time at the right edge, in milliseconds. */
  readonly end: number;
  /** The value at the top edge. The bottom edge is zero. */
  readonly top: number;
  /** Two samples further apart than this, in milliseconds, are not joined. */
  readonly maxGapMs: number;
}

// The line keeps this far from the top and the bottom edge, in SVG units, so
// its stroke is not cut.
const PAD = 1;

// Two decimals are finer than a pixel, and keep the path short.
function round(value: number): number {
  return Math.round(value * 100) / 100;
}

/**
 * Returns the SVG path data of the line: one subpath for each run of
 * readings. A sample without a reading, a sample outside the time span, and
 * a time gap longer than maxGapMs end a run, so the line shows a gap there
 * and never a made-up value. A run of one reading is a short dash, so a
 * lone reading still shows. A value is clamped to the range from zero to
 * top. It returns "" when nothing can be drawn.
 */
export function sparkPath(points: readonly SparkPoint[], options: SparkOptions): string {
  const { width, height, start, end, top, maxGapMs } = options;
  const span = end - start;
  if (!(span > 0) || !(top > 0) || !Number.isFinite(top)) {
    return "";
  }
  const parts: string[] = [];
  let run: [number, number][] = [];
  const flush = (): void => {
    const first = run[0];
    if (run.length === 1 && first) {
      const [x, y] = first;
      parts.push(`M${round(x - 1)} ${round(y)}H${round(x + 1)}`);
    } else if (run.length > 1) {
      parts.push(run.map(([x, y], index) => `${index === 0 ? "M" : "L"}${round(x)} ${round(y)}`).join(""));
    }
    run = [];
  };
  let lastAt = -Infinity;
  for (const point of points) {
    const value = point.value;
    const inSpan = Number.isFinite(point.at) && point.at >= start && point.at <= end;
    const reading = value !== null && Number.isFinite(value) && inSpan;
    if (!reading || point.at - lastAt > maxGapMs) {
      flush();
    }
    lastAt = point.at;
    if (reading) {
      const fraction = Math.min(1, Math.max(0, value / top));
      const x = ((point.at - start) / span) * width;
      const y = PAD + (1 - fraction) * (height - 2 * PAD);
      run.push([x, y]);
    }
  }
  flush();
  return parts.join("");
}

/**
 * Returns the value at the top of the line: `fixed` when it is given, as
 * 100 for a percentage, else the highest reading. It returns 1 when the
 * highest reading is not above zero, so the line lies on the bottom edge,
 * and null when no point has a reading.
 */
export function sparkTop(points: readonly SparkPoint[], fixed?: number): number | null {
  if (fixed !== undefined) {
    return fixed;
  }
  const range = sparkRange(points);
  if (range === null) {
    return null;
  }
  return range.high > 0 ? range.high : 1;
}

/** The lowest and the highest reading of a line. */
export interface SparkRange {
  readonly low: number;
  readonly high: number;
}

/** Returns the lowest and the highest finite reading, or null when there is none. */
export function sparkRange(points: readonly SparkPoint[]): SparkRange | null {
  let low = Infinity;
  let high = -Infinity;
  for (const point of points) {
    if (point.value !== null && Number.isFinite(point.value)) {
      low = Math.min(low, point.value);
      high = Math.max(high, point.value);
    }
  }
  return low <= high ? { low, high } : null;
}
