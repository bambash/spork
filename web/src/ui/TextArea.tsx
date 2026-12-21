import {
  useId,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  type Ref,
  type TextareaHTMLAttributes,
} from "react";

import { FieldShell, codeIdOf, describedBy, joinIds, type FieldProps } from "./Field";
import fieldStyles from "./Field.module.css";
import styles from "./TextArea.module.css";

/** Props of the text area. */
export interface TextAreaProps extends FieldProps, TextareaHTMLAttributes<HTMLTextAreaElement> {
  /** Gives the caller the element, to move the focus to it. */
  readonly ref?: Ref<HTMLTextAreaElement> | undefined;
}

/**
 * Text of several lines with a label. With a controlled value the box grows
 * with the text up to its limit, then scrolls. The placeholder is never the
 * label.
 */
export function TextArea({
  label,
  hideLabel,
  code,
  hint,
  error,
  id,
  className,
  ref,
  value,
  rows = 1,
  "aria-describedby": describedByOther,
  ...rest
}: TextAreaProps) {
  const ownId = useId();
  const controlId = id ?? ownId;
  const hintId = `${controlId}-hint`;
  const errorId = `${controlId}-error`;
  const area = useRef<HTMLTextAreaElement>(null);
  useImperativeHandle(ref, () => area.current as HTMLTextAreaElement, []);

  // The height follows the text. It goes to "auto" first, so the box can
  // also shrink. The style sheet caps it.
  useLayoutEffect(() => {
    const node = area.current;
    if (!node) {
      return;
    }
    node.style.height = "auto";
    if (node.scrollHeight > 0) {
      node.style.height = `${node.scrollHeight}px`;
    }
  }, [value]);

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
      <div className={fieldStyles.control}>
        <textarea
          {...rest}
          ref={area}
          id={controlId}
          rows={rows}
          value={value}
          className={styles.area}
          aria-invalid={error ? true : undefined}
          aria-describedby={describedBy({ hint, error }, hintId, errorId, joinIds(describedByOther, code ? codeIdOf(controlId) : undefined))}
        />
      </div>
    </FieldShell>
  );
}
