import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

import { useApiClient } from "../../api/provider";
import type { Instance } from "../../api/types.gen";
import { useHoldGenerating } from "../../app/generating";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import type { ClipboardWriter } from "../../ui/useCopy";
import { isNotAvailable, loadingInstance, readyInstance, useFleet } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { chatRequest, streamChat, type ChatOutcome } from "./chatStream";
import { useChatDraft } from "./chatDraft";
import { ConversationView } from "./ConversationView";
import { historyOf, type Exchange } from "./exchange";
import { pageScroller, type LogScroller } from "./followEnd";
import { animationFrame, type FrameScheduler } from "./replyReader";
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
 * The chat page. It talks to the first ready instance. Without one it says
 * why, and where to load a model.
 */
export function Chat({ now = defaultNow, frame = animationFrame, scroller = pageScroller, clipboard }: ChatProps) {
  const t = useT();
  const fleet = useFleet();
  // The draft lives above the page, in memory, so a model swap, a load, a
  // failed fleet read and a visit to another page keep it. Signing out empties
  // it. It is not stored anywhere else.
  const { draft, setDraft } = useChatDraft();
  let body: ReactNode;
  if (fleet.isPending) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("chat.checking")}
      </p>
    );
  } else if (fleet.isError && isNotAvailable(fleet.error)) {
    body = (
      <Notice kind="info" title={t("serve.notAvailable.title")}>
        {t("serve.notAvailable.body")}
      </Notice>
    );
  } else if (fleet.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("chat.fleetFailed")}
        actions={
          <Button size="small" onClick={() => void fleet.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, fleet.error)}
      </Notice>
    );
  } else {
    const instances = fleet.data?.instances ?? [];
    const ready = readyInstance(instances);
    if (ready) {
      body = (
        <Conversation
          key={ready.id}
          instance={ready}
          now={now}
          frame={frame}
          draft={draft}
          onDraftChange={setDraft}
          scroller={scroller}
          clipboard={clipboard}
        />
      );
    } else if (loadingInstance(instances)) {
      body = (
        <EmptyState title={t("chat.loading.title")} action={<Link href="/serve">{t("action.openServe")}</Link>}>
          {t("chat.loading.hint")}
        </EmptyState>
      );
    } else {
      body = (
        <EmptyState title={t("chat.none.title")} action={<Link href="/serve">{t("action.openServe")}</Link>}>
          {t("chat.none.hint")}
        </EmptyState>
      );
    }
  }
  return <div className={styles.chat}>{body}</div>;
}

/** The text that a reply received and that has not yet reached the page. */
interface Buffered {
  readonly id: number;
  text: string;
  thinking: string;
}

/** Props of a conversation with one ready instance. */
interface ConversationProps {
  readonly instance: Instance;
  readonly now: () => number;
  readonly frame: FrameScheduler;
  /** The text of the box. It belongs to the page, not to the conversation. */
  readonly draft: string;
  readonly onDraftChange: (draft: string) => void;
  readonly scroller: LogScroller;
  readonly clipboard: ClipboardWriter | undefined;
}

/** Options of one send. */
interface SendOptions {
  /** The message comes from the box, which is then cleared. */
  readonly fromBox?: boolean;
  /** The id of the exchange that the new one replaces. */
  readonly replaces?: number;
}

/**
 * The conversation with one instance. Prompts and replies live in this
 * component's state only: they are not stored, put in the URL or cached.
 */
