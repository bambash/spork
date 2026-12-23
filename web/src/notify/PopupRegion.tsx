import { useEffect, useId, useLayoutEffect, useRef, useState, type FocusEvent, type KeyboardEvent } from "react";

import { NotifySeverityInfo, NotifySeverityProblem, type NotificationEntry } from "../api/types.gen";
import { PAGE_TITLE_ID } from "../shell/Page";
import { useT } from "../strings";
import { IconButton } from "../ui/Button";
import { cx } from "../ui/cx";
import { IconClose } from "../ui/icons";
import { EntryView } from "./EntryView";
import { textOf } from "./kinds";
import styles from "./Notifications.module.css";
import { useNotificationsState } from "./NotificationsProvider";

/** How long a popup of severity info with no action stays, in milliseconds. */
export const INFO_MS = 12_000;

interface PopupCardProps {
  readonly entry: NotificationEntry;
  readonly onClose: (id: string) => void;
  readonly onExpire: (id: string) => void;
  readonly onOpenList: () => void;
}

/**
 * One popup. A card of severity info with no action leaves after INFO_MS,
 * and the time starts again while the pointer or the focus is in it, or
 * while its action holds it. Every other card stays until it is closed.
 */
function PopupCard({ entry, onClose, onExpire, onOpenList }: PopupCardProps) {
  const t = useT();
  const titleId = useId();
  const pointer = useRef(false);
  const focus = useRef(false);
  const [held, setHeld] = useState(false);
  const [actionHeld, setActionHeld] = useState(false);
  const leaves = entry.severity === NotifySeverityInfo && entry.action === "";

  useEffect(() => {
    if (!leaves || held || actionHeld) {
      return;
    }
    const timer = setTimeout(() => onExpire(entry.id), INFO_MS);
    return () => clearTimeout(timer);
  }, [leaves, held, actionHeld, entry.id, onExpire]);

  const sync = (): void => setHeld(pointer.current || focus.current);
  const onBlur = (event: FocusEvent<HTMLElement>): void => {
    if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
      focus.current = false;
      sync();
    }
  };

  return (
    <article
      aria-labelledby={titleId}
      className={cx(styles.card, styles[entry.severity])}
      data-severity={entry.severity}
      onPointerEnter={() => {
        pointer.current = true;
        sync();
      }}
      onPointerLeave={() => {
        pointer.current = false;
        sync();
      }}
      onFocus={() => {
        focus.current = true;
        sync();
      }}
      onBlur={onBlur}
    >
      <EntryView
        entry={entry}
        place="popup"
        titleId={titleId}
        onNavigate={() => onClose(entry.id)}
        onHold={setActionHeld}
        onOpenList={() => {
          onClose(entry.id);
          onOpenList();
        }}
      />
      {/* No tooltip: an open one takes the Escape that closes the popup (D1431). */}
      <IconButton
        label={t("action.close")}
        variant="quiet"
        size="small"
        hideTooltip
        className={styles.close}
        onClick={() => onClose(entry.id)}
      >
        <IconClose size={16} />
      </IconButton>
    </article>
  );
}

/** Props of the stack of popups. */
export interface PopupStackProps {
  /** The popups, the newest first. */
  readonly popups: readonly NotificationEntry[];
  /** The newest notification that showed. The live regions read it. */
  readonly latest: NotificationEntry | null;
  readonly onClose: (id: string) => void;
  readonly onExpire: (id: string) => void;
  readonly onOpenList: () => void;
}

/**
 * The popups at the bottom right of the window, and two live regions that
 * read the newest one: polite, or assertive for a problem. The live regions
 * stay in the page, so a screen reader hears a text that arrives in them.
 *
 * One popup shows in a narrow window or on the Chat page. It is the newest,
 * unless the focus is in another one: that one stays shown until the focus
 * leaves it. Escape closes the popup that has the focus.
 *
 * The focus never moves into a popup. When the popup with the focus leaves,
 * the focus goes back to the element that had it before the region, else to
 * the page title. If the focus is elsewhere by then, it stays there (D1431).
 */
