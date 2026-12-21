import { useId, type Ref, type SelectHTMLAttributes } from "react";

import { cx } from "./cx";
import { FieldShell, codeIdOf, describedBy, joinIds, type FieldProps } from "./Field";
import styles from "./Field.module.css";
import { IconChevronDown } from "./icons";

/** One choice of a select. */
export interface SelectOption {
  readonly value: string;
  readonly label: string;
  readonly disabled?: boolean;
}

/** Props of the select. */
export interface SelectProps
  extends FieldProps, Omit<SelectHTMLAttributes<HTMLSelectElement>, "size" | "multiple"> {
  readonly options: readonly SelectOption[];
  /** Gives the caller the select element, to move the focus to it. */
  readonly ref?: Ref<HTMLSelectElement> | undefined;
}

/**
 * A choice of one from a list, with a label. It is the system's own select,
 * so the list, the keyboard and the screen reader behave as the user expects.
 */
export function Select({
  label,
  hideLabel,
  code,
  hint,
  error,
  options,
  id,
  className,
  "aria-describedby": describedByOther,
  ...rest
}: SelectProps) {
  const ownId = useId();
  const controlId = id ?? ownId;
  const hintId = `${controlId}-hint`;
  const errorId = `${controlId}-error`;
  return (
    <FieldShell
      label={label}
      hideLabel={hideLabel ?? false}
      code={code}
      hint={hint}
      error={error}
      controlId={controlId}
      hintId={hintId}
      errorId={errorId}
      className={className}
    >
      <div className={styles.control}>
        <select
          {...rest}
          id={controlId}
          className={cx(styles.input, styles.select)}
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy({ hint, error }, hintId, errorId, joinIds(describedByOther, code ? codeIdOf(controlId) : undefined))}
        >
          {options.map((option) => (
            <option key={option.value} value={option.value} disabled={option.disabled}>
              {option.label}
            </option>
          ))}
        </select>
        <IconChevronDown size={18} className={styles.chevron} />
      </div>
    </FieldShell>
  );
}
