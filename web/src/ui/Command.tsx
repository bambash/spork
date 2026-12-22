import { useId, useRef } from "react";

import { useT } from "../strings";
import { Button } from "./Button";
import styles from "./Command.module.css";
import { cx } from "./cx";
import { IconCheck, IconCopy } from "./icons";
import { useCopy } from "./useCopy";

export { COPIED_MS } from "./useCopy";

/** Props of the command. */
export interface CommandProps {
  /** The command line, exactly as the user types it. */
  readonly command: string;
  /** What the command does, in one literal sentence. It names the block. */
  readonly label: string;
  readonly className?: string | undefined;
}

/**
 * One command for the terminal, set in the data face, with a button that
 * copies it. Where the browser does not let the page write to the
 * clipboard, the button selects the command so the user can copy it.
 */
export function Command({ command, label, className }: CommandProps) {
  const t = useT();
  const labelId = useId();
  const textRef = useRef<HTMLElement>(null);
  const { state, copy } = useCopy(command, textRef);

  return (
    <figure className={cx(styles.command, className)} aria-labelledby={labelId}>
      <figcaption id={labelId} className={styles.label}>
        {label}
      </figcaption>
      <div className={styles.slip}>
        <code ref={textRef} className={styles.text}>
          {command}
        </code>
        <Button
          size="small"
          className={styles.copy}
          icon={state === "copied" ? <IconCheck size={16} /> : <IconCopy size={16} />}
          onClick={copy}
        >
          {state === "copied" ? t("command.copied") : t("action.copy")}
        </Button>
      </div>
      {/* Read out after a click, so the user hears what happened. */}
      <p className={cx(styles.note, state === "copied" && "visually-hidden")} role="status">
        {state === "byHand" ? t("command.copyByHand") : state === "copied" ? t("command.copied") : null}
      </p>
    </figure>
  );
}
