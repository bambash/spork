import { Fragment, useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import { useApiClient } from "../../api/provider";
import type { ChatMessage, Instance } from "../../api/types.gen";
import { useHoldGenerating } from "../../app/generating";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount } from "../../ui/format";
import { IconStop } from "../../ui/icons";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { TextArea } from "../../ui/TextArea";
import { isNotAvailable, loadingInstance, readyInstance, useFleet } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { chatRequest, splitThinking, streamChat, type ChatOutcome } from "./chatStream";
import { Markdown } from "./Markdown";
import styles from "./Chat.module.css";

// The clock of the speed. performance.now() is the one that does not jump.
const defaultNow = (): number => performance.now();

/** Props of the chat page. */
export interface ChatProps {
  /** The clock in milliseconds, for the speed. Tests give their own. */
  readonly now?: () => number;
}

/**
 * The chat page. It talks to the first ready instance. Without one it says
 * why, and where to load a model.
 */
export function Chat({ now = defaultNow }: ChatProps) {
  const t = useT();
  const fleet = useFleet();
  // The draft lives here, in memory, so a model swap, a load and a failed
  // fleet read keep it. It is not stored anywhere else. Signing out or leaving
  // the page unmounts this component, and the draft goes with it.
  const [draft, setDraft] = useState("");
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
      body = <Conversation key={ready.id} instance={ready} now={now} draft={draft} onDraftChange={setDraft} />;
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

/** One message of the user and the reply to it. */
interface Exchange {
  readonly id: number;
  /** The message of the user. */
  readonly prompt: string;
  /** The thinking that came in its own field of the stream. */
  readonly thinking: string;
  /** The text of the reply as it came. It may start with a <think> block. */
  readonly text: string;
  readonly outcome: ChatOutcome | "streaming";
}

/**
 * The messages of the next request. An exchange goes in only when its reply
 * has text: a reply without text would leave an empty turn, or two user
 * messages in a row. Thinking never goes back to the model.
 */
function historyOf(exchanges: readonly Exchange[], next: string): ChatMessage[] {
  const messages: ChatMessage[] = [];
  for (const exchange of exchanges) {
    const { reply } = splitThinking(exchange.text);
    if (exchange.outcome === "streaming" || reply.trim() === "") {
      continue;
    }
    messages.push({ role: "user", content: exchange.prompt }, { role: "assistant", content: reply });
  }
  messages.push({ role: "user", content: next });
  return messages;
}

// The line under a reply: the wait, the speed, the reason it stopped, or the failure.
function replyNote(t: Translate, outcome: ChatOutcome | "streaming", waiting: boolean): ReactNode {
  if (outcome === "streaming") {
    return waiting ? (
      <p className={styles.quiet}>
        <Spinner size={14} /> {t("chat.waiting")}
      </p>
    ) : null;
  }
  switch (outcome.kind) {
    case "done":
      return (
        <>
          {outcome.speed !== null ? (
            <p className={styles.quiet}>
              {t("chat.speed", {
                speed: t("amount.unit", { amount: formatAmount(outcome.speed), unit: t("unit.tokensPerSecond") }),
              })}
            </p>
          ) : null}
          {outcome.finishReason === "length" ? <p className={styles.quiet}>{t("chat.length")}</p> : null}
        </>
      );
    case "stopped":
      return <p className={styles.quiet}>{t("chat.stopped")}</p>;
    case "cut":
      return (
        <Notice kind="caution" live title={t("chat.cut.title")}>
          {t("chat.cut.body")}
        </Notice>
      );
    case "failed":
      return (
        <Notice kind="failure" live title={t("chat.failed.title")}>
          {messageOf(t, outcome.error)}
        </Notice>
      );
  }
}

/** Props of the thinking of a reply. */
interface ThinkingProps {
  readonly text: string;
  /** True while the model thinks: the part is open, and closes when the reply starts. */
  readonly live: boolean;
}

// The thinking of the model, above its reply. The user can open and close it.
function Thinking({ text, live }: ThinkingProps) {
  const t = useT();
  return (
    <details className={styles.thinking} open={live}>
      <summary>
        {live ? <Spinner size={14} /> : null}
        {t(live ? "chat.thinking.live" : "chat.thinking.done")}
      </summary>
      <p className={styles.thought}>{text}</p>
    </details>
  );
}

/** Props of a conversation with one ready instance. */
interface ConversationProps {
  readonly instance: Instance;
  readonly now: () => number;
  /** The text of the box. It belongs to the page, not to the conversation. */
  readonly draft: string;
  readonly onDraftChange: (draft: string) => void;
}

/**
 * The conversation with one instance. Prompts and replies live in this
 * component's state only: they are not stored, put in the URL or cached.
 */
function Conversation({ instance, now, draft, onDraftChange: setDraft }: ConversationProps) {
  const t = useT();
  const client = useApiClient();
  const [exchanges, setExchanges] = useState<readonly Exchange[]>([]);
  const [streaming, setStreaming] = useState(false);
  const controller = useRef<AbortController | null>(null);
  const nextId = useRef(0);
  const inputRef = useRef<HTMLTextAreaElement>(null);

  // The pass shows that a model generates while this page reads a reply.
  useHoldGenerating(streaming);

  // Leaving the page stops a reply that runs.
  useEffect(() => () => controller.current?.abort(), []);

  const update = (id: number, change: (exchange: Exchange) => Exchange): void =>
    setExchanges((all) => all.map((exchange) => (exchange.id === id ? change(exchange) : exchange)));

  // Sends a message. From the box, the box is cleared; a message sent again
  // leaves the box as it is.
  const send = async (message: string, fromBox: boolean): Promise<void> => {
    const text = message.trim();
    if (text === "" || streaming) {
      return;
    }
    const messages = historyOf(exchanges, text);
    const id = nextId.current;
    nextId.current += 1;
    setExchanges((all) => [...all, { id, prompt: text, thinking: "", text: "", outcome: "streaming" }]);
    if (fromBox) {
      setDraft("");
    }
    setStreaming(true);

    const abort = new AbortController();
    controller.current = abort;
    const outcome = await streamChat({
      client,
      request: chatRequest(instance.served_name, messages),
      signal: abort.signal,
      now,
      onText: (piece) => update(id, (exchange) => ({ ...exchange, text: exchange.text + piece })),
      onThinking: (piece) => update(id, (exchange) => ({ ...exchange, thinking: exchange.thinking + piece })),
    });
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

  const clear = (): void => {
    if (streaming) {
      return;
    }
    setExchanges([]);
    inputRef.current?.focus();
  };

  // A message without an answer is sent again at once. The box keeps its text.
  const sendAgain = (prompt: string): void => {
    void send(prompt, false);
    inputRef.current?.focus();
  };

  // Enter sends, Shift+Enter makes a new line, Escape stops a reply that runs.
  // An Enter that ends the composition of an input method sends nothing.
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>): void => {
    if (event.key === "Escape") {
      if (streaming) {
        event.preventDefault();
        stop();
      }
      return;
    }
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      void send(draft, true);
    }
  };

  return (
    <>
      <div className={styles.partner}>
        <span>{t("chat.partner", { model: instance.model_name })}</span>
        <Button size="small" variant="quiet" disabled={streaming || exchanges.length === 0} onClick={clear}>
          {t("action.newConversation")}
        </Button>
      </div>

      {exchanges.length === 0 ? (
        <EmptyState title={t("chat.empty.title")}>{t("chat.empty.hint")}</EmptyState>
      ) : (
        <ol className={styles.log} role="log" aria-label={t("chat.log.label")} aria-busy={streaming}>
          {exchanges.map((exchange) => {
            const parts = splitThinking(exchange.text);
            const thinking = [exchange.thinking.trim(), parts.thinking].filter((part) => part !== "").join("\n\n");
            const hasReply = parts.reply.trim() !== "";
            const live = exchange.outcome === "streaming";
            // A reply stopped before its first word is not shown. Its message
            // shows as not answered instead.
            const dropped = exchange.outcome !== "streaming" && exchange.outcome.kind === "stopped" && !hasReply;
            return (
              <Fragment key={exchange.id}>
                <li className={styles.user}>
                  <p className={styles.who}>{t("chat.you")}</p>
                  <p className={styles.text}>{exchange.prompt}</p>
                  {!live && !hasReply ? (
                    <div className={styles.unanswered}>
                      <p className={styles.quiet}>{t("chat.unanswered")}</p>
                      <Button
                        size="small"
                        variant="quiet"
                        disabled={streaming}
                        onClick={() => sendAgain(exchange.prompt)}
                      >
                        {t("action.sendAgain")}
                      </Button>
                    </div>
                  ) : null}
                </li>
                {dropped ? null : (
                  <li className={styles.reply}>
                    <p className={styles.who}>{instance.model_name}</p>
                    {thinking !== "" ? <Thinking text={thinking} live={live && !hasReply} /> : null}
                    {hasReply ? <Markdown text={parts.reply} /> : null}
                    {replyNote(t, exchange.outcome, live && !hasReply && thinking === "")}
                  </li>
                )}
              </Fragment>
            );
          })}
        </ol>
      )}

      <form
        className={styles.form}
        onSubmit={(event) => {
          event.preventDefault();
          void send(draft, true);
        }}
      >
        <TextArea
          ref={inputRef}
          label={t("chat.input.label")}
          hint={t("chat.input.hint")}
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          onKeyDown={onKeyDown}
          rows={1}
        />
        {/* One button for both: the focus stays on it from Send to Stop and back. */}
        <Button
          variant="primary"
          type={streaming ? "button" : "submit"}
          {...(streaming ? { icon: <IconStop />, onClick: stop } : {})}
        >
          {t(streaming ? "action.stop" : "action.send")}
        </Button>
      </form>
    </>
  );
}
