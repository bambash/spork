import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useLocation, useRoute } from "wouter";

import { useMutationState, useQueryClient } from "@tanstack/react-query";

import { useApiClient } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  NotifyKindLoadFailed,
  NotifyParamModelName,
  InstanceLoading,
  InstanceQueued,
  InstanceReady,
  InstanceStarting,
  InstanceStopping,
  ReplaceUnloadDone,
  ReplaceUnloadStarted,
  type ConversationSummary,
  type FleetResponse,
  type Instance,
  type Model,
} from "../../api/types.gen";
import { useHoldGenerating } from "../../app/generating";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { EmptyState } from "../../ui/EmptyState";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { IconNavigation } from "../../ui/icons";
import { Spinner } from "../../ui/Spinner";
import type { ClipboardWriter } from "../../ui/useCopy";
import { PageActions } from "../../shell/Page";
import { readyInstance, loadingInstance, useFleet, useModels, withoutDrafts } from "../serve/fleet";
import { CANCEL_KEY, useModelLoad } from "../serve/swap";
import { messageOf } from "../serve/Serve";
import { activeDownloads, rowStateOf, withoutDownloading } from "../models/rows";
import { PinnedDialog } from "../models/PinnedDialog";
import { useNotificationsState } from "../../notify/NotificationsProvider";
import { NO_NEW_CHAT, useChatDraft } from "./chatDraft";
import { ChatSession, type SaveTrouble } from "./chatSession";
import { ConversationPanel } from "./ConversationPanel";
import { ConversationView } from "./ConversationView";
import { useChatHistory, useRenameConversation, type ChatHistory } from "./conversations";
import { DeleteConversation } from "./DeleteConversation";
import { hasReplyText, type Exchange } from "./exchange";
import { pageScroller, type LogScroller } from "./followEnd";
import { chooseTarget, choiceName, type ChatChoice, type ChosenModel, type ModelRow } from "./ModelChoice";
import { ModelPicker, offReasonOf, unconfirmedOf, useDefaultReads } from "./ModelPicker";
import { LoadReply, saidOf } from "./LoadReply";
import { WaitStore, waitView, type LoadWait, type Outgoing } from "./loadWait";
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
  /** The model that the person chose, or null for the page's choice. Another conversation starts without it. */
  readonly chosen: ChosenModel | null;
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

/**
 * The queued load of a model that Stop may cancel: it waits behind the running
 * model, and its unload has not started. The rule is the one that the Models
 * page uses for its Cancel button. Null when Stop may not cancel it.
 */
function cancelableOf(instances: readonly Instance[], model: string): Instance | null {
  const row = rowStateOf({ id: model }, instances, null);
  return row.action === "cancel" ? row.instance : null;
}

/**
 * Reports whether the answer of a cancel says that the load goes on: nothing was canceled. A load past its wait
 * answers so, and so does a queued load whose unload has begun: the daemon then keeps the load. A "stopping"
 * answer is not this case: the page then shows the locked line of the Models page.
 */
function cancelLeavesLoad(answer: Instance): boolean {
  if (answer.state === InstanceStarting || answer.state === InstanceLoading || answer.state === InstanceReady) {
    return true;
  }
  return (
    answer.state === InstanceQueued &&
    (answer.replaces?.unload === ReplaceUnloadStarted || answer.replaces?.unload === ReplaceUnloadDone)
  );
}

/**
 * The line above the box: what a send does. A load names the model and the
 * model that it unloads first. With nothing loaded and an unload that is not
 * confirmed, it names that model. Empty when a send does nothing new.
 */
function lineOf(t: Translate, choice: ChatChoice, loaded: Instance | null, locked: boolean, unconfirmed: Instance | null): string {
  if (choice.kind === "loading") {
    // No message waits here: the page was left during a load, or another window started the load. The text in
    // the box is a draft, so the line does not say that it goes out.
    return t("chat.load.loading", { model: choice.instance.model_name });
  }
  if (choice.kind === "none" && unconfirmed !== null) {
    return t("chat.model.unloadFirst", { model: unconfirmed.model_name });
  }
  if (choice.kind !== "load") {
    return "";
  }
  if (locked) {
    return t("models.load.locked");
  }
  if (loaded === null || loaded.model === choice.model.id) {
    return t("chat.load.will", { model: choice.model.name });
  }
  return t("chat.load.willReplace", { model: choice.model.name, loaded: loaded.model_name });
}

