import { useQueryClient } from "@tanstack/react-query";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { useStreamStatus, useTopic } from "../api/provider";
import { queryKeys } from "../api/queries";
import {
  NotifyChangeDismissed,
  NotifyChangeRaised,
  NotifyChangeReloaded,
  NotifyChangeResolved,
  NotifyKindLoadFailed,
  NotifyKindSporkUpdate,
  TopicNotification,
  type NotificationEntry,
} from "../api/types.gen";
import { asChange, useMarkRead, useNotifications } from "./notifyData";

/** The most popups at once. A newer one pushes the oldest out of sight; it stays in the list. */
export const POPUP_MAX = 3;
/** A notification that is unread and younger than this when the list is read shows as a popup. */
export const FRESH_MS = 60_000;

/** Reports whether two notifications say that the same model did not load. */
function sameFailedLoad(a: NotificationEntry, b: NotificationEntry): boolean {
  const name = a.params["model_name"];
  return a.kind === NotifyKindLoadFailed && b.kind === NotifyKindLoadFailed && name !== undefined && name === b.params["model_name"];
}

/** The popups of the page and the panel of the list. */
export interface NotificationsState {
  /** The popups, the newest first. */
  readonly popups: readonly NotificationEntry[];
  /** The newest notification that showed as a popup. The live regions read it. */
  readonly latest: NotificationEntry | null;
  /** Closes a popup and marks its notification read. */
  readonly closePopup: (id: string) => void;
  /** Takes a popup out of sight and changes nothing else. */
  readonly expirePopup: (id: string) => void;
  readonly panelOpen: boolean;
  readonly setPanelOpen: (open: boolean) => void;
}

const noop = (): void => {};

const NotificationsContext = createContext<NotificationsState>({
  popups: [],
  latest: null,
  closePopup: noop,
  expirePopup: noop,
  panelOpen: false,
  setPanelOpen: noop,
});

/** Returns the popups of the page and the panel of the list. */
export function useNotificationsState(): NotificationsState {
  return useContext(NotificationsContext);
}

/**
 * Keeps the popups of the page. A notification shows once: when its event
 * arrives, or when a read of the list finds it unread and younger than
 * FRESH_MS. A notification that is dismissed or resolved leaves at once, and
 * no later event shows it again.
 */
export function NotificationsProvider({ children }: { readonly children: ReactNode }) {
  const list = useNotifications();
  const { mutate: markRead } = useMarkRead();
  const queryClient = useQueryClient();
  const stream = useStreamStatus();
  const [popups, setPopups] = useState<readonly NotificationEntry[]>([]);
  const [latest, setLatest] = useState<NotificationEntry | null>(null);
  const [panelOpen, setPanelOpen] = useState(false);
  // The IDs that showed, that were read in a list, or that are gone: none shows twice.
  const seen = useRef(new Set<string>());

  const show = useCallback((entry: NotificationEntry) => {
    if (seen.current.has(entry.id)) {
      return;
    }
    seen.current.add(entry.id);
    // A newer failure of a model takes the place of the older one. A popup never leaves under the focus (D1431).
    const held = document.querySelector("[data-popups]")?.contains(document.activeElement) === true;
    setPopups((old) => [entry, ...(held ? old : old.filter((other) => !sameFailedLoad(entry, other)))].slice(0, POPUP_MAX));
    setLatest(entry);
  }, []);

  /** Shows the entries of a read of the list that are fresh, unread and not seen yet. The first load and every later read use it. */
  const showFresh = useCallback(
    (entries: readonly NotificationEntry[]) => {
      const now = Date.now();
      // The list is newest first. The oldest shows first, so the newest ends on top.
      for (const entry of [...entries].reverse()) {
        // A notification with an action shows again after a reload while it is unread: its action may run.
        if (!entry.read && (entry.action !== "" || now - Date.parse(entry.created_at) < FRESH_MS)) {
          show(entry);
        } else {
          seen.current.add(entry.id);
        }
      }
    },
    [show],
  );

  const hide = useCallback((id: string) => {
    setPopups((old) => old.filter((entry) => entry.id !== id));
  }, []);

  const hideAll = useCallback(() => {
    // Every popup that leaves is gone for good: its ID counts as seen.
    setPopups((old) => {
      for (const entry of old) {
        seen.current.add(entry.id);
      }
      return [];
    });
  }, []);

  useEffect(() => {
    if (list.data) {
      showFresh(list.data.notifications);
    }
  }, [list.data, showFresh]);

  // The first connection of the stream can come after the list was read. An
  // event in between is then lost, so the list is read again once the stream is open.
  useEffect(() => {
    if (stream === "open") {
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications });
    }
  }, [stream, queryClient]);

  useTopic(TopicNotification, (event) => {
    const change = asChange(event.data);
    if (change === null) {
      return;
    }
    // The meta names the newer release of Spork, so a notice of one that comes, or any notice that leaves, reads it again.
    // A reload can bring in such a notice too, so it reads the meta again.
    if (
      (change.change === NotifyChangeRaised && change.entry?.kind === NotifyKindSporkUpdate) ||
      change.change === NotifyChangeResolved ||
      change.change === NotifyChangeReloaded
    ) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.meta });
    }
    if (change.change === NotifyChangeRaised && change.entry) {
      show(change.entry);
    } else if (change.change === NotifyChangeDismissed || change.change === NotifyChangeResolved) {
      if (change.id === "") {
        // All of them are gone: the IDs of the list count as seen too, so a later event cannot show them.
        for (const entry of list.data?.notifications ?? []) {
          seen.current.add(entry.id);
        }
        hideAll();
      } else {
        seen.current.add(change.id);
        hide(change.id);
      }
    }
  });

  const closePopup = useCallback(
    (id: string) => {
      hide(id);
      markRead(id);
    },
    [hide, markRead],
  );

  const value = useMemo<NotificationsState>(
    () => ({ popups, latest, closePopup, expirePopup: hide, panelOpen, setPanelOpen }),
    [popups, latest, closePopup, hide, panelOpen],
  );
  return <NotificationsContext.Provider value={value}>{children}</NotificationsContext.Provider>;
}
