import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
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
  useLayoutEffect(() => {
    const anchor = button.current;
    const menu = list.current;
    if (!open || anchor === null || menu === null) {
      return;
    }
    const rect = anchor.getBoundingClientRect();
    const below = rect.bottom + GAP;
    const fits = below + menu.offsetHeight + EDGE <= window.innerHeight;
    const top = fits ? below : Math.max(EDGE, rect.top - GAP - menu.offsetHeight);
    const left = Math.max(EDGE, Math.min(rect.right - menu.offsetWidth, window.innerWidth - menu.offsetWidth - EDGE));
    menu.style.top = `${top}px`;
    menu.style.left = `${left}px`;
    itemsOf(menu)[0]?.focus({ preventScroll: true });
  }, [open]);

  // A press outside, a scroll and a resize close the list. They do not move the focus.
  useEffect(() => {
    if (!open) {
      return;
    }
    const close = (): void => setOpen(false);
    const outside = (event: PointerEvent): void => {
      const target = event.target as Node | null;
      if (target !== null && (button.current?.contains(target) || list.current?.contains(target))) {
        return;
      }
      close();
    };
    document.addEventListener("pointerdown", outside);
    window.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    return () => {
      document.removeEventListener("pointerdown", outside);
      window.removeEventListener("scroll", close, true);
      window.removeEventListener("resize", close);
    };
  }, [open]);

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
