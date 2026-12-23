import {
  cloneElement,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactElement,
} from "react";
import { createPortal } from "react-dom";

import { cx } from "./cx";
import styles from "./Tooltip.module.css";

/** Props of the tooltip. */
export interface TooltipProps {
  /** The text of the tooltip. Keep it to a few words. */
  readonly text: string;
  /**
   * "description" (the default) makes the text the control's description.
   * "label" is for a control whose accessible name is already this text, so
   * a screen reader does not read it twice.
   */
  readonly role?: "description" | "label";
  /**
   * Turns the tooltip off: no bubble and no description. The control stays
   * the same element, so a tooltip can come and go with a state of its
   * control.
   */
  readonly disabled?: boolean;
  /** A class for the box around the control, when a layout needs to size it. */
  readonly className?: string | undefined;
  /** The one control the tooltip belongs to. It must be able to take focus. */
  readonly children: ReactElement<{ "aria-describedby"?: string | undefined }>;
}

/** The delay before the tooltip shows for the pointer. Focus shows it at once. */
export const TOOLTIP_DELAY_MS = 350;

const GAP = 6;
const EDGE = 8;

/**
 * A short text beside a control, on hover and on focus. It stays while the
 * pointer is on the control or on the text itself, and Escape hides it. The
 * tooltip never holds a control and never the only copy of a fact.
 */
export function Tooltip({
  text,
  role = "description",
  disabled = false,
  className,
  children,
}: TooltipProps) {
  const id = useId();
  const anchor = useRef<HTMLSpanElement>(null);
  const bubble = useRef<HTMLSpanElement>(null);
  const timer = useRef<number | undefined>(undefined);
  // The element that holds the bubble while the pointer or the focus is on
  // the control. It follows them also while the tooltip is turned off, so a
  // tooltip that is turned on under the pointer shows at once.
  const [host, setHost] = useState<HTMLElement | null>(null);
  const open = host !== null && !disabled;

  const clearTimer = useCallback((): void => {
    window.clearTimeout(timer.current);
    timer.current = undefined;
  }, []);

  // A modal dialog lies in the top layer of the browser, above every z-index.
  // A bubble outside the dialog would be painted under it, so a tooltip
  // inside a dialog puts its bubble into that dialog.
  const reveal = useCallback((): void => {
    setHost(anchor.current?.closest("dialog") ?? document.body);
  }, []);

  const show = useCallback(
    (delay: number): void => {
      clearTimer();
      if (delay === 0) {
        reveal();
      } else {
        timer.current = window.setTimeout(reveal, delay);
      }
    },
    [clearTimer, reveal],
  );

  const hide = useCallback((): void => {
    clearTimer();
    setHost(null);
  }, [clearTimer]);

  useEffect(() => clearTimer, [clearTimer]);

  // The bubble is fixed to the viewport, so no scrolling parent can clip it.
  // It sits above the control, or below when there is no room above. The
  // position is set before the paint, so the bubble never shows elsewhere.
  // It follows the control when the page scrolls: a control that takes the
  // focus off screen is scrolled into view, and its tooltip must stay.
  useLayoutEffect(() => {
    const target = anchor.current;
    const own = bubble.current;
    if (!open || !target || !own) {
      return;
    }
    // The style sheet fills the gap with a strip that belongs to the bubble.
    own.style.setProperty("--gap", `${GAP}px`);
    const place = (): void => {
      const at = target.getBoundingClientRect();
      const size = own.getBoundingClientRect();
      const above = at.top - size.height - GAP;
      // Rounded toward the control, so the strip always reaches it.
      const top = above >= EDGE ? Math.ceil(above) : Math.floor(at.bottom + GAP);
      const centred = at.left + at.width / 2 - size.width / 2;
      // The width without the scroll bar: a bubble that reaches under the bar wraps, grows and covers its control. A page without layout has no such width.
      const width = document.documentElement.clientWidth || window.innerWidth;
      const left = Math.max(EDGE, Math.min(centred, width - size.width - EDGE));
      own.style.left = `${Math.round(left)}px`;
      own.style.top = `${top}px`;
    };
    place();

    window.addEventListener("scroll", place, true);
    window.addEventListener("resize", place);
    return () => {
      window.removeEventListener("scroll", place, true);
      window.removeEventListener("resize", place);
    };
  }, [open, text]);

  // Escape hides the tooltip wherever the focus is, and does nothing else.
  // The listener is on the document and runs first, so the same key press
  // does not also close the dialog that holds the control.
  useEffect(() => {
    if (!open) {
      return;
    }
    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        hide();
      }
    };
    document.addEventListener("keydown", onKeyDown, true);
    return () => document.removeEventListener("keydown", onKeyDown, true);
  }, [open, hide]);

  const describes = role === "description" && !disabled;

  return (
    <span
      ref={anchor}
      className={cx(styles.anchor, className)}
      onPointerEnter={() => show(TOOLTIP_DELAY_MS)}
      onPointerLeave={hide}
      onFocus={() => show(0)}
      onBlur={hide}
    >
      {describes ? cloneElement(children, { "aria-describedby": id }) : children}
      {/* The description is always in the document, so a screen reader has it
          the moment the control takes focus. The bubble is only its picture. */}
      {describes ? (
        <span id={id} hidden>
          {text}
        </span>
      ) : null}
      {/* The bubble is a child of the anchor for React, wherever it lies in
          the document. The pointer can so move from the control onto the
          bubble, and the anchor does not count that as leaving. */}
      {open
        ? createPortal(
            <span ref={bubble} role="tooltip" aria-hidden="true" className={styles.bubble}>
              {text}
            </span>,
            host,
          )
        : null}
    </span>
  );
}
