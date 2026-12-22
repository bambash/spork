import { useCallback, useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useLocation, useRoute } from "wouter";

import { useApiClient } from "../../api/provider";
import type { ConversationSummary } from "../../api/types.gen";
import { useHoldGenerating } from "../../app/generating";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { EmptyState } from "../../ui/EmptyState";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { IconNavigation } from "../../ui/icons";
import { Spinner } from "../../ui/Spinner";
import type { ClipboardWriter } from "../../ui/useCopy";
import { PageActions } from "../../shell/Page";
import { useFleet } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { useChatDraft } from "./chatDraft";
import { ChatSession, type ChatTarget, type SaveTrouble } from "./chatSession";
import { ConversationPanel } from "./ConversationPanel";
import { ConversationView } from "./ConversationView";
import { useChatHistory, useRenameConversation, type ChatHistory } from "./conversations";
import { DeleteConversation } from "./DeleteConversation";
import { hasReplyText, type Exchange } from "./exchange";
import { pageScroller, type LogScroller } from "./followEnd";
import { chooseTarget, modelRows } from "./ModelChoice";
import { NoModel, NoModelLine } from "./NoModel";
import { RenameConversation } from "./RenameConversation";
import { ReplaceReply } from "./ReplaceReply";
import { animationFrame, type FrameScheduler } from "./replyReader";
import { SaveNotice } from "./SaveNotice";
import { useWide } from "./useWide";
import styles from "./Chat.module.css";

// The clock of the speed. performance.now() is the one that does not jump.
const defaultNow = (): number => performance.now();

/** Props of the chat page. */
export interface ChatProps {
  /** The clock in milliseconds, for the speed. Tests give their own. */
  readonly now?: () => number;
  /** Runs the update of a streamed reply on a frame. Tests give their own. */
  readonly frame?: FrameScheduler;
  /** Scrolls the log to its end. The page gives the document. Tests give their own. */
  readonly scroller?: LogScroller;
  /** Writes the copied text. Undefined means the browser's clipboard. Tests give their own. */
  readonly clipboard?: ClipboardWriter;
}

/**
 * The chat page. It keeps its conversations in the daemon when the daemon
 * keeps them. The address holds the ID of the open one. Without a ready model
 * it says why, and where to load a model.
 */
export function Chat(props: ChatProps) {
  const t = useT();
  const history = useChatHistory();
  if (history.mode === "checking") {
    return (
      <div className={styles.chat}>
        <p className={styles.quiet}>
          <Spinner size={16} /> {t("chat.checking")}
        </p>
      </div>
    );
  }
  return <ChatPage {...props} history={history} />;
}

/** Props of the page once the store is known. */
interface ChatPageProps extends ChatProps {
  readonly history: ChatHistory;
}

/** The session that the page shows, with the key that its view takes. */
interface OpenChat {
  /** Changes with each conversation, so the view starts afresh. */
  readonly key: number;
  /** The ID in the address that this session answers to, or null for a new conversation. */
  readonly address: string | null;
  readonly session: ChatSession;
  /** The served name of the model that the person chose, or null for the page's choice. Another conversation starts without it. */
  readonly chosen: string | null;
  /** True when the address named the conversation, so the page loads it. It does not change when a new conversation gets its ID. */
  readonly stored: boolean;
}

/** The change of the last message, before it is sent. */
interface MessageEdit {
  /** The key of the conversation, as in OpenChat. */
  readonly key: number;
  /** The ID of the exchange that the message replaces. */
  readonly id: number;
  readonly text: string;
  /** True while the page asks before a reply is replaced. */
  readonly asking: boolean;
}

