import { useEffect, useState, type RefObject } from "react";

/** Writes text to the clipboard. The browser's clipboard fits it, and a test gives its own. */
export interface ClipboardWriter {
  writeText(text: string): Promise<void>;
}

/** How long a copy button says "Copied", in milliseconds. */
export const COPIED_MS = 2000;

/** What a copy button shows: nothing, the copy, or a request to copy by hand. */
export type CopyState = "idle" | "copied" | "byHand";

/**
 * Copies a text. Where the page cannot write to the clipboard, it selects the
 * target so the user can copy it. The clipboard is read at each click.
 */
export function useCopy(
  text: string,
  target: RefObject<HTMLElement | null>,
  clipboard?: ClipboardWriter | undefined,
): { readonly state: CopyState; readonly copy: () => void } {
  const [state, setState] = useState<CopyState>("idle");

  useEffect(() => {
    if (state !== "copied") {
      return;
    }
    const timer = setTimeout(() => setState("idle"), COPIED_MS);
    return () => clearTimeout(timer);
  }, [state]);

  const selectByHand = (): void => {
    const node = target.current;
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
    const writer = clipboard ?? (navigator.clipboard as ClipboardWriter | undefined);
    if (!writer) {
      selectByHand();
      return;
    }
    writer.writeText(text).then(
      () => setState("copied"),
      () => selectByHand(),
    );
  };

  return { state, copy };
}