/**
 * The longest time in milliseconds between the end of a failed load and its notification. The daemon raises it
 * right after the end, with the same clock. A later one belongs to another load of the model.
 */
const FAILURE_POPUP_MS = 10_000;

// The page of a conversation. The session outlives the component, so a reply
// that ends after the person leaves the page is still saved.
function ChatPage({ now = defaultNow, frame = animationFrame, scroller = pageScroller, clipboard, history }: ChatPageProps) {
  const t = useT();
  const client = useApiClient();
  const fleet = useFleet();
  const load = useModelLoad();
  const queryClient = useQueryClient();
  const [, navigate] = useLocation();
  const [, params] = useRoute<{ id?: string }>("/chat/:id?");
  // The draft lives above the page, in memory, so a model swap, a load, a
  // failed fleet read and a visit to another page keep it. It is not stored anywhere else.
  const { draft, setDraft, newChat, setNewChat } = useChatDraft();
  // The draft as of the last render, for the ends of a wait that run outside a render.
  const draftNow = useRef(draft);
  useLayoutEffect(() => {
    draftNow.current = draft;
  });
  const address = params?.id ?? null;
  const mode = history.mode;

  const make = (id: string | null): ChatSession =>
    new ChatSession({ client, now, frame, id, untitled: t("chat.untitled") });
  const [open, setOpen] = useState<OpenChat>(() => {
    const session = make(address);
    if (address === null) {
      // The session writes nothing for this: it has no ID and no message.
      session.setSettings(newChat.settings);
    }
    return { key: 0, address, session, chosen: address === null ? newChat.chosen : null, stored: address !== null };
  });
  if (open.address !== address) {
    // The page changed the address itself when the daemon gave the ID. The session then stays.
    setOpen(
      address !== null && open.session.getState().id === address
        ? { ...open, address }
        : { key: open.key + 1, address, session: make(address), chosen: null, stored: address !== null },
    );
  }
  const [focusKey, setFocusKey] = useState(-1);
  // The key of the conversation whose message box was drawn. The box then stays while the models are read, so the
  // focus and the caret stay in it.
  const [boxKey, setBoxKey] = useState(-1);
  const { session } = open;
  const state = useSyncExternalStore(session.subscribe, session.getState);
  // A conversation without a message is not in the store. Its settings and its model are kept above the page, so a
  // visit to another page keeps them. They end with the first message, and when another conversation opens (D1330).
  const blank = address === null && state.id === null && state.exchanges.length === 0;
  useEffect(() => {
    if (!blank) {
      setNewChat(NO_NEW_CHAT);
    }
  }, [blank, setNewChat]);
  // The edit has its own text, so the draft stays as it was. It counts only while its exchange is the
  // last one of the open conversation. Another conversation or a reload of this one ends it.
  const [started, setStarted] = useState<MessageEdit | null>(null);
  const last = state.exchanges.at(-1);
  const edit = started !== null && started.key === open.key && started.id === last?.id ? started : null;
  const leaving = useRef<Promise<void>>(Promise.resolve());
  // The message that waits for its model. It belongs to one conversation: another one, or a new one, has none.
  const [waits] = useState(() => new WaitStore());
  const rawWait = useSyncExternalStore(waits.subscribe, waits.get);
  const wait = rawWait !== null && rawWait.key === open.key ? rawWait : null;
  // A Stop that left a load running: the line above the box says that it goes on. The record ends with the next send or choice.
  const [left, setLeft] = useState<{ readonly key: number; readonly model: string; readonly name: string } | null>(null);
  // A cancel that is out: until its answer, the page says that the load is stopping, and does not say that it keeps loading.
  const cancelling = useMutationState({ filters: { mutationKey: CANCEL_KEY, status: "pending" } }).length > 0;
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

  // A failed read keeps the last data, so the page must not keep the old model. A wait reads the
  // last data too: one failed read must not look like a load that is gone.
  const instances = fleet.isError && wait === null ? [] : (fleet.data?.instances ?? []);
  // The models of the machine are read only while no model is ready or loads: the page then must know what it can choose.
  const idle = fleet.isSuccess && readyInstance(instances) === null && loadingInstance(instances) === null;
  const models = useModels(idle);
  const loadable = models.data === undefined ? undefined : withoutDrafts(models.data.models);
  // With nothing loaded, the default of a send must be a model that the list does not show as off. The
  // reads for that rule run only then, and while they are out or failed there is no default.
  const defaults = useDefaultReads(loadable, idle);
  // The instance whose unload is not confirmed, or null. Its model is off, and the line above the box names it.
  const unconfirmed = unconfirmedOf(instances);
  // The same off rule as the list decides the default and a model that was chosen: an off model is never the target.
  const offNow = (model: Model): boolean =>
    offReasonOf(t, {
      unsupported: model.unsupported,
      label: defaults.labels.get(model.id) ?? null,
      engine: defaults.engines?.get(model.engine),
      converting: defaults.converting.has(model.id),
      notConfirmed: rowStateOf(model, instances, null).kind === "notConfirmed",
      unloadFirst: unconfirmed?.model_name ?? null,
    }) !== null;
  const defaultable =
    defaults.ready && loadable !== undefined
      ? withoutDownloading(loadable, activeDownloads(defaults.jobs)).filter((model) => !offNow(model))
      : undefined;
  const rawChoice = chooseTarget(instances, open.chosen, state.model, defaultable);
  const choice: ChatChoice =
    rawChoice.kind === "load" && defaults.ready && offNow(rawChoice.model) ? { kind: "none" } : rawChoice;
  // The box names the model that gets the next message. Its switch shows for a ready model only.
  const boxName = { name: choiceName(choice), loading: choice.kind === "loading" };
  const thinkingOn = choice.kind === "ready" && choice.instance.thinking_switch;
  const chosenId = choice.kind === "none" ? null : choice.kind === "load" ? choice.model.id : choice.instance.model;
  const view = wait === null ? null : waitView(wait, instances, load);
  // The place of the reply says why the load failed, so the popup of that failure closes, once. Its notification
  // stays in the list. Only a popup that the daemon raised right after the end of that instance counts. An older
  // one, a later failure of the same model, or a failure of a model that was ready before, keeps its popup.
  const { popups, closePopup } = useNotificationsState();
  const failed = view?.kind === "failed" ? view.instance : null;
  const failedId = failed?.id ?? null;
  const failedName = failed?.model_name ?? null;
  const failedEnd = failed?.stopped_at ?? null;
  const failedReady = failed?.ready_at ?? null;
  const handledFailures = useRef(new Set<string>());
  useLayoutEffect(() => {
    if (
      failedId === null ||
      failedName === null ||
      failedEnd === null ||
      failedReady !== null ||
      handledFailures.current.has(failedId)
    ) {
      return;
    }
    const since = Date.parse(failedEnd);
    let oldest: (typeof popups)[number] | null = null;
    for (const entry of popups) {
      const at = Date.parse(entry.created_at);
      if (entry.kind !== NotifyKindLoadFailed || entry.params[NotifyParamModelName] !== failedName) {
        continue;
      }
      if (!(at >= since && at <= since + FAILURE_POPUP_MS)) {
        continue;
      }
      if (oldest === null || at < Date.parse(oldest.created_at)) {
        oldest = entry;
      }
    }
    if (oldest !== null) {
      handledFailures.current.add(failedId);
      closePopup(oldest.id);
    }
  }, [popups, closePopup, failedId, failedName, failedEnd, failedReady]);
  // A message that waits takes the box as a reply does: the text is read-only and Stop ends the wait.
  const busy = view !== null && (view.kind === "waiting" || view.kind === "ready");
  // A load does not start while another one runs or a model unloads.
  const lockedNow = choice.kind === "load" && instances.some((instance) => instance.state === InstanceStopping);
  const sendable = choice.kind === "ready" || choice.kind === "loading" || (choice.kind === "load" && !lockedNow);
  // A cancel that failed, or whose answer says that the load goes on, leaves the load running. The line then says so.
  // A cancel that is still out does not: until its answer, the load is stopping.
  const cancelKeepsLoad =
    wait !== null &&
    wait.stopped &&
    wait.started &&
    (load.cancelFailed !== null ||
      (load.cancelled !== null && load.cancelled.id === wait.instance?.id && cancelLeavesLoad(load.cancelled)));
  // The state of the instance that this page canceled, while the cancel is out. A load that went on does not count.
  const canceledState =
    wait !== null && wait.cancel === "sent" && !cancelKeepsLoad
      ? instances.find((entry) => entry.id === wait.instance?.id)?.state
      : undefined;
  // The cancel is owed or out: the page does not know yet whether the load goes on.
  const cancelOut = cancelling || (wait !== null && wait.cancel === "due") || canceledState === InstanceQueued;
  // A Stop ends when the daemon has answered the start and the cancel, and the canceled load is gone. Until
  // then the button stays Stop, so it keeps the focus, and a second press does nothing. Only the instance that
  // this page canceled holds the box: a load that went on after a Stop does not.
  const settling =
    wait !== null &&
    wait.stopped &&
    (view?.kind === "stopping" || (wait.started && cancelOut) || canceledState === InstanceStopping);
  const canSend = !state.reloading && !busy && !settling && load.pending === null && sendable;

  // The text of a waiting edit goes into the draft when its wait ends without a send. The edit is not
  // in the draft, so it would be lost. Alone when the draft is empty, else after an empty line.
  const keepEdit = useCallback(
    (ended: LoadWait | null): void => {
      if (ended === null || ended.message.from !== "edit") {
        return;
      }
      const text = ended.message.text;
      const kept = draftNow.current.trim() === "" ? text : `${draftNow.current}\n\n${text}`;
      draftNow.current = kept;
      setDraft(kept);
    },
    [setDraft],
  );
  // A wait ends when its conversation is left: another one, a new one, or the page itself.
  useEffect(() => {
    const key = open.key;
    return () => {
      const left = waits.get();
      if (left !== null && left.key === key) {
        waits.set(null);
        keepEdit(left);
      }
    };
  }, [open.key, waits, keepEdit]);

  // A reload renumbers the exchanges, so a wait ends with it. Its text stays in the draft.
  const loadAgain = (): void => {
    if (wait !== null) {
      waits.set(null);
      keepEdit(wait);
    }
    void session.load();
  };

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
        onLoadAgain={loadAgain}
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

  // The answer of the start of a load. The wait takes the instance. A Stop that came before the answer
  // cancels the load now, when Stop may cancel it. The wait is found by its model: only one load runs at a time.
  const answered = (model: string, instance: Instance): void => {
    const current = waits.get();
    if (current === null || !current.started || current.instance !== null || current.model.id !== model) {
      return;
    }
    waits.set({ ...current, instance, cancel: current.stopped ? "due" : "none" });
    if (!current.stopped) {
      return;
    }
    // The cancel rule reads the list as it is now, not the snapshot of the answer, because the unload may have begun
    // since the answer. A daemon that still stops a queued load then unloads the old model and loads nothing. A daemon
    // that refuses such a cancel keeps the load. The list read and the cancel are two requests, so the page cannot
    // close the window alone. Until the wait says "sent" or "none", the box stays held.
    const key = current.key;
    const name = current.model.name;
    const decide = (cancel: LoadWait["cancel"]): void => {
      const now = waits.get();
      if (now !== null && now.key === key && now.stopped && now.instance?.id === instance.id) {
        waits.set({ ...now, cancel });
      }
    };
    void queryClient
      .fetchQuery({
        queryKey: queryKeys.fleet,
        staleTime: 0,
        queryFn: ({ signal }) => client.request<FleetResponse>("GET", "/fleet", { signal }),
      })
      .then(
        (list) => {
          const live = list.instances.find((entry) => entry.id === instance.id);
          const cancel = live === undefined ? null : cancelableOf([live], model);
          if (cancel !== null) {
            decide("sent");
            load.cancel(cancel.id);
          } else {
            setLeft({ key, model, name });
            decide("none");
          }
        },
        () => {
          setLeft({ key, model, name });
          decide("none");
        },
      );
  };

  // The one way that a message goes out. A ready model gets it at once, as before. A model that loads
  // gets a wait: the effect below sends the message when the instance is ready, once. A model that is
  // not loaded starts its load here, on the send only.
  const dispatch = (message: Outgoing): void => {
    if (!canSend || state.streaming) {
      return;
    }
    setLeft(null);
    if (choice.kind === "ready") {
      void session.send(message.text, choice.instance, message.replaces);
      // The model that took the message counts as chosen and loaded: a later unload does not load it again.
      setOpen({ ...open, chosen: { id: choice.instance.model, load: null } });
      waits.set(null);
      if (message.from === "draft") {
        setDraft("");
      } else if (message.from === "edit") {
        setStarted(null);
      }
      return;
    }
    if (choice.kind === "loading") {
      const { instance } = choice;
      waits.set({
        key: open.key,
        model: { id: instance.model, name: instance.model_name },
        message,
        instance,
        started: false,
        seen: true,
        stopped: false,
        cancel: "none",
      });
      // The choice counts from the send, so a later load of another model does not replace this one by surprise.
      setOpen({ ...open, chosen: { id: instance.model, load: null } });
      return;
    }
    if (choice.kind === "load") {
      const { model } = choice;
      // An old refusal of the Models page is not this one: its question ends first.
      load.dismiss();
      waits.set({
        key: open.key,
        model: { id: model.id, name: model.name },
        message,
        instance: null,
        started: true,
        seen: false,
        stopped: false,
        cancel: "none",
      });
      // The choice keeps the model that is not loaded, so a stop or a failure leaves the choice on it.
      setOpen({ ...open, chosen: { id: model.id, load: model } });
      load.start(model, undefined, instances, (instance) => answered(model.id, instance));
    }
  };
  // The callbacks of the log are stable, so an exchange that did not change is not drawn again. They call the newest dispatch.
  const dispatchRef = useRef(dispatch);
  useLayoutEffect(() => {
    dispatchRef.current = dispatch;
  });

  const sendEdit = (): void => {
    if (edit === null) {
      return;
    }
    dispatch({ text: edit.text, replaces: edit.id, from: "edit" });
    // The question is answered. A waiting edit stays in the box, with its text, until its wait ends.
    setStarted((value) => (value === null ? null : { ...value, asking: false }));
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
    if (draft.trim() === "") {
      return;
    }
    dispatch({ text: draft, from: "draft" });
  };

  // The message of a wait goes out once, when its instance is ready. Nothing else sends it: a stop, a new
  // conversation or a visit to another page ends the wait first, so the effect finds no wait to send.
  const readyFor = view !== null && view.kind === "ready" ? view.instance : null;
  // An edit needs no clearing here: its exchange is replaced, so the edit no longer matches the last exchange.
  // The model that took the message counts as chosen and loaded from now on.
  const sentWhenReady = (message: Outgoing, instance: Instance): void => {
    void session.send(message.text, instance, message.replaces);
    if (message.from === "draft") {
      setDraft("");
    }
    setOpen((current) => (current.key === open.key ? { ...current, chosen: { id: instance.model, load: null } } : current));
  };
  const takesMessage = !state.streaming && !state.reloading && state.load.kind === "ready";
  // After each commit. The store sends only when a wait of this conversation has its instance ready.
  useEffect(() => {
    waits.sendReady(open.key, readyFor, takesMessage, sentWhenReady);
  });

  // Stop ends a wait that the page shows. A load that this page started is cancelled only while it waits
  // behind the running model. Any other load goes on, and the line of the message says where to stop it.
  // Nothing is sent, and the text stays in the box.
  const stopAll = (): void => {
    if (wait !== null && busy) {
      if (!wait.started) {
        // A load of another window goes on: Stop ends only the wait, and the line says where to stop the load.
        setLeft({ key: wait.key, model: wait.model.id, name: wait.model.name });
        waits.set(null);
        keepEdit(wait);
        if (wait.message.from === "edit") {
          setStarted(null);
        }
        return;
      }
      const cancel = wait.instance === null ? null : cancelableOf(instances, wait.model.id);
      const target = cancel !== null && cancel.id === wait.instance?.id ? cancel : null;
      // A stopped wait stays, so the log says what happened. A stopped edit becomes the draft: its text is there.
      const from = wait.message.from === "edit" ? "draft" : wait.message.from;
      waits.set({ ...wait, stopped: true, message: { ...wait.message, from }, cancel: target === null ? "none" : "sent" });
      if (wait.message.from === "edit") {
        keepEdit(wait);
        setStarted(null);
      }
      if (target !== null) {
        load.cancel(target.id);
      } else if (wait.instance !== null) {
        // Stop cancels nothing here: the load goes on, and the line says where to stop it.
        setLeft({ key: wait.key, model: wait.model.id, name: wait.model.name });
      }
      return;
    }
    session.stop();
  };

  // A pinned model that the question keeps: the wait ends, and the text stays in the box.
  const keepPinned = (): void => {
    load.dismiss();
    if (wait !== null) {
      waits.set(null);
      keepEdit(wait);
      if (wait.message.from === "edit") {
        setStarted(null);
      }
    }
  };

  // A stopped load never asks: its pinned refusal is ended here, and the wait stays stopped. Nothing else is sent.
  useEffect(() => {
    if (load.pinned !== null && wait !== null && wait.stopped) {
      load.dismiss();
    }
  });

  // The instance of this page's load is seen once the list holds it. Only then can its disappearance be told apart from a load not yet listed.
  useEffect(() => {
    if (wait !== null && wait.instance !== null && !wait.seen && instances.some((entry) => entry.id === wait.instance?.id)) {
      waits.set({ ...wait, seen: true });
    }
  });

  const beginEdit = useCallback(
    (exchange: Exchange): void => setStarted({ key: open.key, id: exchange.id, text: exchange.prompt, asking: false }),
    [open.key],
  );
  const sendAgain = useCallback(
    (exchange: Exchange): void => dispatchRef.current({ text: exchange.prompt, from: "exchange" }),
    [],
  );
  // Try again sends the message of the reply and drops that reply. The box keeps its text.
  const tryAgain = useCallback(
    (exchange: Exchange): void => dispatchRef.current({ text: exchange.prompt, replaces: exchange.id, from: "exchange" }),
    [],
  );

  const startNew = (): void => {
    setNewChat(NO_NEW_CHAT);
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

  // The model that the person picks in the list. A load waits for the send, so a pick sends nothing.
  const onChooseModel = (row: ModelRow): void => {
    // A start whose answer is out still owes its cancel to the wait. A choice must not end that wait.
    if (load.pending !== null) {
      return;
    }
    setLeft(null);
    waits.set(null);
    setOpen({ ...open, chosen: { id: row.id, load: row.load } });
    if (blank) {
      setNewChat((kept) => ({ ...kept, chosen: { id: row.id, load: row.load } }));
    }
  };

  // The last item of the log while the message waits, and the line above the box that says what a send does.
  // While the pinned question is open, nothing loads: the page says what a send will do, and no load runs.
  const pinAsking = load.pinned !== null && wait !== null && wait.started && !wait.stopped;
  // Load again in the place of a failed load is the same send once more: the text of the box as it is now, or the
  // message of the log. It shows only while that send loads the same model (D1470).
  const fromLog = wait !== null && wait.message.from === "exchange";
  const canLoadAgain =
    wait !== null &&
    canSend &&
    !state.streaming &&
    choice.kind === "load" &&
    choice.model.id === wait.model.id &&
    (fromLog ? edit === null : (edit?.text ?? draft).trim() !== "");
  const loadAgainNow = (): void => {
    if (wait !== null && fromLog) {
      dispatch(wait.message);
    } else {
      sendDraft();
    }
  };
  const loadingItem =
    wait !== null && view !== null && !pinAsking ? (
      <LoadReply
        wait={wait}
        view={view}
        instances={instances}
        cancelError={load.cancelFailed}
        cancelled={load.cancelled}
        cancelling={cancelOut}
        onLoadAgain={canLoadAgain ? loadAgainNow : undefined}
      />
    ) : null;
  const readyLoaded = readyInstance(instances);
  // After a Stop that left a load running, the line says that it goes on, while the list still shows it loading.
  const goesOnFrom =
    cancelKeepsLoad && wait !== null
      ? { model: wait.model.id, name: wait.model.name }
      : left !== null && left.key === open.key
        ? left
        : null;
  const goingOn =
    goesOnFrom !== null &&
    !cancelOut &&
    instances.some(
      (entry) =>
        entry.model === goesOnFrom.model &&
        (entry.state === InstanceQueued || entry.state === InstanceStarting || entry.state === InstanceLoading),
    );
  const line = cancelOut || settling
    ? t("chat.load.stopping")
    : pinAsking
      ? lineOf(t, choice, readyLoaded, lockedNow, unconfirmed)
      : busy && wait !== null
        ? t("chat.load.waits", { model: wait.model.name })
        : goingOn && goesOnFrom !== null
          ? t("chat.load.goesOn", { model: goesOnFrom.name })
          : lineOf(t, choice, readyLoaded, lockedNow, unconfirmed);
  const said = view === null || pinAsking ? "" : saidOf(t, view);

  // Without the store, a kept conversation cannot open: the page says so, and offers the way on.
  const storeOff = mode === "off" || mode === "unavailable";
  // After a failed load the page reads the models for the first time. Until the answer, no model is the choice.
  const readingModels = boxKey === open.key && fleet.isSuccess && models.isPending;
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
          <Button size="small" onClick={loadAgain}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, state.load.error)}
      </Notice>
    );
  } else if (
    choice.kind === "none" &&
    state.exchanges.length === 0 &&
    loadingItem === null &&
    !readingModels &&
    (loadable === undefined || loadable.length === 0)
  ) {
    body = <NoModel fleet={fleet} models={models} />;
  } else {
    conversationShown = true;
    const note = (
      <>
        {readFailed}
        {notice}
        {choice.kind === "none" ? <NoModelLine fleet={fleet} models={models} /> : null}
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
        onStop={stopAll}
        editing={edit !== null}
        onEdit={beginEdit}
        onCancelEdit={() => setStarted(null)}
        onSendAgain={sendAgain}
        onTryAgain={tryAgain}
        picker={(onChoose) => (
          <ModelPicker instances={instances} pending={load.pending} chosenId={chosenId} onChoose={onChoose} />
        )}
        named={boxName}
        onChooseModel={onChooseModel}
        settings={state.settings}
        onSettings={(next) => {
          session.setSettings(next);
          if (blank) {
            setNewChat((kept) => ({ ...kept, settings: next }));
          }
        }}
        thinkingSwitch={thinkingOn}
        note={note}
        loading={loadingItem}
        waiting={busy || settling}
        asking={pinAsking}
        line={line}
        said={said}
        takeFocus={open.key === focusKey}
        focusIfFree={open.stored}
        scroller={scroller}
        clipboard={clipboard}
      />
    );
  }

  if (conversationShown && boxKey !== open.key) {
    setBoxKey(open.key);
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
      {load.pinned !== null && wait !== null && wait.started && !wait.stopped ? (
        <PinnedDialog name={load.pinned.replaces?.name ?? ""} onReplace={() => load.confirmPinned()} onClose={keepPinned} />
      ) : null}
    </div>
  );
}
