import { useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import { cx } from "./cx";
import styles from "./Tabs.module.css";

/** One tab and its panel. */
export interface TabItem {
  readonly id: string;
  readonly label: string;
  readonly content: ReactNode;
  readonly disabled?: boolean;
}

/** What opened a tab: a press, or an arrow, Home or End key. */
export type TabChange = "press" | "key";

/** Props of the tabs. */
export interface TabsProps {
  /** The label names the set of tabs for a screen reader. */
  readonly label: string;
  readonly tabs: readonly TabItem[];
  /** The open tab. Without it the tabs keep their own state. */
  readonly value?: string;
  /** The tab that is open at first, when `value` is not given. */
  readonly defaultValue?: string;
  /**
   * Runs when a tab opens. A caller that keeps a history replaces the entry
   * for a key: a run of arrow keys then makes one step back, not one per tab.
   */
  readonly onChange?: (id: string, by: TabChange) => void;
  readonly className?: string | undefined;
}

/**
 * Returns the tab that an arrow key moves to. It skips disabled tabs and
 * wraps at the ends. It returns undefined when no tab can take the focus.
 */
export function nextTab(
  tabs: readonly TabItem[],
  current: string,
  key: string,
): TabItem | undefined {
  const enabled = tabs.filter((tab) => !tab.disabled);
  if (enabled.length === 0) {
    return undefined;
  }
  const index = enabled.findIndex((tab) => tab.id === current);
  switch (key) {
    case "ArrowRight":
      return enabled[(index + 1) % enabled.length];
    case "ArrowLeft":
      return enabled[(index - 1 + enabled.length) % enabled.length];
    case "Home":
      return enabled[0];
    case "End":
      return enabled[enabled.length - 1];
    default:
      return undefined;
  }
}

/**
 * Views of one thing, one at a time. One tab is in the tab order; the arrow
 * keys, Home and End move between tabs and open the tab they reach.
 */
export function Tabs({ label, tabs, value, defaultValue, onChange, className }: TabsProps) {
  const baseId = useId();
  const list = useRef<HTMLDivElement>(null);
  const firstEnabled = tabs.find((tab) => !tab.disabled)?.id ?? "";
  const [own, setOwn] = useState(defaultValue ?? firstEnabled);
  const wanted = value ?? own;
  // A tab can disappear. The first tab that can open takes its place.
  const active = tabs.some((tab) => tab.id === wanted && !tab.disabled) ? wanted : firstEnabled;

  const select = (id: string, by: TabChange): void => {
    setOwn(id);
    onChange?.(id, by);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>): void => {
    const target = nextTab(tabs, active, event.key);
    if (!target) {
      return;
    }
    event.preventDefault();
    select(target.id, "key");
    const buttons = list.current?.querySelectorAll<HTMLElement>('[role="tab"]') ?? [];
    for (const button of buttons) {
      if (button.dataset.tab === target.id) {
        button.focus();
      }
    }
  };

  return (
    <div className={cx(styles.root, className)}>
      <div
        ref={list}
        role="tablist"
        aria-label={label}
        className={styles.list}
        onKeyDown={onKeyDown}
      >
        {tabs.map((tab) => {
          const selected = tab.id === active;
          return (
            <button
              key={tab.id}
              type="button"
              role="tab"
              id={`${baseId}-tab-${tab.id}`}
              data-tab={tab.id}
              data-label={tab.label}
              aria-selected={selected}
              aria-controls={`${baseId}-panel-${tab.id}`}
              tabIndex={selected ? 0 : -1}
              disabled={tab.disabled}
              className={styles.tab}
              onClick={(event) => {
                // WebKit does not focus a button on a click or a tap. The focus moves here, so the
                // page keeps the tab, and the scroll rule of the app does not take the change for a navigation.
                event.currentTarget.focus({ preventScroll: true });
                select(tab.id, "press");
              }}
            >
              {tab.label}
            </button>
          );
        })}
      </div>
      {tabs.map((tab) => (
        <div
          key={tab.id}
          role="tabpanel"
          id={`${baseId}-panel-${tab.id}`}
          aria-labelledby={`${baseId}-tab-${tab.id}`}
          hidden={tab.id !== active}
          tabIndex={0}
          className={styles.panel}
        >
          {tab.id === active ? tab.content : null}
        </div>
      ))}
    </div>
  );
}
