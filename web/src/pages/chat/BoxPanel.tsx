import { useEffect, useLayoutEffect, useRef, type FocusEvent, type ReactNode, type RefObject } from "react";

import { cx } from "../../ui/cx";
import styles from "./BoxPanel.module.css";

/** Props of the panel above the message box. */
export interface BoxPanelProps {
  readonly id: string;
  /** Names the panel for a screen reader. */
  readonly label: string;
  /** A dialog takes the focus itself. A menu gives it to its checked row, else its first row. */
  readonly role: "dialog" | "menu";
  /** The edge of the box where the panel lines up. */
  readonly side: "start" | "end";
  /** The button that opens the panel. Its press and its focus do not close the panel. */
  readonly trigger: RefObject<HTMLButtonElement | null>;
  /** Closes the panel. True asks for the focus back on the button. Must be stable. */
  readonly onClose: (returnFocus: boolean) => void;
  readonly children: ReactNode;
}

/**
 * A panel that opens above the message box. It is mounted only while it is
 * open. Escape closes it and gives the focus back. A press outside, or focus
 * that goes outside, closes it without moving the focus. The panel is placed
 * by CSS. A script only keeps its top below the masthead.
 */
export function BoxPanel({ id, label, role, side, trigger, onClose, children }: BoxPanelProps) {
  const panel = useRef<HTMLDivElement>(null);

  // The focus goes in when the panel opens. A menu with no row yet takes the focus itself: its rows come later.
  useLayoutEffect(() => {
    const node = panel.current;
    if (node === null) {
      return;
    }
    if (role === "dialog") {
      node.focus({ preventScroll: true });
      return;
    }
    const checked = node.querySelector<HTMLElement>('[aria-checked="true"]');
    // A link is no row: with no row yet, the panel keeps the focus, and the picker moves it to the first row.
    const first = checked ?? node.querySelector<HTMLElement>('[role="menuitemradio"]');
    (first ?? node).focus({ preventScroll: true });
  }, [role]);

  // The room above the box decides how tall the panel may be. The box moves on scroll, so the
  // position is written again then.
  useLayoutEffect(() => {
    const node = panel.current;
    const box = node?.parentElement;
    if (node === null || box === null || box === undefined) {
      return;
    }
    const place = (): void => {
      node.style.setProperty("--box-top", `${box.getBoundingClientRect().top}px`);
    };
    place();
    // The focus went in before the height was known. Now the row can be brought into view in the list.
    const focused = document.activeElement;
    if (focused instanceof HTMLElement && node.contains(focused) && typeof focused.scrollIntoView === "function") {
      focused.scrollIntoView({ block: "nearest" });
    }
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, []);

  // The listeners run in the capture phase on the document. Escape stops there, so a reply that
  // streams is not stopped by the same key press.
  useEffect(() => {
    const onKey = (event: KeyboardEvent): void => {
      if (event.key !== "Escape" || event.isComposing) {
        return;
      }
      event.preventDefault();
      event.stopPropagation();
      onClose(true);
    };
    const onPress = (event: PointerEvent): void => {
      const target = event.target as Node | null;
      if (target !== null && (panel.current?.contains(target) || trigger.current?.contains(target))) {
        return;
      }
      onClose(false);
    };
    document.addEventListener("keydown", onKey, true);
    document.addEventListener("pointerdown", onPress, true);
    return () => {
      document.removeEventListener("keydown", onKey, true);
      document.removeEventListener("pointerdown", onPress, true);
    };
  }, [onClose, trigger]);

  // Focus that leaves for an element outside the panel and its button closes the panel. A focus
  // that leaves to nothing, such as a click on plain text, is left to the press.
  const onBlur = (event: FocusEvent<HTMLDivElement>): void => {
    const next = event.relatedTarget as Node | null;
    if (next === null || panel.current?.contains(next) || trigger.current?.contains(next)) {
      return;
    }
    onClose(false);
  };

  return (
    <div
      ref={panel}
      id={id}
      role={role}
      aria-label={label}
      tabIndex={-1}
      className={cx(styles.panel, side === "start" ? styles.start : styles.end)}
      onBlur={onBlur}
    >
      {children}
    </div>
  );
}
