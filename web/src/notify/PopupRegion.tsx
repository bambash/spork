import { useEffect, useId, useRef, useState, type FocusEvent, type KeyboardEvent } from "react";

import { NotifySeverityInfo, NotifySeverityProblem, type NotificationEntry } from "../api/types.gen";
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
      <IconButton label={t("action.close")} variant="quiet" size="small" className={styles.close} onClick={() => onClose(entry.id)}>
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
 * The focus never moves to a popup. Escape closes the newest popup while the
 * focus is inside the region.
 */
export function PopupStack({ popups, latest, onClose, onExpire, onOpenList }: PopupStackProps) {
  const t = useT();
  const newest = popups[0];
  // The live regions read the newest notification only while its popup is shown. Once it leaves, the text is gone.
  const shown = latest && popups.some((entry) => entry.id === latest.id) ? latest : null;
  const announced = shown ? textOf(t, shown) : null;
  const text = announced ? t("notify.announce", { title: announced.title, body: announced.body }) : "";
  const urgent = shown?.severity === NotifySeverityProblem;
  const onKeyDown = (event: KeyboardEvent<HTMLElement>): void => {
    if (event.key === "Escape" && newest) {
      event.preventDefault();
      event.stopPropagation();
      onClose(newest.id);
    }
  };
  return (
    <>
      {popups.length > 0 ? (
        <section aria-label={t("notify.region")} className={styles.region} data-popups="" onKeyDown={onKeyDown}>
          <ol role="list" className={styles.stack}>
            {popups.map((entry) => (
              <li key={entry.id}>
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
