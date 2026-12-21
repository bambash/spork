import { useId, type InputHTMLAttributes, type ReactNode, type Ref } from "react";

import { cx } from "./cx";
import { FieldShell, codeIdOf, describedBy, joinIds, type FieldProps } from "./Field";
import styles from "./Field.module.css";

/** Props of the text field. */
export interface TextFieldProps
  extends FieldProps, Omit<InputHTMLAttributes<HTMLInputElement>, "size"> {
  /** Sets the value in the data face: for paths, IDs and numbers. */
  readonly mono?: boolean;
  /** A short text at the end of the box, such as a unit. */
  readonly suffix?: ReactNode;
  /** Gives the caller the input element, to move the focus to it. */
  readonly ref?: Ref<HTMLInputElement> | undefined;
}

/** One line of text with a label. The placeholder is never the label. */
export function TextField({
  label,
  hideLabel,
  code,
  hint,
  error,
  mono = false,
  suffix,
  id,
  className,
  type = "text",
  "aria-describedby": describedByOther,
  ...rest
}: TextFieldProps) {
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
        <input
          {...rest}
          id={controlId}
          type={type}
          className={cx(styles.input, mono && styles.mono)}
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy({ hint, error }, hintId, errorId, joinIds(describedByOther, code ? codeIdOf(controlId) : undefined))}
        />
        {suffix ? <span className={styles.suffix}>{suffix}</span> : null}
      </div>
    </FieldShell>
  );
}
