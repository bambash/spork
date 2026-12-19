import { useId } from "react";

import { cx } from "./cx";
import styles from "./Segmented.module.css";

/** One choice of a segmented control. */
export interface SegmentedOption<T extends string> {
  readonly value: T;
  readonly label: string;
}

/** Props of the segmented control. */
export interface SegmentedProps<T extends string> {
  /** The label names the group. */
  readonly label: string;
  /** Hides the label from sight. A screen reader still reads it. */
  readonly hideLabel?: boolean;
  readonly options: readonly SegmentedOption<T>[];
  readonly value: T;
  readonly onChange: (value: T) => void;
  readonly size?: "medium" | "small";
  /** Makes the control as wide as its container. */
  readonly stretch?: boolean;
  readonly disabled?: boolean;
  readonly className?: string | undefined;
}

/**
 * A choice of one from two to four options that are all in sight. They are
 * radio buttons, so the arrow keys move the choice.
 */
export function Segmented<T extends string>({
  label,
  hideLabel = false,
  options,
  value,
  onChange,
  size = "medium",
  stretch = false,
  disabled = false,
  className,
}: SegmentedProps<T>) {
  const name = useId();
  return (
    <fieldset className={cx(styles.root, className)} disabled={disabled}>
      <legend className={cx(styles.legend, hideLabel && "visually-hidden")}>{label}</legend>
      <div
        className={cx(styles.track, size === "small" && styles.small, stretch && styles.stretch)}
      >
        {options.map((option) => (
          <label key={option.value} className={styles.option}>
            <input
              type="radio"
              name={name}
              value={option.value}
              checked={option.value === value}
              onChange={() => onChange(option.value)}
              className={styles.input}
            />
            <span className={styles.face} data-label={option.label}>
              {option.label}
            </span>
          </label>
        ))}
      </div>
    </fieldset>
  );
}
