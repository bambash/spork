import { useCallback, useId, useLayoutEffect, useRef, type FormEvent, type KeyboardEvent } from "react";

import { useT } from "../../strings";
import { Button, IconButton } from "../../ui/Button";
import { CutText } from "../../ui/CutText";
import { IconArrowDown, IconSend, IconStop } from "../../ui/icons";
import { TextArea } from "../../ui/TextArea";
import type { ClipboardWriter } from "../../ui/useCopy";
import type { Exchange } from "./exchange";
import { ExchangeView } from "./ExchangeView";
import { useFollowEnd, type LogScroller } from "./followEnd";
import styles from "./ConversationView.module.css";

/**
 * Props of the conversation. It draws the exchanges it is given and holds no
 * conversation state, so the page above can feed it from any source.
 */
export interface ConversationViewProps {
  /** The model that gets the next message. */
  readonly modelName: string;
  readonly exchanges: readonly Exchange[];
  readonly streaming: boolean;
  /** The text of the box. It belongs to the page, not to the conversation. */
  readonly draft: string;
  readonly onDraftChange: (draft: string) => void;
  /** Sends the draft. */
  readonly onSend: () => void;
  readonly onStop: () => void;
  readonly onSendAgain: (exchange: Exchange) => void;
  readonly onTryAgain: (exchange: Exchange) => void;
  readonly onNewConversation: () => void;
  readonly scroller: LogScroller;
  readonly clipboard: ClipboardWriter | undefined;
}

/** The conversation: a header line, the log, and the message box at the bottom of the window. */
export function ConversationView({
  modelName,
  exchanges,
  streaming,
  draft,
  onDraftChange,
  onSend,
  onStop,
  onSendAgain,
  onTryAgain,
  onNewConversation,
  scroller,
  clipboard,
}: ConversationViewProps) {
  const t = useT();
  const hintId = useId();
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const logRef = useRef<HTMLOListElement>(null);
  const { following, keepAtEnd, goToEnd } = useFollowEnd(scroller);
  const empty = exchanges.length === 0;

  // The draft counts too: a taller message box must not cover the end of the log.
  useLayoutEffect(() => {
    if (!empty) {
      keepAtEnd();
    }
  }, [empty, exchanges, draft, keepAtEnd]);

  const submit = (): void => {
    if (streaming || draft.trim() === "") {
      return;
    }
    goToEnd(false);
    onSend();
  };

  // Stable, so an exchange that did not change is not drawn again.
  const sendAgain = useCallback(
    (exchange: Exchange): void => {
      goToEnd(false);
      onSendAgain(exchange);
      inputRef.current?.focus({ preventScroll: true });
    },
    [goToEnd, onSendAgain],
  );

  // Try again is the same, with the reply that it replaces.
  const tryAgain = useCallback(
    (exchange: Exchange): void => {
      goToEnd(false);
      onTryAgain(exchange);
      inputRef.current?.focus({ preventScroll: true });
    },
    [goToEnd, onTryAgain],
  );

  const latest = (): void => {
    goToEnd(true);
    // The button goes away, so the focus moves to the log.
    logRef.current?.focus({ preventScroll: true });
  };

  const newConversation = (): void => {
    onNewConversation();
    inputRef.current?.focus();
  };

  // Enter sends, and Shift+Enter makes a new line. An Enter that ends the
  // composition of an input method sends nothing.
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>): void => {
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault();
      submit();
    }
  };

  // Escape stops a reply that runs. It works wherever the focus is in the form,
  // also on the button: an open tooltip would take the key first, so the button has none while it streams.
  const onFormKeyDown = (event: KeyboardEvent<HTMLFormElement>): void => {
    if (event.key === "Escape" && streaming) {
      event.preventDefault();
      onStop();
    }
  };

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    submit();
  };

  return (
    <div className={styles.conversation} data-empty={empty || undefined}>
      {empty ? null : (
        <div className={styles.header}>
          <CutText className={styles.model} text={modelName} />
          <Button size="small" variant="quiet" className={styles.fresh} disabled={streaming} onClick={newConversation}>
            {t("action.newConversation")}
          </Button>
        </div>
      )}

      {empty ? (
        <div className={styles.hero}>
          <h2 className={styles.heroName}>{modelName}</h2>
          <p>{t("chat.empty.hint")}</p>
        </div>
      ) : (
        <ol
          ref={logRef}
          tabIndex={-1}
          className={styles.log}
          data-following={following || undefined}
          role="log"
          aria-label={t("chat.log.label")}
          aria-busy={streaming}
        >
          {exchanges.map((exchange, index) => (
            <ExchangeView
              key={exchange.id}
              exchange={exchange}
              last={index === exchanges.length - 1}
              streaming={streaming}
              onSendAgain={sendAgain}
              onTryAgain={tryAgain}
              clipboard={clipboard}
            />
          ))}
        </ol>
      )}

      <div className={styles.dock}>
        {!empty && !following ? (
          <div className={styles.latest}>
            <Button size="small" icon={<IconArrowDown size={16} />} onClick={latest}>
              {t("action.latestMessage")}
            </Button>
          </div>
        ) : null}
        <form onSubmit={onSubmit} onKeyDown={onFormKeyDown}>
          <TextArea
            ref={inputRef}
            label={t("chat.input.label")}
            hideLabel
            placeholder={t("chat.input.placeholder")}
            aria-describedby={hintId}
            rows={1}
            value={draft}
            onChange={(event) => onDraftChange(event.target.value)}
            onKeyDown={onKeyDown}
            action={
              /* One button for both: the focus stays on it from Send to Stop and back. */
              streaming ? (
                <IconButton label={t("action.stop")} variant="primary" type="button" hideTooltip onClick={onStop}>
                  <IconStop />
                </IconButton>
              ) : (
                <IconButton label={t("action.send")} variant="primary" type="submit">
                  <IconSend />
                </IconButton>
              )
            }
          />
          <p id={hintId} className={styles.hint}>
            {t("chat.input.hint")}
          </p>
        </form>
      </div>
    </div>
  );
}
