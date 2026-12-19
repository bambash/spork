import {
  useCallback,
  useId,
  useLayoutEffect,
  useRef,
  type ChangeEvent,
  type InputHTMLAttributes,
  type Ref,
} from "react";

import styles from "./Checkbox.module.css";
import { cx } from "./cx";
import { joinIds } from "./Field";
import { IconCheck, IconMinus } from "./icons";

/** Props of the checkbox. */
export interface CheckboxProps
  extends Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "size"> {
  readonly label: string;
  /** A short help text under the label. */
  readonly hint?: string;
  /** Shows a dash: some of the items below are ticked, not all. */
  readonly indeterminate?: boolean;
  /** Gives the caller the input element, to move the focus to it. */
  readonly ref?: Ref<HTMLInputElement> | undefined;
}

/** A choice that is ticked or not, for a form or a list. */
export function Checkbox({
  label,
  hint,
  indeterminate = false,
  id,
  className,
  ref,
  onChange,
  "aria-describedby": describedBy,
  ...rest
}: CheckboxProps) {
  const ownId = useId();
  const controlId = id ?? ownId;
  const hintId = `${controlId}-hint`;
  const input = useRef<HTMLInputElement | null>(null);

  // The checkbox needs the element itself, and the caller may want it too.
  const setInput = useCallback(
    (element: HTMLInputElement | null) => {
      input.current = element;
      if (typeof ref === "function") {
        return ref(element);
      }
      if (ref) {
        ref.current = element;
      }
      return undefined;
    },
    [ref],
  );

  // The mixed state is a property of the element. No attribute sets it, and
  // the browser clears it at every click. So it is written after every
  // render, and again after a click that the caller does not answer with a
  // new render.
  useLayoutEffect(() => {
    if (input.current) {
      input.current.indeterminate = indeterminate;
    }
  });

  const handleChange = (event: ChangeEvent<HTMLInputElement>): void => {
    onChange?.(event);
    event.currentTarget.indeterminate = indeterminate;
  };

  return (
    <div className={cx(styles.root, className)}>
      <span className={styles.control}>
        <input
          {...rest}
          ref={setInput}
          id={controlId}
          type="checkbox"
          className={styles.input}
          aria-describedby={joinIds(hint ? hintId : undefined, describedBy)}
          onChange={handleChange}
        />
        <span className={styles.box} aria-hidden="true">
          <IconCheck size={14} className={styles.check} />
          <IconMinus size={14} className={styles.dash} />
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