export function PopupStack({ popups, latest, onClose, onExpire, onOpenList }: PopupStackProps) {
  const t = useT();
  // The card that has the focus, for the choice of the shown card.
  const [focusedId, setFocusedId] = useState<string | null>(null);
  // The same card, until its focus has been given back.
  const focusIn = useRef<string | null>(null);
  // The element that had the focus before it came into the region.
  const before = useRef<HTMLElement | null>(null);
  // The item of the card that has the focus, to tell whether the focus is still inside it.
  const focusItem = useRef<HTMLElement | null>(null);
  const newest = popups[0];
  const shownId = popups.some((entry) => entry.id === focusedId) ? focusedId : (newest?.id ?? null);
  // The live regions read the newest notification only while its popup is shown. Once it leaves, the text is gone.
  const shown = latest && popups.some((entry) => entry.id === latest.id) ? latest : null;
  const announced = shown ? textOf(t, shown) : null;
  const text = announced ? t("notify.announce", { title: announced.title, body: announced.body }) : "";
  const urgent = shown?.severity === NotifySeverityProblem;

  // A card that leaves takes the focus with it. The focus goes back to where it was before the region.
  useLayoutEffect(() => {
    if (focusIn.current === null || popups.some((entry) => entry.id === focusIn.current)) {
      return;
    }
    focusIn.current = null;
    const target = before.current;
    before.current = null;
    const free = (): boolean => document.activeElement === null || document.activeElement === document.body;
    if (!free()) {
      return;
    }
    if (target?.isConnected) {
      target.focus({ preventScroll: true });
    }
    if (free()) {
      document.getElementById(PAGE_TITLE_ID)?.focus({ preventScroll: true });
    }
  }, [popups]);

  // A focused control that React removes sends no blur, so the card keeps the choice. This effect runs after the
  // give-back effect above. A card that left while it had the focus gets the focus back first, and only then is its choice cleared.
  // eslint-disable-next-line react-hooks/exhaustive-deps -- the set is guarded by focusedId, so the effect cannot repeat it.
  useLayoutEffect(() => {
    if (focusedId === null) {
      return;
    }
    const item = focusItem.current;
    if (item?.isConnected && item.contains(document.activeElement)) {
      return;
    }
    focusIn.current = null;
    focusItem.current = null;
    setFocusedId(null);
  });

  // A card's own content can remove its focused control with no render of this stack and no blur. The observer sees
  // that removal and lets the card go. A card that left is not handled here: the give-back effect has run already,
  // and the card is no longer connected, so this callback does nothing for it.
  const list = useRef<HTMLOListElement | null>(null);
  const hasPopups = popups.length > 0;
  useEffect(() => {
    const element = list.current;
    if (element === null) {
      return;
    }
    const observer = new MutationObserver(() => {
      const item = focusItem.current;
      if (focusIn.current === null || item === null || !item.isConnected || item.contains(document.activeElement)) {
        return;
      }
      focusIn.current = null;
      before.current = null;
      focusItem.current = null;
      setFocusedId(null);
    });
    observer.observe(element, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [hasPopups]);

  const onFocusCard = (id: string, event: FocusEvent<HTMLElement>): void => {
    focusIn.current = id;
    focusItem.current = event.currentTarget;
    setFocusedId(id);
    const from = event.relatedTarget;
    const region = event.currentTarget.closest("[data-popups]");
    if (from instanceof HTMLElement && !region?.contains(from)) {
      before.current = from;
    }
  };

  // The focus left the region. A focus that moves between cards, or a window that loses the focus, keeps the choice.
  const onBlurRegion = (event: FocusEvent<HTMLElement>): void => {
    const next = event.relatedTarget;
    if (next instanceof Node && event.currentTarget.contains(next)) {
      return;
    }
    if (event.currentTarget.contains(document.activeElement)) {
      return;
    }
    // The focus came from the body, or it left the region. The element of an earlier visit is no longer the one before it.
    before.current = null;
    focusIn.current = null;
    focusItem.current = null;
    setFocusedId(null);
  };

  const onKeyDownCard = (id: string, event: KeyboardEvent<HTMLElement>): void => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      onClose(id);
    }
  };

  return (
    <>
      {popups.length > 0 ? (
        <section aria-label={t("notify.region")} className={styles.region} data-popups="" onBlur={onBlurRegion}>
          <ol ref={list} role="list" className={styles.stack}>
            {popups.map((entry) => (
              <li
                key={entry.id}
                data-shown={entry.id === shownId ? "" : undefined}
                onFocus={(event) => onFocusCard(entry.id, event)}
                onKeyDown={(event) => onKeyDownCard(entry.id, event)}
              >
                <PopupCard entry={entry} onClose={onClose} onExpire={onExpire} onOpenList={onOpenList} />
              </li>
            ))}
          </ol>
        </section>
      ) : null}
      {/* The text sits in a keyed span: a new notification is a new text node, so a screen reader announces it even when the words are the same. */}
      <div className="visually-hidden" aria-live="polite" aria-atomic="true" data-live="polite">
        {shown && !urgent ? <span key={shown.id}>{text}</span> : null}
      </div>
      <div className="visually-hidden" aria-live="assertive" aria-atomic="true" data-live="assertive">
        {shown && urgent ? <span key={shown.id}>{text}</span> : null}
      </div>
    </>
  );
}

/** The popups of the page. */
export function PopupRegion() {
  const { popups, latest, closePopup, expirePopup, setPanelOpen } = useNotificationsState();
  return (
    <PopupStack
      popups={popups}
      latest={latest}
      onClose={closePopup}
      onExpire={expirePopup}
      onOpenList={() => setPanelOpen(true)}
    />
  );
}
