import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  type FormEvent,
  type KeyboardEvent,
  type ReactNode,
} from "react";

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
  /** The name of the model that gets the next message, or null when none is ready. */
  readonly modelName: string | null;
  /** The choice of the model, when more than one is ready. It is drawn in the place of the name. */
  readonly modelChoice?: ReactNode;
  /** False when no message can be sent: the model is off, or the page cannot write. */
  readonly canSend: boolean;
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
  /** Starts a new conversation. Null hides the button in the header: the list has one then. */
  readonly onNewConversation: (() => void) | null;
  /** Drawn above the box: a notice of a save, or the reason that nothing can be sent. */
  readonly note?: ReactNode;
  /** True when the box takes the focus, such as after a new conversation. */
  readonly takeFocus: boolean;
  /** True when the box takes the focus as the view opens, but only if nothing else has it. */
  readonly focusIfFree: boolean;
  readonly scroller: LogScroller;
  readonly clipboard: ClipboardWriter | undefined;
}

/** The conversation: a header line, the log, and the message box at the bottom of the window. */
export function ConversationView({
  modelName,
  modelChoice,
  canSend,
  exchanges,
  streaming,
  draft,
  onDraftChange,
  onSend,
  onStop,
  onSendAgain,
  onTryAgain,
  onNewConversation,
  note,
  takeFocus,
  focusIfFree,
  scroller,
  clipboard,
}: ConversationViewProps) {
  const t = useT();
  const hintId = useId();
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const logRef = useRef<HTMLOListElement>(null);
  const latestRef = useRef<HTMLButtonElement>(null);
  const empty = exchanges.length === 0;
  // The button goes away when the log follows again. The focus moves first, or it falls to the page.
  const keepFocus = useCallback((): void => {
    if (latestRef.current !== null && latestRef.current === document.activeElement) {
      logRef.current?.focus({ preventScroll: true });
    }
  }, []);
  const { following, keepAtEnd, goToEnd } = useFollowEnd(scroller, !empty, keepFocus);

  // The draft counts too: a taller message box must not cover the end of the log.
  useLayoutEffect(() => {
    if (!empty) {
      keepAtEnd();
    }
  }, [empty, exchanges, draft, keepAtEnd]);

  // The box takes the focus when the page says so. It is an effect on the prop, because
  // a dialog can give the focus back in a later commit than the change of conversation.
  useEffect(() => {
    if (takeFocus) {
      inputRef.current?.focus();
    }
  }, [takeFocus]);

  // After a load by address the focus is on the page itself. A person who already moved it keeps it.
  useEffect(() => {
    const active = document.activeElement;
    if (focusIfFree && (active === null || active === document.body)) {
      inputRef.current?.focus({ preventScroll: true });
    }
  }, [focusIfFree]);

  const submit = (): void => {
    if (!canSend || streaming || draft.trim() === "") {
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
          {modelChoice ?? (modelName === null ? <span /> : <CutText className={styles.model} text={modelName} />)}
          {onNewConversation === null ? null : (
            <Button size="small" variant="quiet" className={styles.fresh} disabled={streaming} onClick={onNewConversation}>
              {t("action.newConversation")}
            </Button>
          )}
        </div>
      )}

      {empty ? (
        modelName === null ? null : (
          <div className={styles.hero}>
            {modelChoice ?? <h2 className={styles.heroName}>{modelName}</h2>}
            <p>{t("chat.empty.hint")}</p>
          </div>
        )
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
              streaming={streaming || !canSend}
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
            <Button ref={latestRef} size="small" icon={<IconArrowDown size={16} />} onClick={latest}>
              {t("action.latestMessage")}
            </Button>
          </div>
        ) : null}
        {note}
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
                <IconButton label={t("action.send")} variant="primary" type="submit" disabled={!canSend}>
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
