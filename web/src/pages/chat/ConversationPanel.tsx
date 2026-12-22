import { useEffect, useId, type ReactNode, type RefObject } from "react";
import { Link } from "wouter";

import type { ConversationSummary } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Menu } from "../../ui/Menu";
import { IconPlus } from "../../ui/icons";
import { formatDate } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import type { ChatHistory } from "./conversations";
import { dayGroups, type DayGroup } from "./conversations";
import styles from "./ConversationPanel.module.css";

/** Props of the list of the conversations. */
export interface ConversationPanelProps {
  readonly history: ChatHistory;
  /** The ID of the open conversation, or null. */
  readonly openId: string | null;
  /** The button of the new conversation. The page takes the focus to it after a delete. */
  readonly newButton: RefObject<HTMLButtonElement | null>;
  /** Changes each time the focus should go to the new conversation button. */
  readonly focusNew: number;
  readonly onNew: () => void;
  /** A row was chosen: the page can close what covers it. */
  readonly onOpen: () => void;
  readonly onDelete: (chat: ConversationSummary) => void;
}

// The heading of a day: the word for today and yesterday, else the date.
function headingOf(t: ReturnType<typeof useT>, group: DayGroup): string {
  if (group.day === "today") {
    return t("chat.list.today");
  }
  if (group.day === "yesterday") {
    return t("chat.list.yesterday");
  }
  return group.day === "undated" ? t("chat.list.undated") : (formatDate(group.date) ?? t("chat.list.undated"));
}

// One day of the list: its heading, and its conversations.
function Group({ group, openId, onOpen, onDelete }: { readonly group: DayGroup } & Pick<ConversationPanelProps, "openId" | "onOpen" | "onDelete">) {
  const t = useT();
  const headingId = useId();
  return (
    <section aria-labelledby={headingId} className={styles.group}>
      <p id={headingId} className={styles.heading}>
        {headingOf(t, group)}
      </p>
      <ul className={styles.rows}>
        {group.chats.map((chat) => {
          const open = chat.id === openId;
          return (
            <li key={chat.id} className={styles.row}>
              <Link
                href={`/chat/${encodeURIComponent(chat.id)}`}
                className={styles.entry}
                aria-current={open ? "page" : undefined}
                title={chat.title}
                onClick={onOpen}
              >
                {chat.title}
              </Link>
              <Menu
                label={t("chat.list.actions", { title: chat.title })}
                items={[{ id: "delete", label: t("chat.delete"), onSelect: () => onDelete(chat) }]}
              />
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** The list of the kept conversations, newest change first, in groups by day. */
export function ConversationPanel({ history, openId, newButton, focusNew, onNew, onOpen, onDelete }: ConversationPanelProps) {
  const t = useT();
  // The row that had the focus is gone after a delete, so the focus moves to the new button.
  useEffect(() => {
    if (focusNew > 0) {
      newButton.current?.focus();
    }
  }, [focusNew, newButton]);

  let body: ReactNode;
  if (history.mode === "failed") {
    body = (
      <Notice
        kind="failure"
        title={t("chat.list.readFailed")}
        actions={
          <Button size="small" onClick={history.retry}>
            {t("action.tryAgain")}
          </Button>
        }
      />
    );
  } else if (history.chats.length === 0) {
    body = <p className={styles.quiet}>{t("chat.list.empty")}</p>;
  } else {
    body = dayGroups(history.chats, history.readAt).map((group) => (
      <Group key={group.key} group={group} openId={openId} onOpen={onOpen} onDelete={onDelete} />
    ));
  }

  return (
    <nav aria-label={t("chat.list.label")} className={styles.panel}>
      <Button ref={newButton} variant="plain" size="small" icon={<IconPlus size={16} />} onClick={onNew}>
        {t("action.newConversation")}
      </Button>
      {body}
    </nav>
  );
}
