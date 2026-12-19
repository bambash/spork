import { useLayoutEffect, useRef, useState } from "react";

import styles from "./CutText.module.css";
import { cx } from "./cx";
import { Tooltip } from "./Tooltip";

/** Props of the cut text. */
export interface CutTextProps {
  /** The whole text. */
  readonly text: string;
  /** The id of the element that holds the text, so another element can name itself by it. */
  readonly id?: string;
  /** A class for the box that the layout sizes. The text fills that box. */
  readonly className?: string | undefined;
}

/**
 * One line of text that ends in an ellipsis when it does not fit.
 *
 * While the text is cut, it can take the focus, and a tooltip shows all of it
 * for the keyboard and for the pointer. Text that fits has no tooltip and
 * takes no focus, so it adds no stop for the Tab key.
 */
export function CutText({ text, id, className }: CutTextProps) {
  const line = useRef<HTMLSpanElement>(null);
  const [cut, setCut] = useState(false);

  useLayoutEffect(() => {
    const element = line.current;
    if (!element) {
      return;
    }
    const measure = (): void => setCut(element.scrollWidth > element.clientWidth);
    measure();
    // The room changes with the window.
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    observer?.observe(element);
    // The width of the text changes when its face arrives. A box of a fixed
    // width keeps its size then, so the observer above does not tell.
    const fonts = "fonts" in document ? document.fonts : null;
    fonts?.addEventListener("loadingdone", measure);
    return () => {
      observer?.disconnect();
      fonts?.removeEventListener("loadingdone", measure);
    };
  }, [text]);

  return (
    // The text is its own name, so the tooltip adds no description.
    <Tooltip text={text} role="label" disabled={!cut} className={cx(styles.box, className)}>
      <span ref={line} id={id} tabIndex={cut ? 0 : undefined} className={styles.line}>
        {text}
      </span>
    </Tooltip>
  );
}
