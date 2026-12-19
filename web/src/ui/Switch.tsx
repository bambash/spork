import { useId, type InputHTMLAttributes, type Ref } from "react";

import { cx } from "./cx";
import { joinIds } from "./Field";
import styles from "./Switch.module.css";

/** Props of the switch. */
export interface SwitchProps
  extends Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "role" | "size"> {
  /** The label names the setting. It does not change with the state. */
  readonly label: string;
  /** A short help text under the label. */
  readonly hint?: string;
  /** Gives the caller the input element, to move the focus to it. */
  readonly ref?: Ref<HTMLInputElement> | undefined;
}

/**
 * A setting that is on or off and takes effect at once. The thumb moves, so
 * the state never depends on colour alone.
 */
export function Switch({
  label,
  hint,
  id,
  className,
  "aria-describedby": describedBy,
  ...rest
}: SwitchProps) {
  const ownId = useId();
  const controlId = id ?? ownId;
  const hintId = `${controlId}-hint`;
  return (
    <div className={cx(styles.root, className)}>
      <span className={styles.control}>
        <input
          {...rest}
          id={controlId}
          type="checkbox"
          role="switch"
          className={styles.input}
          aria-describedby={joinIds(hint ? hintId : undefined, describedBy)}
        />
        <span className={styles.track} aria-hidden="true">
          <span className={styles.thumb} />
        </span>
      </span>
      <span className={styles.text}>
        <label htmlFor={controlId} className={styles.label}>
          {label}
        </label>
        {hint ? (
          <span id={hintId} className={styles.hint}>
            {hint}
          </span>
        ) : null}
      </span>
    </div>
  );
}
