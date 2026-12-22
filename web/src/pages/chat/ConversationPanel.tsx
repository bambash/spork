import { useEffect, useId, useRef, type ReactNode, type RefObject } from "react";
import { Link } from "wouter";

import type { ConversationSummary } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Menu } from "../../ui/Menu";
import { IconPlus } from "../../ui/icons";
import { formatDate } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { TextField } from "../../ui/TextField";
import type { ChatHistory } from "./conversations";
import { dayGroups, filterChats, type DayGroup } from "./conversations";
import styles from "./ConversationPanel.module.css";

/** The list shows its filter from this many conversations: fewer rows need no search. */
export const FILTER_MIN_ROWS = 8;

/** Props of the list of the conversations. */
export interface ConversationPanelProps {
  readonly history: ChatHistory;
  /** The ID of the open conversation, or null. */
  readonly openId: string | null;
  /** The button of the new conversation. The page takes the focus to it after a delete. */
  readonly newButton: RefObject<HTMLButtonElement | null>;
  /** Changes each time the focus should go to the new conversation button. */
  readonly focusNew: number;
  /** The text of the filter. The page keeps it, so the drawer keeps it too. */
  readonly filter: string;
  readonly onFilter: (text: string) => void;
  /** The row that was renamed last. Its menu button takes the focus, wherever the row is now. count changes on each rename. */
  readonly renamedRow: { readonly id: string; readonly count: number };
  readonly onNew: () => void;
  /** A row was chosen: the page can close what covers it. */
  readonly onOpen: () => void;
  readonly onRename: (chat: ConversationSummary) => void;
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

/** Props of one day of the list. */
interface GroupProps extends Pick<ConversationPanelProps, "openId" | "onOpen" | "onRename" | "onDelete"> {
  readonly group: DayGroup;
}

// One day of the list: its heading, and its conversations.
function Group({ group, openId, onOpen, onRename, onDelete }: GroupProps) {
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
            <li key={chat.id} className={styles.row} data-chat={chat.id}>
              <Link
                href={`/chat/${encodeURIComponent(chat.id)}`}
                className={styles.entry}
                aria-current={open ? "page" : undefined}
                title={chat.title}
                onClick={(event) => {
                  // Some browsers do not focus a clicked link. The focus stays on the row in all of them.
                  event.currentTarget.focus();
                  onOpen();
                }}
              >
                {chat.title}
              </Link>
              <Menu
                label={t("chat.list.actions", { title: chat.title })}
                items={[
                  { id: "rename", label: t("chat.rename"), onSelect: () => onRename(chat) },
                  { id: "delete", label: t("chat.delete"), onSelect: () => onDelete(chat) },
                ]}
              />
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** The list of the kept conversations, newest change first, in groups by day. */
export function ConversationPanel({
  history,
  openId,
  newButton,
  focusNew,
  filter,
  onFilter,
  renamedRow,
  onNew,
  onOpen,
  onRename,
  onDelete,
}: ConversationPanelProps) {
  const t = useT();
  const fieldRef = useRef<HTMLInputElement>(null);
  const panelRef = useRef<HTMLElement>(null);
  // The row that had the focus is gone after a delete, so the focus moves to the new button.
  useEffect(() => {
    if (focusNew > 0) {
      newButton.current?.focus();
    }
  }, [focusNew, newButton]);

  // A rename can move the row to another day, which mounts it again. Its menu button takes the focus,
  // once now and once more when the list has read again, since the row moves only then.
  const rename = useRef({ count: 0, readAt: 0, moved: true });
  useEffect(() => {
    if (renamedRow.count === 0) {
      return;
    }
    const focusRow = (): void => {
      const row = Array.from(panelRef.current?.querySelectorAll<HTMLLIElement>("li[data-chat]") ?? []).find(
        (item) => item.dataset["chat"] === renamedRow.id,
      );
      row?.querySelector<HTMLButtonElement>("button")?.focus();
    };
    const state = rename.current;
    if (state.count !== renamedRow.count) {
      rename.current = { count: renamedRow.count, readAt: history.readAt, moved: false };
      focusRow();
    } else if (!state.moved && history.readAt !== state.readAt) {
      rename.current = { ...state, moved: true };
      focusRow();
    }
  }, [renamedRow, history.readAt]);

  // The filter is for a long list only. A short list keeps its rows in view, and the text does not apply to it.
  const filtering = history.chats.length >= FILTER_MIN_ROWS;
  const chats = filtering ? filterChats(history.chats, filter) : history.chats;
  const clear = (): void => {
    onFilter("");
    fieldRef.current?.focus();
  };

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
  } else if (chats.length === 0) {
    body = <p className={styles.quiet}>{t("chat.list.noMatch")}</p>;
  } else {
    body = dayGroups(chats, history.readAt).map((group) => (
      <Group key={group.key} group={group} openId={openId} onOpen={onOpen} onRename={onRename} onDelete={onDelete} />
    ));
  }

  return (
    <nav ref={panelRef} aria-label={t("chat.list.label")} className={styles.panel}>
      <Button ref={newButton} variant="plain" size="small" icon={<IconPlus size={16} />} onClick={onNew}>
        {t("action.newConversation")}
      </Button>
      {/* A plain text field with the search role: a search field would show its own clear control beside the page's one. */}
      {filtering && history.mode !== "failed" ? (
        <div className={styles.filter}>
          <TextField
            ref={fieldRef}
            type="text"
            role="searchbox"
            label={t("chat.filter.label")}
            hideLabel
            placeholder={t("chat.filter.label")}
            value={filter}
            onChange={(event) => onFilter(event.target.value)}
          />
          {filter === "" ? null : (
            <Button size="small" variant="quiet" onClick={clear}>
              {t("chat.filter.clear")}
            </Button>
          )}
        </div>
      ) : null}
      {body}
    </nav>
  );
}
