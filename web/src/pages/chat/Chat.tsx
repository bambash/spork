import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import { useApiClient } from "../../api/provider";
import type { ChatMessage, Instance } from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount } from "../../ui/format";
import { IconStop } from "../../ui/icons";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { TextField } from "../../ui/TextField";
import { isNotAvailable, loadingInstance, readyInstance, useFleet } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { chatRequest, streamChat, type ChatOutcome } from "./chatStream";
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
      body = <Conversation key={ready.id} instance={ready} now={now} />;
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

/** One message of the conversation: a user's message, or a reply, with its outcome. */
interface Turn {
  readonly id: number;
  readonly role: "user" | "assistant";
  readonly text: string;
  /** For an assistant turn: "streaming" until the outcome arrives. */
  readonly outcome: ChatOutcome | "streaming" | null;
}

// The line under a reply: the speed, the reason it stopped, or the failure.
function replyNote(t: Translate, turn: Turn): ReactNode {
  const { outcome } = turn;
  if (outcome === null) {
    return null;
  }
  if (outcome === "streaming") {
    return turn.text === "" ? (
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

/** Props of a conversation with one ready instance. */
interface ConversationProps {
  readonly instance: Instance;
  readonly now: () => number;
}

/**
 * The conversation with one instance. Prompts and replies live in this
 * component's state only: they are not stored, put in the URL or cached.
 */
function Conversation({ instance, now }: ConversationProps) {
  const t = useT();
  const client = useApiClient();
  const [turns, setTurns] = useState<readonly Turn[]>([]);
  const [draft, setDraft] = useState("");
  const [streaming, setStreaming] = useState(false);
  const controller = useRef<AbortController | null>(null);
  const nextId = useRef(0);
  const inputRef = useRef<HTMLInputElement>(null);

  // Leaving the page stops a reply that runs.
  useEffect(() => () => controller.current?.abort(), []);

  const send = async (): Promise<void> => {
    const text = draft.trim();
    if (text === "" || streaming) {
      return;
    }
    // Every user message, and every reply that has text, goes back to the model.
    const history: ChatMessage[] = [];
    for (const turn of turns) {
      if (turn.role === "user" || turn.text !== "") {
        history.push({ role: turn.role, content: turn.text });
      }
    }
    history.push({ role: "user", content: text });

    const replyId = nextId.current + 1;
    setTurns((all) => [
      ...all,
      { id: nextId.current, role: "user", text, outcome: null },
      { id: replyId, role: "assistant", text: "", outcome: "streaming" },
    ]);
    nextId.current += 2;
    setDraft("");
    setStreaming(true);

    const abort = new AbortController();
    controller.current = abort;
    const outcome = await streamChat({
      client,
      request: chatRequest(instance.served_name, history),
      signal: abort.signal,
      now,
      onText: (piece) =>
        setTurns((all) => all.map((turn) => (turn.id === replyId ? { ...turn, text: turn.text + piece } : turn))),
    });
    if (controller.current !== abort) {
      return;
    }
    setTurns((all) => all.map((turn) => (turn.id === replyId ? { ...turn, outcome } : turn)));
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
    setTurns([]);
    inputRef.current?.focus();
  };

  // Escape stops a reply that runs. It does nothing else.
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>): void => {
    if (event.key === "Escape" && streaming) {
      event.preventDefault();
      stop();
    }
  };

  return (
    <>
      <div className={styles.partner}>
        <span>{t("chat.partner", { model: instance.model_name })}</span>
        <Button size="small" variant="quiet" disabled={streaming || turns.length === 0} onClick={clear}>
          {t("action.newConversation")}
        </Button>
      </div>

      {turns.length === 0 ? (
        <EmptyState title={t("chat.empty.title")}>{t("chat.empty.hint")}</EmptyState>
      ) : (
        <ol className={styles.log} role="log" aria-label={t("chat.log.label")} aria-busy={streaming}>
          {turns.map((turn) => (
            <li key={turn.id} className={turn.role === "user" ? styles.user : styles.reply}>
              <p className={styles.who}>{turn.role === "user" ? t("chat.you") : instance.model_name}</p>
              <p className={styles.text}>{turn.text}</p>
              {replyNote(t, turn)}
            </li>
          ))}
        </ol>
      )}

      <form
        className={styles.form}
        onSubmit={(event) => {
          event.preventDefault();
          void send();
        }}
      >
        <TextField
          ref={inputRef}
          label={t("chat.input.label")}
          hint={t("chat.input.hint")}
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          onKeyDown={onKeyDown}
          autoComplete="off"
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
