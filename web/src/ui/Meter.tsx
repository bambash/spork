import { useId, type ReactNode } from "react";

import { useT } from "../strings";
import { cx } from "./cx";
import { formatAmount, sizeText } from "./format";
import { IconCaution, IconFailure } from "./icons";
import styles from "./Meter.module.css";

/** Props of the meter. */
export interface MeterProps {
  /** What is measured. */
  readonly label: string;
  /** The value. Null means that it is not read yet. */
  readonly value: number | null;
  /** The reference the value is measured against. */
  readonly max: number;
  /**
   * The unit of both numbers, when they are not sizes: "W", "tok/s". Leave
   * it out for a size: the two numbers are then counts of bytes, and the
   * meter shows each one in MB or GB.
   */
  readonly unit?: string;
  /**
   * "caution" and "failure" add an icon beside the number, so the level never
   * depends on colour alone.
   */
  readonly tone?: "neutral" | "caution" | "failure";
  /** A short note under the bar. */
  readonly note?: ReactNode;
  readonly className?: string | undefined;
}

/** Returns how much of the bar is filled, from 0 to 100. */
export function meterFill(value: number, max: number): number {
  if (!Number.isFinite(value) || !Number.isFinite(max) || max <= 0) {
    return 0;
  }
  return Math.min(100, Math.max(0, (value / max) * 100));
}

/**
 * One value against one reference: "19.6 GB of 96 GB". Each number has its
 * unit (docs/brand.md section 2, rule 3).
 *
 * A value that is not read yet shows as such, with an empty dashed bar. So
 * does a reading that cannot be right: a value that is negative or not a
 * number, or a reference that is not a positive number. The meter never
 * prints a number that the machine did not give.
 */
export function Meter({ label, value, max, unit, tone = "neutral", note, className }: MeterProps) {
  const t = useT();
  const labelId = useId();

  if (value === null || !Number.isFinite(value) || value < 0 || !Number.isFinite(max) || max <= 0) {
    return (
      <div className={cx(styles.meter, className)}>
        <div className={styles.head}>
          <span className={styles.label}>{label}</span>
          <span className={cx(styles.value, styles.none)}>{t("reading.none")}</span>
        </div>
        <div className={cx(styles.track, styles.unknown)} aria-hidden="true" />
        {note ? <p className={styles.note}>{note}</p> : null}
      </div>
    );
  }

  // Both numbers passed the test above, so a size always has its text.
  const show = (amount: number): string =>
    unit === undefined
      ? (sizeText(t, amount) ?? t("reading.none"))
      : t("amount.unit", { amount: formatAmount(amount), unit });
  const text = t("meter.value", { value: show(value), max: show(max) });
  return (
    <div className={cx(styles.meter, styles[tone], className)}>
      <div className={styles.head}>
        <span id={labelId} className={styles.label}>
          {label}
        </span>
        <span className={styles.value}>
          {tone === "caution" ? (
            <IconCaution size={16} className={styles.icon} label={t("notice.caution")} />
          ) : null}
          {tone === "failure" ? (
            <IconFailure size={16} className={styles.icon} label={t("notice.failure")} />
          ) : null}
          {text}
        </span>
      </div>
      {/* A value past the reference fills the bar. The text gives the true number. */}
      <div
        role="meter"
        aria-labelledby={labelId}
        aria-valuemin={0}
        aria-valuemax={max}
        aria-valuenow={Math.min(value, max)}
        aria-valuetext={text}
        className={styles.track}
      >
        <div className={styles.fill} style={{ width: `${meterFill(value, max)}%` }} />
      </div>
      {note ? <p className={styles.note}>{note}</p> : null}
    </div>
  );
}
