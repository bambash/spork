import {
  useEffect,
  useId,
  useRef,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
  type RefObject,
  type SyntheticEvent,
} from "react";

import { useT } from "../strings";
import { IconButton } from "./Button";
import { cx } from "./cx";
import styles from "./Dialog.module.css";
import { focusableWithin } from "./focus";
import { IconClose } from "./icons";

/** Props of the dialog. */
export interface DialogProps {
  readonly open: boolean;
  /** Called for Escape, the close button, and a click outside the dialog. */
  readonly onClose: () => void;
  readonly title: string;
  /** Hides the title from sight. A screen reader still reads it. */
  readonly hideTitle?: boolean;
  readonly children: ReactNode;
  /** The buttons at the foot. Put the main action last. */
  readonly actions?: ReactNode;
  /**
   * "confirm" is for a question before something is removed or changed. A
   * click outside does not close it, so the answer is always a choice. A
   * screen reader reads its content as the description of the question, so
   * keep that content to a sentence or two.
   */
  readonly kind?: "dialog" | "confirm";
  /** "drawer" fills the left edge of the window. The shell uses it. */
  readonly variant?: "centred" | "drawer";
  /**
   * The element that takes the focus when the dialog opens: the first field,
   * or the safe answer to a question. Without it the dialog itself takes the
   * focus, and the first Tab goes to its first control.
   */
  readonly initialFocus?: RefObject<HTMLElement | null>;
  readonly className?: string | undefined;
}

// The page has one scroll lock, and every open dialog holds it. A dialog can
// open from another dialog, and they can close in any order. The page scrolls
// again when the last one lets go.
const pageScroll: { holders: number; restore: (() => void) | null } = {
  holders: 0,
  restore: null,
};

/**
 * Stops the page behind a dialog from scrolling, and returns the function
 * that lets go of the lock. Hiding the scrollbar would make the page wider,
 * so the root element gets padding of the same width for that time.
 */
function lockPageScroll(): () => void {
  if (pageScroll.holders === 0) {
    const root = document.documentElement;
    const { overflow, paddingRight } = root.style;
    const scrollbar = root.clientWidth > 0 ? window.innerWidth - root.clientWidth : 0;
    root.style.overflow = "hidden";
    if (scrollbar > 0) {
      root.style.paddingRight = `${scrollbar}px`;
    }
    pageScroll.restore = () => {
      root.style.overflow = overflow;
      root.style.paddingRight = paddingRight;
      if (root.getAttribute("style") === "") {
        root.removeAttribute("style");
      }
    };
  }
  pageScroll.holders += 1;

  let held = true;
  return () => {
    if (!held) {
      return;
    }
    held = false;
    pageScroll.holders -= 1;
    if (pageScroll.holders === 0) {
      pageScroll.restore?.();
      pageScroll.restore = null;
    }
  };
}

/**
 * A modal dialog. While it is open the focus stays inside it: Tab moves in a
 * loop. Escape closes it. When it closes, the focus returns to the control
 * that had it before.
 *
 * Use a dialog only when the task must stop until the user answers. Prefer a
 * change in place.
 */
export function Dialog({ open, ...rest }: DialogProps) {
  return open ? <OpenDialog {...rest} /> : null;
}

function OpenDialog({
  onClose,
  title,
  hideTitle = false,
  children,
  actions,
  kind = "dialog",
  variant = "centred",
  initialFocus,
  className,
}: Omit<DialogProps, "open">) {
  const t = useT();
  const titleId = useId();
  const bodyId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const pressedOutside = useRef(false);

  useEffect(() => {
    const element = dialog.current;
    if (!element) {
      return;
    }
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;

    // The browser's modal mode puts the dialog above the page and makes the
    // page inert. Without it the dialog still opens, with the same focus rules.
    if (typeof element.showModal === "function") {
      element.showModal();
    } else {
      element.setAttribute("open", "");
    }
    (initialFocus?.current ?? element).focus();
    const unlockPageScroll = lockPageScroll();

    return () => {
      unlockPageScroll();
      if (typeof element.close === "function" && element.open) {
        element.close();
      }
      if (previous?.isConnected) {
        // The page did not scroll behind the dialog, so the control is where it was. A control in the masthead would else pull the page up.
        previous.focus({ preventScroll: true });
      }
    };
  }, [initialFocus]);

  const onKeyDown = (event: KeyboardEvent<HTMLDialogElement>): void => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      onClose();
      return;
    }
    if (event.key !== "Tab") {
      return;
    }
    const element = event.currentTarget;
    const items = focusableWithin(element);
    const first = items[0];
    const last = items[items.length - 1];
    if (!first || !last) {
      event.preventDefault();
      return;
    }
    const current = document.activeElement;
    if (event.shiftKey && (current === first || current === element)) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && current === last) {
      event.preventDefault();
      first.focus();
    }
  };

  // The browser asks to close for Escape and for the system's back gesture.
  const onCancel = (event: SyntheticEvent<HTMLDialogElement>): void => {
    event.preventDefault();
    onClose();
  };

  // A click on the backdrop lands on the dialog element itself. A drag that
  // starts inside and ends outside must not close the dialog.
  const onPointerDown = (event: MouseEvent<HTMLDialogElement>): void => {
    pressedOutside.current = event.target === event.currentTarget;
  };
  const onClick = (event: MouseEvent<HTMLDialogElement>): void => {
    if (kind === "dialog" && pressedOutside.current && event.target === event.currentTarget) {
      onClose();
    }
    pressedOutside.current = false;
  };

  return (
    <dialog
      ref={dialog}
      role={kind === "confirm" ? "alertdialog" : undefined}
      aria-modal="true"
      aria-labelledby={titleId}
      // A question says what it will do in its content, and a screen reader
      // reads that with the title. A plain dialog holds fields, and those
      // are not a description.
      aria-describedby={kind === "confirm" ? bodyId : undefined}
      tabIndex={-1}
      className={cx(styles.dialog, variant === "drawer" && styles.drawer, className)}
      onKeyDown={onKeyDown}
      onCancel={onCancel}
      onPointerDown={onPointerDown}
      onClick={onClick}
    >
      {/* The head and the foot are plain boxes. A header or a footer element
          here would count as a landmark of the whole page. */}
      <div className={styles.panel}>
        <div className={cx(styles.header, hideTitle && styles.headerBare)}>
          <h2 id={titleId} className={hideTitle ? "visually-hidden" : styles.title}>
            {title}
          </h2>
          <IconButton
            label={t("action.close")}
            variant="quiet"
            size="small"
            className={styles.close}
            onClick={onClose}
          >
            <IconClose size={18} />
          </IconButton>
        </div>
        <div id={bodyId} className={styles.body}>
          {children}
        </div>
        {actions ? <div className={styles.actions}>{actions}</div> : null}
      </div>
    </dialog>
  );
}
