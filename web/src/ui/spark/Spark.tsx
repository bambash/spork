import { cx } from "../cx";
import { sparkPath, type SparkPoint } from "./sparkLine";
import styles from "./Spark.module.css";

/** The width of the drawing, in SVG units. The style sheet sets its size on the page. */
export const SPARK_WIDTH = 120;
/** The height of the drawing, in SVG units. */
export const SPARK_HEIGHT = 24;

/** Props of the history line. */
export interface SparkProps {
  /** The samples, oldest first. */
  readonly points: readonly SparkPoint[];
  /** The time at the left edge, in milliseconds. */
  readonly start: number;
  /** The time at the right edge, in milliseconds. */
  readonly end: number;
  /** The value at the top edge. Null draws no line. */
  readonly top: number | null;
  /** Two samples further apart than this, in milliseconds, are not joined. */
  readonly maxGapMs: number;
  readonly className?: string | undefined;
}

/**
 * A short history line, drawn like print (docs/brand.md 3.3): one ink line
 * over a ruled base, with no fill and no axis. A missing reading leaves a
 * gap. The drawing is hidden from a screen reader: the caller says the range
 * of the line in words.
 */
export function Spark({ points, start, end, top, maxGapMs, className }: SparkProps) {
  const d =
    top === null
      ? ""
      : sparkPath(points, { width: SPARK_WIDTH, height: SPARK_HEIGHT, start, end, top, maxGapMs });
  return (
    <svg
      className={cx(styles.spark, className)}
      viewBox={`0 0 ${SPARK_WIDTH} ${SPARK_HEIGHT}`}
      preserveAspectRatio="none"
      aria-hidden="true"
      focusable="false"
    >
      <line
        className={styles.base}
        x1={0}
        y1={SPARK_HEIGHT - 0.5}
        x2={SPARK_WIDTH}
        y2={SPARK_HEIGHT - 0.5}
        vectorEffect="non-scaling-stroke"
      />
      {d === "" ? null : <path className={styles.line} d={d} vectorEffect="non-scaling-stroke" />}
    </svg>
  );
}
