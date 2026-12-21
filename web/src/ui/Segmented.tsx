import { useEffect, useId, useRef, type RefObject } from "react";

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

/** The attribute that stacks the options of the control. */
const STACKED = "data-stacked";

/**
 * Stacks the options when they do not fit in the width of the control. The
 * control measures itself without the stack, so a stacked control does not
 * decide its own state from its stacked size. Only a change of width measures
 * again. Without a ResizeObserver the options never stack.
 */
function useStacking(
  root: RefObject<HTMLFieldSetElement | null>,
  track: RefObject<HTMLDivElement | null>,
): void {
  useEffect(() => {
    const element = root.current;
    const row = track.current;
    if (!element || !row || typeof ResizeObserver !== "function") {
      return;
    }
    let width = -1;
    const observer = new ResizeObserver((entries) => {
      const next = entries[0]?.contentRect.width ?? element.clientWidth;
      if (next === width) {
        return;
      }
      width = next;
      element.removeAttribute(STACKED);
      // The widths are whole pixels. One pixel of rounding is not an overflow.
      if (row.scrollWidth > row.clientWidth + 1) {
        element.setAttribute(STACKED, "");
      }
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [root, track]);
}

/**
 * A choice of one from two to four options that are all in sight. They are
 * radio buttons, so the arrow keys move the choice. The options stack when
 * they do not fit.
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
  const root = useRef<HTMLFieldSetElement>(null);
  const track = useRef<HTMLDivElement>(null);
  useStacking(root, track);
  return (
    <fieldset ref={root} className={cx(styles.root, className)} disabled={disabled}>
      <legend className={cx(styles.legend, hideLabel && "visually-hidden")}>{label}</legend>
      <div
        ref={track}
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