// The page of a conversation. The session outlives the component, so a reply
// that ends after the person leaves the page is still saved.
function ChatPage({ now = defaultNow, frame = animationFrame, scroller = pageScroller, clipboard, history }: ChatPageProps) {
  const t = useT();
  const client = useApiClient();
  const fleet = useFleet();
  const [, navigate] = useLocation();
  const [, params] = useRoute<{ id?: string }>("/chat/:id?");
  // The draft lives above the page, in memory, so a model swap, a load, a
  // failed fleet read and a visit to another page keep it. It is not stored anywhere else.
  const { draft, setDraft } = useChatDraft();
  const address = params?.id ?? null;
  const mode = history.mode;

  const make = (id: string | null): ChatSession =>
    new ChatSession({ client, now, frame, id, untitled: t("chat.untitled") });
  const [open, setOpen] = useState<OpenChat>(() => ({
    key: 0,
    address,
    session: make(address),
    chosen: null,
    stored: address !== null,
  }));
  if (open.address !== address) {
    // The page changed the address itself when the daemon gave the ID. The session then stays.
    setOpen(
      address !== null && open.session.getState().id === address
        ? { ...open, address }
        : { key: open.key + 1, address, session: make(address), chosen: null, stored: address !== null },
    );
  }
  const [focusKey, setFocusKey] = useState(-1);
  const { session } = open;
  const state = useSyncExternalStore(session.subscribe, session.getState);
  // The edit has its own text, so the draft stays as it was. It counts only while its exchange is the
  // last one of the open conversation. Another conversation or a reload of this one ends it.
  const [started, setStarted] = useState<MessageEdit | null>(null);
  const last = state.exchanges.at(-1);
  const edit = started !== null && started.key === open.key && started.id === last?.id ? started : null;
  const leaving = useRef<Promise<void>>(Promise.resolve());
  // The text of the filter and the conversation that is being renamed. The page keeps them; they are not stored.
  const [filter, setFilter] = useState("");
  const [renaming, setRenaming] = useState<ConversationSummary | null>(null);
  // The row that was renamed last, and a count that makes each rename a new request for focus.
  const [renamedRow, setRenamedRow] = useState({ id: "", count: 0 });
  const renameStored = useRenameConversation();

  // The list stands beside the conversation when the window is wide. Otherwise it is a drawer.
  // The drawer closes when the window becomes wide, so it does not come back later.
  const wide = useWide();
  const [seenWide, setSeenWide] = useState(wide);
  const [drawerOpen, setDrawerOpen] = useState(false);
  if (seenWide !== wide) {
    setSeenWide(wide);
    if (wide) {
      setDrawerOpen(false);
    }
  }
  const listed = mode === "on" || mode === "failed";
  const newButton = useRef<HTMLButtonElement>(null);
  const [focusNew, setFocusNew] = useState(0);
  const [asking, setAsking] = useState<ConversationSummary | null>(null);

  // Keeps the session's saves in step with the setting. It writes nothing while the setting is not on.
  useEffect(() => {
    session.setKeep(mode === "on");
  }, [session, mode]);

  // Leaving the page, or opening another conversation, ends a reply that runs and saves it.
  // The close starts at once, so the frame of the reply is dropped now. A later load waits for every close before it.
  useEffect(
    () => () => {
      // A close that fails must not leave the chain rejected: the next load would never run.
      const closing = session.close().catch(() => undefined);
      leaving.current = Promise.all([leaving.current, closing]).then(() => undefined);
    },
    [session],
  );

  // A stored conversation loads once the one that was left has saved. A failed list still lets the page read one.
  const loadKind = state.load.kind;
  useEffect(() => {
    if (loadKind !== "loading" || (mode !== "on" && mode !== "failed")) {
      return;
    }
    let live = true;
    void leaving.current.then(() => {
      if (live) {
        void session.load();
      }
    });
    return () => {
      live = false;
    };
  }, [session, loadKind, mode]);

  // The daemon gave the ID of a new conversation: the address takes it, without a history entry.
  useEffect(() => {
    if (open.address === address && state.id !== null && state.id !== address) {
      navigate(`/chat/${encodeURIComponent(state.id)}`, { replace: true });
    }
  }, [open.address, address, state.id, navigate]);

  // The list names a newer revision of the open conversation: another window saved it.
  const summary = state.id === null ? undefined : history.chats.find((chat) => chat.id === state.id);
  const revision = summary?.revision;
  useEffect(() => {
    if (revision !== undefined) {
      session.noticeRevision(revision);
    }
  }, [session, revision]);

  // The pass shows that a model generates while the page reads a reply.
  useHoldGenerating(state.streaming);

  // A failed read keeps the last data, so the page must not keep the old model.
  const instances = fleet.isError ? [] : (fleet.data?.instances ?? []);
  const ready = chooseTarget(instances, open.chosen, state.model);
  const target: ChatTarget | null = ready;
  // The rows of the model list. The button of the box names the chosen one.
  const models = modelRows(instances, ready);

  // The notice above the box: a refused save, or the setting turned off while this conversation is open.
  // A new conversation with the setting off shows nothing, as before.
  const offElsewhere: SaveTrouble = { kind: "off" };
  const trouble = state.trouble ?? (mode === "off" && state.id !== null ? offElsewhere : null);
  const notice =
    trouble === null ? null : (
      <SaveNotice
        trouble={trouble}
        streaming={state.streaming}
        reloading={state.reloading}
        writing={state.writing}
        onLoadAgain={() => void session.load()}
        onSaveAgain={() => session.saveAgain()}
        onKeepAsNew={() => session.keepAsNew()}
      />
    );
  // A failed read of the list, with the list in the drawer, is said above the page's content.
  const readFailed =
    mode === "failed" && !wide ? (
      <Notice
        kind="failure"
        title={t("chat.list.readFailed")}
        actions={
          <Button size="small" onClick={history.retry}>
            {t("action.tryAgain")}
          </Button>
        }
      />
    ) : null;

  const canSend = ready !== null && !state.reloading;
  const sendEdit = (): void => {
    if (edit === null || target === null || !canSend) {
      return;
    }
    void session.send(edit.text, target, edit.id);
    setStarted(null);
  };
  const sendDraft = (): void => {
    if (edit !== null) {
      if (!canSend || edit.text.trim() === "") {
        return;
      }
      // The question comes before a reply with text is replaced. Its answer is the only way to send.
      if (last !== undefined && hasReplyText(last)) {
        setStarted({ ...edit, asking: true });
      } else {
        sendEdit();
      }
      return;
    }
    if (target === null || draft.trim() === "") {
      return;
    }
    void session.send(draft, target);
    setDraft("");
  };
  const beginEdit = useCallback(
    (exchange: Exchange): void => setStarted({ key: open.key, id: exchange.id, text: exchange.prompt, asking: false }),
    [open.key],
  );
  const sendAgain = useCallback(
    (exchange: Exchange): void => {
      if (target !== null) {
        void session.send(exchange.prompt, target);
      }
    },
    [session, target],
  );
  // Try again sends the message of the reply and drops that reply. The box keeps its text.
  const tryAgain = useCallback(
    (exchange: Exchange): void => {
      if (target !== null) {
        void session.send(exchange.prompt, target, exchange.id);
      }
    },
    [session, target],
  );

  const startNew = (): void => {
    setFocusKey(open.key + 1);
    if (address !== null) {
      navigate("/chat");
    } else {
      setOpen({ key: open.key + 1, address: null, session: make(null), chosen: null, stored: false });
    }
  };

  // The open conversation was deleted: a new one takes its place. Another one leaves the focus on the list's new button.
  const onDeleted = (chat: ConversationSummary): void => {
    setAsking(null);
    if (chat.id === state.id) {
      // The drawer is modal: it must close, or the new conversation stays behind it.
      setDrawerOpen(false);
      session.discard();
      startNew();
    } else {
      setFocusNew((count) => count + 1);
    }
  };

  // Without the store, a kept conversation cannot open: the page says so, and offers the way on.
  const storeOff = mode === "off" || mode === "unavailable";
  let body: ReactNode;
  // True when the conversation is drawn, and its box says the notices above it.
  let conversationShown = false;
  if (state.load.kind === "loading") {
    body = storeOff ? (
      <EmptyState
        title={t("chat.off.title")}
        action={
          <>
            <Link href="/settings">{t("action.openSettings")}</Link> <Link href="/chat">{t("action.newConversation")}</Link>
          </>
        }
      >
        {t("chat.off.hint")}
      </EmptyState>
    ) : (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("chat.opening")}
      </p>
    );
  } else if (state.load.kind === "notFound") {
    body = (
      <EmptyState title={t("chat.notFound.title")} action={<Link href="/chat">{t("action.newConversation")}</Link>}>
        {t("chat.notFound.hint")}
      </EmptyState>
    );
  } else if (state.load.kind === "failed") {
    body = (
      <Notice
        kind="failure"
        title={t("chat.openFailed")}
        actions={
          <Button size="small" onClick={() => void session.load()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, state.load.error)}
      </Notice>
    );
  } else if (ready === null && state.exchanges.length === 0) {
    body = <NoModel fleet={fleet} />;
  } else {
    conversationShown = true;
    const note = (
      <>
        {readFailed}
        {notice}
        {ready === null ? <NoModelLine fleet={fleet} /> : null}
      </>
    );
    body = (
      <ConversationView
        key={open.key}
        canSend={canSend}
        exchanges={state.exchanges}
        streaming={state.streaming}
        reading={state.reading}
        draft={edit?.text ?? draft}
        onDraftChange={edit === null ? setDraft : (text) => setStarted({ ...edit, text })}
        onSend={sendDraft}
        onStop={() => session.stop()}
        editing={edit !== null}
        onEdit={beginEdit}
        onCancelEdit={() => setStarted(null)}
        onSendAgain={sendAgain}
        onTryAgain={tryAgain}
        models={models}
        onChooseModel={(servedName) => setOpen({ ...open, chosen: servedName })}
        settings={state.settings}
        onSettings={(next) => session.setSettings(next)}
        thinkingSwitch={ready?.thinking_switch ?? false}
        note={note}
        takeFocus={open.key === focusKey}
        focusIfFree={open.stored}
        scroller={scroller}
        clipboard={clipboard}
      />
    );
  }

  // The open conversation is renamed through its session, so that its next save has the new revision.
  // Another one is renamed in the store.
  const renameChat = (chat: ConversationSummary, title: string): Promise<void> => {
    const done = chat.id === state.id ? session.rename(title) : renameStored(chat.id, title);
    // The row may move to another day, so its menu button is found again after the list renders.
    return done.then(() => setRenamedRow((previous) => ({ id: chat.id, count: previous.count + 1 })));
  };

  // New conversation sits in the page actions when the list is not beside the page, once the conversation has a message.
  const showNew = conversationShown && state.exchanges.length > 0 && !(listed && wide);
  const panel = (
    <ConversationPanel
      history={history}
      openId={state.id}
      newButton={newButton}
      focusNew={focusNew}
      filter={filter}
      onFilter={setFilter}
      renamedRow={renamedRow}
      onNew={() => {
        setDrawerOpen(false);
        startNew();
      }}
      onOpen={() => setDrawerOpen(false)}
      onRename={setRenaming}
      onDelete={setAsking}
    />
  );
  return (
    <div className={styles.page} data-list={(listed && wide) || undefined}>
      {listed && wide ? <div className={styles.side}>{panel}</div> : null}
      <div className={styles.chat}>
        {conversationShown ? null : readFailed}
        {body}
      </div>
      {(listed && !wide) || showNew ? (
        <PageActions>
          {listed && !wide ? (
            <Button
              size="small"
              icon={<IconNavigation size={16} />}
              aria-haspopup="dialog"
              aria-expanded={drawerOpen}
              onClick={() => setDrawerOpen(true)}
            >
              {t("chat.list.label")}
            </Button>
          ) : null}
          {showNew ? (
            <Button size="small" variant="quiet" disabled={state.streaming} onClick={startNew}>
              {t("action.newConversation")}
            </Button>
          ) : null}
        </PageActions>
      ) : null}
      {listed && !wide ? (
        <Dialog open={drawerOpen} onClose={() => setDrawerOpen(false)} title={t("chat.list.label")} variant="drawer">
          {/* The drawer body has no side inset, so the list takes the inset of the drawer's title. */}
          <div className={styles.drawerList}>{panel}</div>
        </Dialog>
      ) : null}
      <RenameConversation asking={renaming} onClose={() => setRenaming(null)} onRename={renameChat} />
      <DeleteConversation asking={asking} onClose={() => setAsking(null)} onDeleted={onDeleted} />
      <ReplaceReply
        open={edit !== null && edit.asking}
        canSend={canSend}
        onClose={() => setStarted((value) => (value === null ? null : { ...value, asking: false }))}
        onReplace={sendEdit}
      />
    </div>
  );
}