function Conversation({ instance, now, frame, draft, onDraftChange, scroller, clipboard }: ConversationProps) {
  const client = useApiClient();
  const [exchanges, setExchanges] = useState<readonly Exchange[]>([]);
  const [streaming, setStreaming] = useState(false);
  const controller = useRef<AbortController | null>(null);
  const nextId = useRef(0);

  // The pass shows that a model generates while this page reads a reply.
  useHoldGenerating(streaming);

  // The text that arrived since the last frame. It joins the reply on the next
  // frame, or at once when the reply ends. One reply streams at a time.
  const buffered = useRef<Buffered | null>(null);
  const cancelFrame = useRef<(() => void) | null>(null);

  const update = (id: number, change: (exchange: Exchange) => Exchange): void =>
    setExchanges((all) => all.map((exchange) => (exchange.id === id ? change(exchange) : exchange)));

  // Moves the buffered text into its reply, and cancels the frame that was to do it.
  const flush = (): void => {
    const next = buffered.current;
    buffered.current = null;
    cancelFrame.current?.();
    cancelFrame.current = null;
    if (next !== null) {
      update(next.id, (exchange) => ({
        ...exchange,
        text: exchange.text + next.text,
        thinking: exchange.thinking + next.thinking,
      }));
    }
  };

  const receive = (id: number, kind: "text" | "thinking", piece: string): void => {
    const pending = buffered.current ?? { id, text: "", thinking: "" };
    buffered.current = pending;
    pending[kind] += piece;
    cancelFrame.current ??= frame(() => {
      cancelFrame.current = null;
      flush();
    });
  };

  // Leaving the page stops a reply that runs, and drops the frame that was to update it.
  useEffect(
    () => () => {
      controller.current?.abort();
      flush();
    },
    // The flush reads refs and a state setter only, so the mount's copy serves every render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  // Sends a message. From the box, the box is cleared; a message sent again
  // leaves the box as it is. A message that replaces an exchange takes its place
  // in the list, so the reply it had is gone.
  const send = async (message: string, { fromBox = false, replaces }: SendOptions = {}): Promise<void> => {
    const text = message.trim();
    if (text === "" || streaming) {
      return;
    }
    const kept = exchanges.filter((exchange) => exchange.id !== replaces);
    const messages = historyOf(kept, text);
    const id = nextId.current;
    nextId.current += 1;
    setExchanges([
      ...kept,
      { id, prompt: text, modelName: instance.model_name, thinking: "", text: "", outcome: "streaming" },
    ]);
    if (fromBox) {
      onDraftChange("");
    }
    setStreaming(true);

    const abort = new AbortController();
    controller.current = abort;
    const outcome: ChatOutcome = await streamChat({
      client,
      request: chatRequest(instance.served_name, messages),
      signal: abort.signal,
      now,
      onText: (piece) => receive(id, "text", piece),
      onThinking: (piece) => receive(id, "thinking", piece),
    });
    // Every outcome shows the whole text, so no frame is needed for the last of it.
    flush();
    if (controller.current !== abort) {
      return;
    }
    update(id, (exchange) => ({ ...exchange, outcome }));
    setStreaming(false);
    controller.current = null;
  };

  const stop = (): void => {
    controller.current?.abort();
  };

  // The list is emptied. A reply that runs blocks it: the button is off while one streams.
  const newConversation = (): void => {
    if (streaming) {
      return;
    }
    setExchanges([]);
  };

  // The latest send, for the stable callbacks below. It is set after each render.
  const sendRef = useRef(send);
  useLayoutEffect(() => {
    sendRef.current = send;
  });

  // A message without an answer is sent again at once. The box keeps its text.
  // The callback is stable, so an exchange that did not change is not drawn again.
  const sendAgain = useCallback((exchange: Exchange): void => {
    void sendRef.current(exchange.prompt);
  }, []);

  // Try again sends the message of the last reply and drops that reply. The box keeps its text.
  const tryAgain = useCallback((exchange: Exchange): void => {
    void sendRef.current(exchange.prompt, { replaces: exchange.id });
  }, []);

  return (
    <ConversationView
      modelName={instance.model_name}
      exchanges={exchanges}
      streaming={streaming}
      draft={draft}
      onDraftChange={onDraftChange}
      onSend={() => void send(draft, { fromBox: true })}
      onStop={stop}
      onSendAgain={sendAgain}
      onTryAgain={tryAgain}
      onNewConversation={newConversation}
      scroller={scroller}
      clipboard={clipboard}
    />
  );
}
