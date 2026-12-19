import { cx } from "./cx";
import { ICON_GRID, iconStroke } from "./iconStroke";
import styles from "./Spinner.module.css";

/** Props of the spinner. */
export interface SpinnerProps {
  /** The size in CSS pixels. */
  readonly size?: number;
  /** A name for assistive technology. Without it the spinner is hidden from it. */
  readonly label?: string;
  readonly className?: string | undefined;
}

/**
 * Shows that a control is busy. It turns while the work runs. With reduced
 * motion it fades in and out instead.
 */
export function Spinner({ size = 16, label, className }: SpinnerProps) {
  return (
    <svg
      className={cx(styles.spinner, className)}
      width={size}
      height={size}
      viewBox={`0 0 ${ICON_GRID} ${ICON_GRID}`}
      fill="none"
      stroke="currentColor"
      strokeWidth={iconStroke(size)}
      strokeLinecap="round"
      focusable="false"
      {...(label ? { role: "img", "aria-label": label } : { "aria-hidden": true })}
    >
      <path d="M10 3.25A6.75 6.75 0 1 1 3.25 10" />
    </svg>
  );
}
