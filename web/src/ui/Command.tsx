import { useEffect, useId, useRef, useState } from "react";

import { useT } from "../strings";
import { Button } from "./Button";
import styles from "./Command.module.css";
import { cx } from "./cx";
import { IconCheck, IconCopy } from "./icons";

/** How long the button says "Copied", in milliseconds. */
export const COPIED_MS = 2000;

/** Props of the command. */
export interface CommandProps {
  /** The command line, exactly as the user types it. */
  readonly command: string;
  /** What the command does, in one literal sentence. It names the block. */
  readonly label: string;
  readonly className?: string | undefined;
}

type CopyState = "idle" | "copied" | "byHand";

/**
 * One command for the terminal, set in the data face, with a button that
 * copies it. Where the browser does not let the page write to the
 * clipboard, the button selects the command so the user can copy it.
 */
export function Command({ command, label, className }: CommandProps) {
  const t = useT();
  const labelId = useId();
  const textRef = useRef<HTMLElement>(null);
  const [state, setState] = useState<CopyState>("idle");

  useEffect(() => {
    if (state !== "copied") {
      return;
    }
    const timer = setTimeout(() => setState("idle"), COPIED_MS);
    return () => clearTimeout(timer);
  }, [state]);

  const selectByHand = (): void => {
    const node = textRef.current;
    const selection = window.getSelection();
    if (node && selection) {
      const range = document.createRange();
      range.selectNodeContents(node);
      selection.removeAllRanges();
      selection.addRange(range);
    }
    setState("byHand");
  };

  const copy = (): void => {
    const clipboard = navigator.clipboard as Clipboard | undefined;
    if (!clipboard) {
      selectByHand();
      return;
    }
    clipboard.writeText(command).then(
      () => setState("copied"),
      () => selectByHand(),
    );
  };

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
