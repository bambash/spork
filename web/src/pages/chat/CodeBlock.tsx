import { useEffect, useRef, useState } from "react";

import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { COPIED_MS } from "../../ui/Command";
import { cx } from "../../ui/cx";
import { IconCheck, IconCopy } from "../../ui/icons";
import styles from "./CodeBlock.module.css";

/** Props of a code block of a reply. */
export interface CodeBlockProps {
  /** The code, as the reply gives it. */
  readonly code: string;
  /** The language that the fence names. It may be empty. */
  readonly language: string;
}

type CopyState = "idle" | "copied" | "byHand";

/**
 * A fenced code block of a reply, with a button that copies the code. Where
 * the browser does not let the page write to the clipboard, the button
 * selects the code so the user can copy it.
 */
export function CodeBlock({ code, language }: CodeBlockProps) {
  const t = useT();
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
    clipboard.writeText(code).then(
      () => setState("copied"),
      () => selectByHand(),
    );
  };

  return (
    <figure className={styles.block}>
      <div className={styles.bar}>
        <span className={styles.language}>{language}</span>
        <Button
          size="small"
          variant="quiet"
          icon={state === "copied" ? <IconCheck size={16} /> : <IconCopy size={16} />}
          onClick={copy}
        >
          {state === "copied" ? t("command.copied") : t("action.copyCode")}
        </Button>
      </div>
      <pre className={styles.pre}>
        <code ref={textRef}>{code}</code>
      </pre>
      {/* Read out after a click, so the user hears what happened. */}
      <p className={cx(styles.note, state !== "byHand" && "visually-hidden")} role="status">
        {state === "byHand" ? t("command.copyByHand") : state === "copied" ? t("command.copied") : null}
      </p>
    </figure>
  );
}
