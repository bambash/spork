import type { ReactNode } from "react";

import { useT } from "../strings";
import { cx } from "./cx";
import styles from "./Field.module.css";
import { IconFailure } from "./icons";

/** The parts every labelled control shares. */
export interface FieldProps {
  /** The label. Every control has one, even when it is hidden. */
  readonly label: string;
  /** Hides the label from sight. A screen reader still reads it. */
  readonly hideLabel?: boolean;
  /** A short help text under the control. */
  readonly hint?: string | undefined;
  /** What is wrong and what to do. It replaces the hint. */
  readonly error?: string | undefined;
  /**
   * The engine name of a setting, shown after the label in the data face. It
   * is not part of the accessible name: it joins the description of the control.
   */
  readonly code?: string | undefined;
}

interface FieldShellProps extends FieldProps {
  readonly controlId: string;
  readonly hintId: string;
  readonly errorId: string;
  readonly className?: string | undefined;
  readonly children: ReactNode;
}

/** Joins ids into one `aria-describedby` value. It leaves out a missing id. */
export function joinIds(...ids: readonly (string | undefined)[]): string | undefined {
  const present = ids.filter((id): id is string => Boolean(id));
  return present.length > 0 ? present.join(" ") : undefined;
}

/**
 * Returns the `aria-describedby` value for a control with a hint or an error.
 * `other` is a description that the caller gives, such as the text of a
 * tooltip. The control's own hint or error comes first.
 */
export function describedBy(
  { hint, error }: Pick<FieldProps, "hint" | "error">,
  hintId: string,
  errorId: string,
  other?: string,
): string | undefined {
  return joinIds(error ? errorId : hint ? hintId : undefined, other);
}

/** Lays out the label, the control and the hint or the error. */
/** The id of the code of a control, from the id of the control. */
export function codeIdOf(controlId: string): string {
  return `${controlId}-code`;
}

export function FieldShell({
  label,
  hideLabel = false,
  hint,
  error,
  code,
  controlId,
  hintId,
  errorId,
  className,
  children,
}: FieldShellProps) {
  const t = useT();
  return (
    <div className={cx(styles.field, className)}>
      <div className={styles.labelRow}>
        <label htmlFor={controlId} className={cx(styles.label, hideLabel && "visually-hidden")}>
          {label}
        </label>
        {code ? (
          <span id={codeIdOf(controlId)} className={styles.code}>
            {code}
          </span>
        ) : null}
      </div>
      {children}
      {error ? (
        <p id={errorId} className={styles.error}>
          <IconFailure size={16} label={t("field.error")} />
          <span>{error}</span>
        </p>
      ) : hint ? (
        <p id={hintId} className={styles.hint}>
          {hint}
        </p>
      ) : null}
    </div>
  );
}
