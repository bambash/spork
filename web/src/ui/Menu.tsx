import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { createPortal } from "react-dom";

import { IconButton } from "./Button";
import styles from "./Menu.module.css";
import { IconMore } from "./icons";

/** One choice of a menu. */
export interface MenuItem {
  readonly id: string;
  readonly label: string;
  readonly onSelect: () => void;
}

/** Props of the menu. */
export interface MenuProps {
  /** Names the button, such as "Actions for Soup recipe". */
  readonly label: string;
  readonly items: readonly MenuItem[];
  readonly className?: string | undefined;
}

// The space between the button and the menu, and the least space to the window edge.
const GAP = 4;
const EDGE = 8;

// The edges of a box in the window.
type Edges = Pick<DOMRect, "top" | "bottom" | "left" | "right">;

// Reports whether no part of the button is inside the box.
function isOutside(button: Edges, box: Edges): boolean {
  return button.bottom < box.top || button.top > box.bottom || button.right < box.left || button.left > box.right;
}

// The nearest box around the button that scrolls on its own, or null when only the page scrolls.
function scrollBoxOf(button: HTMLElement | null): HTMLElement | null {
  for (let box = button?.parentElement ?? null; box !== null && box !== document.body; box = box.parentElement) {
    const { overflowY } = window.getComputedStyle(box);
    if (overflowY === "auto" || overflowY === "scroll") {
      return box;
    }
  }
  return null;
}

// The choices of a list, in order.
function itemsOf(menu: HTMLElement | null): HTMLButtonElement[] {
  return menu === null ? [] : Array.from(menu.querySelectorAll<HTMLButtonElement>('[role="menuitem"]'));
}

/**
 * A button with three dots that opens a list of choices. The list keeps the
 * keys of a menu: arrows move, Home and End go to the ends, Escape gives the
 * focus back to the button, and a choice closes the list.
 */
export function Menu({ label, items, className }: MenuProps) {
  const [open, setOpen] = useState(false);
  // The element that holds the list: the open dialog around the button, or the page.
  const [host, setHost] = useState<HTMLElement | null>(null);
  const button = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const listId = useId();

  // Places the list under the button, right edges level, and above it when there is no room below.
  const place = useCallback((): void => {
    const anchor = button.current;
    const menu = list.current;
    if (anchor === null || menu === null) {
      return;
    }
    const rect = anchor.getBoundingClientRect();
    const below = rect.bottom + GAP;
    const fits = below + menu.offsetHeight + EDGE <= window.innerHeight;
    const top = fits ? below : Math.max(EDGE, rect.top - GAP - menu.offsetHeight);
    const left = Math.max(EDGE, Math.min(rect.right - menu.offsetWidth, window.innerWidth - menu.offsetWidth - EDGE));
    menu.style.top = `${top}px`;
    menu.style.left = `${left}px`;
  }, []);

  useLayoutEffect(() => {
    if (open) {
      place();
      itemsOf(list.current)[0]?.focus({ preventScroll: true });
    }
  }, [open, place]);

  // A press outside and a resize close the list. A scroll moves the list with its button, so a
  // reply that streams does not close it. The scroll closes it when the button leaves the window
  // or the box that scrolls around it. None of them moves the focus.
  useEffect(() => {
    if (!open) {
      return;
    }
    const scrollBox = scrollBoxOf(button.current);
    const close = (): void => setOpen(false);
    const outside = (event: PointerEvent): void => {
      const target = event.target as Node | null;
      if (target !== null && (button.current?.contains(target) || list.current?.contains(target))) {
        return;
      }
      close();
    };
    const follow = (): void => {
      const rect = button.current?.getBoundingClientRect();
      const page: Edges = { top: 0, left: 0, bottom: window.innerHeight, right: window.innerWidth };
      const gone =
        rect === undefined ||
        isOutside(rect, page) ||
        (scrollBox !== null && isOutside(rect, scrollBox.getBoundingClientRect()));
      if (gone) {
        close();
        return;
      }
      place();
    };
    document.addEventListener("pointerdown", outside);
    window.addEventListener("scroll", follow, true);
    window.addEventListener("resize", close);
    return () => {
      document.removeEventListener("pointerdown", outside);
      window.removeEventListener("scroll", follow, true);
      window.removeEventListener("resize", close);
    };
  }, [open, place]);

  const toggle = (): void => {
    if (open) {
      setOpen(false);
      return;
    }
    setHost(button.current?.closest("dialog") ?? document.body);
    setOpen(true);
  };

  // Closes the list and gives the focus to the button. The choice runs after the list is gone.
  const close = (): void => {
    setOpen(false);
    button.current?.focus();
  };

  const choose = (item: MenuItem): void => {
    close();
    item.onSelect();
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>): void => {
    const all = itemsOf(list.current);
    const index = all.indexOf(document.activeElement as HTMLButtonElement);
    switch (event.key) {
      case "ArrowDown":
        event.preventDefault();
        all[(index + 1) % all.length]?.focus();
        break;
      case "ArrowUp":
        event.preventDefault();
        all[(index - 1 + all.length) % all.length]?.focus();
        break;
      case "Home":
        event.preventDefault();
        all[0]?.focus();
        break;
      case "End":
        event.preventDefault();
        all[all.length - 1]?.focus();
        break;
      case "Escape":
        // The dialog around the list stays open: the key is used here.
        event.preventDefault();
        event.stopPropagation();
        close();
        break;
      case "Tab":
        // The browser goes on from the button, so the focus moves on as Tab says.
        setOpen(false);
        button.current?.focus();
        break;
    }
  };

  return (
    <>
      <IconButton
        ref={button}
        label={label}
        variant="quiet"
        size="small"
        hideTooltip
        className={className}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        onClick={toggle}
      >
        <IconMore size={16} />
      </IconButton>
      {open && host !== null
        ? createPortal(
            <div ref={list} id={listId} role="menu" aria-label={label} className={styles.menu} onKeyDown={onKeyDown}>
              {items.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  role="menuitem"
                  tabIndex={-1}
                  className={styles.item}
                  onClick={() => choose(item)}
                >
                  {item.label}
                </button>
              ))}
            </div>,
            host,
          )
        : null}
    </>
  );
}
