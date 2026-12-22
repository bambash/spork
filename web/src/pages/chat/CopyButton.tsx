import type { RefObject } from "react";

import { useT } from "../../strings";
import { IconButton } from "../../ui/Button";
import { IconCheck, IconCopy } from "../../ui/icons";
import { useCopy, type ClipboardWriter } from "../../ui/useCopy";
import styles from "./ExchangeView.module.css";

/** Props of the button that copies a message or a reply. */
export interface CopyButtonProps {
  /** The text that the button copies. */
  readonly text: string;
  /** The element that holds the text. Where the clipboard refuses, the text is selected in it. */
  readonly target: RefObject<HTMLElement | null>;
  /** Writes to the clipboard. Undefined means the browser's clipboard. */
  readonly clipboard: ClipboardWriter | undefined;
}

/** An icon button that copies a text. It says "Copied" for a moment, and asks for a copy by hand when it cannot copy. */
export function CopyButton({ text, target, clipboard }: CopyButtonProps) {
  const t = useT();
  const { state, copy } = useCopy(text, target, clipboard);
  return (
    <>
      <IconButton
        label={t(state === "copied" ? "command.copied" : "action.copy")}
        variant="quiet"
        size="small"
        onClick={copy}
      >
        {state === "copied" ? <IconCheck size={16} /> : <IconCopy size={16} />}
      </IconButton>
      <p className={state === "byHand" ? styles.quiet : "visually-hidden"} role="status">
        {state === "byHand" ? t("command.copyByHand") : state === "copied" ? t("command.copied") : null}
      </p>
    </>
  );
}
