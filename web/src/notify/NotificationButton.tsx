import { useEffect, useId, useRef, useState } from "react";

import type { NotificationEntry } from "../api/types.gen";
import { useT } from "../strings";
import { Button, IconButton } from "../ui/Button";
import { Dialog } from "../ui/Dialog";
import { EmptyState } from "../ui/EmptyState";
import { IconBell, IconClose } from "../ui/icons";
import { Notice } from "../ui/Notice";
import { Spinner } from "../ui/Spinner";
import { EntryView } from "./EntryView";
import { textOf } from "./kinds";
import styles from "./Notifications.module.css";
import { useNotificationsState } from "./NotificationsProvider";
import { ageText, useDismiss, useDismissAll, useMarkAllRead, useNotifications } from "./notifyData";

/** One item of the list. */
function ListItem({
  entry,
  onNavigate,
  onDismiss,
}: {
  readonly entry: NotificationEntry;
  readonly onNavigate: () => void;
  readonly onDismiss: (id: string) => void;
}) {
  const t = useT();
  const titleId = useId();
  // The age is read once when the item shows. It does not tick on its own.
  const [now] = useState(() => Date.now());
  return (
    <li className={styles.item} aria-labelledby={titleId}>
      <EntryView entry={entry} place="list" titleId={titleId} onNavigate={onNavigate} onHold={() => {}} />
      <div className={styles.side}>
        <time className={styles.age} dateTime={entry.created_at}>
          {ageText(t, entry.created_at, now)}
        </time>
        <IconButton
          label={t("notify.dismissOne", { title: textOf(t, entry).title })}
          variant="quiet"
          size="small"
          onClick={() => onDismiss(entry.id)}
        >
          <IconClose size={16} />
        </IconButton>
      </div>
    </li>
  );
}

/**
 * The list of the notifications, in a dialog. Opening it marks every
 * notification read, once per opening: a failed request is not sent again.
 */
function NotificationPanel({ open, onClose }: { readonly open: boolean; readonly onClose: () => void }) {
  const t = useT();
  const list = useNotifications();
  const dismiss = useDismiss();
  const dismissAll = useDismissAll();
  const { mutate: markAllRead, isPending: marking } = useMarkAllRead();
  // True once this opening has asked for the read. It is cleared when the list closes.
  const asked = useRef(false);
  // A change that failed shows a notice. The next change that succeeds clears it.
  const [failed, setFailed] = useState(false);
  const unread = list.data?.unread ?? 0;

  useEffect(() => {
    if (!open) {
      asked.current = false;
      return;
    }
    if (unread > 0 && !marking && !asked.current) {
      asked.current = true;
      markAllRead(undefined, { onError: () => setFailed(true), onSuccess: () => setFailed(false) });
    }
  }, [open, unread, marking, markAllRead]);

  // Closing the list clears its notice. The next opening starts clean.
  const close = (): void => {
    setFailed(false);
    onClose();
  };

  const onDismiss = (id: string): void => {
    dismiss.mutate(id, { onError: () => setFailed(true), onSuccess: () => setFailed(false) });
  };
  const onDismissAll = (): void => {
    dismissAll.mutate(undefined, { onError: () => setFailed(true), onSuccess: () => setFailed(false) });
  };

  const entries = list.data?.notifications ?? [];
  return (
    <Dialog
      open={open}
      onClose={close}
      title={t("notify.panel.title")}
      actions={
        entries.length > 0 ? (
          <Button onClick={onDismissAll} busy={dismissAll.isPending}>
            {t("notify.dismissAll")}
          </Button>
        ) : undefined
      }
    >
      {failed ? <Notice kind="failure" title={t("notify.list.failed")} /> : null}
      {list.isPending ? (
        <p className={styles.loading}>
          <Spinner size={16} /> {t("notify.loading")}
        </p>
      ) : list.isError && !list.data ? (
        <Notice kind="failure" title={t("notify.readFailed")} />
      ) : entries.length === 0 ? (
        <EmptyState title={t("notify.empty.title")}>{t("notify.empty.body")}</EmptyState>
      ) : (
        <ul role="list" className={styles.list}>
          {entries.map((entry) => (
            <ListItem key={entry.id} entry={entry} onNavigate={close} onDismiss={onDismiss} />
          ))}
        </ul>
      )}
    </Dialog>
  );
}

/**
 * The bell in the masthead. Its name says the number of unread
 * notifications, and a small count shows it in sight. It opens the list.
 */
export function NotificationButton() {
  const t = useT();
  const { panelOpen, setPanelOpen } = useNotificationsState();
  const unread = useNotifications().data?.unread ?? 0;
  return (
    <>
      <IconButton
        label={unread > 0 ? t("notify.button.unread", { count: unread }) : t("notify.button")}
        variant="quiet"
        className={styles.button}
        aria-haspopup="dialog"
        aria-expanded={panelOpen}
        onClick={() => setPanelOpen(true)}
      >
        <IconBell />
        {unread > 0 ? (
          <span className={styles.count} aria-hidden="true">
            {unread > 99 ? "99+" : unread}
          </span>
        ) : null}
      </IconButton>
      <NotificationPanel open={panelOpen} onClose={() => setPanelOpen(false)} />
    </>
  );
}
