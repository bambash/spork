import { cx } from "../../ui/cx";
import { wholePercent } from "../../ui/format";
import styles from "./RowProgress.module.css";

/** Props of the bar of a load in a row. */
export interface RowProgressProps {
  /** The name of the bar for a screen reader. */
  readonly label: string;
  /** The share of the load that is done, from 0 to 1, or null when the engine reports none. */
  readonly value: number | null;
}

/**
 * The bar of a load. Without a value it has no fill and no number, so it
 * makes no claim, and a screen reader hears no value.
 */
export function RowProgress({ label, value }: RowProgressProps) {
  const known = value !== null && Number.isFinite(value) && value >= 0;
  return (
    <div
      role="progressbar"
      aria-label={label}
      {...(known
        ? { "aria-valuemin": 0, "aria-valuemax": 100, "aria-valuenow": wholePercent(value) }
        : {})}
      className={styles.progress}
    >
      <div className={cx(styles.track, !known && styles.unknownTrack)}>
        {known ? <div className={styles.fill} style={{ width: `${Math.min(100, value * 100)}%` }} /> : null}
      </div>
    </div>
  );
}
