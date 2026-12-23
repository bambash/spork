import { useCallback, useEffect, useId, useLayoutEffect, useRef, type ReactNode } from "react";

import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { IconArrowDown } from "../../ui/icons";
import type { ClipboardWriter } from "../../ui/useCopy";
import type { ChatPromptProgress, ConversationSettings } from "../../api/types.gen";
import type { Exchange } from "./exchange";
import { ExchangeView } from "./ExchangeView";
import { useFollowEnd, type LogScroller } from "./followEnd";
import type { ModelRow } from "./ModelChoice";
import { MessageBox } from "./MessageBox";
import { ReadingStatus } from "./ReadingStatus";
import styles from "./ConversationView.module.css";

/**
 * Props of the conversation. It draws the exchanges it is given and holds no
 * conversation state, so the page above can feed it from any source.
 */
export interface ConversationViewProps {
  /** False when no message can be sent: the model is off, or the page cannot write. */
  readonly canSend: boolean;
  readonly exchanges: readonly Exchange[];
  readonly streaming: boolean;
  /** How much of the prompt the engine has read, for the last reply. Null when it says nothing. */
  readonly reading: ChatPromptProgress | null;
  /** The text of the box: the draft, or the message that is edited. */
  readonly draft: string;
  readonly onDraftChange: (draft: string) => void;
  /** Sends the draft. */
  readonly onSend: () => void;
  readonly onStop: () => void;
  /** True while the box holds the last message for a change. */
  readonly editing: boolean;
  readonly onEdit: (exchange: Exchange) => void;
  /** Ends the edit and leaves the message as it was. */
  readonly onCancelEdit: () => void;
  readonly onSendAgain: (exchange: Exchange) => void;
  readonly onTryAgain: (exchange: Exchange) => void;
  /** Draws the model list in the box's panel. See MessageBox. */
  readonly picker: (onChoose: (row: ModelRow) => void) => ReactNode;
  /** The model that gets the next message, named on the button. See MessageBox. */
  readonly named: { readonly name: string | null; readonly loading: boolean };
  readonly onChooseModel: (row: ModelRow) => void;
  /** The settings of the conversation, and the function that sets them. */
  readonly settings: ConversationSettings;
  readonly onSettings: (settings: ConversationSettings) => void;
  /** True when the chosen model can answer without thinking. The box then shows the switch. */
  readonly thinkingSwitch: boolean;
  /** Drawn above the box: a notice of a save, or the reason that nothing can be sent. */
  readonly note?: ReactNode;
  /** The last item of the log while a message waits for its model, or null. */
  readonly loading: ReactNode;
  /** True while a message waits for its model. The box is read-only then, and Stop ends the wait. */
  readonly waiting: boolean;
  /** True while a question covers the box. See MessageBox. */
  readonly asking: boolean;
  /** The line above the box that says what a send does. Empty when nothing is said. */
  readonly line: string;
  /** The state of a wait for a screen reader, said once per change. Empty when nothing is said. */
  readonly said: string;
  /** True when the box takes the focus, such as after a new conversation. */
  readonly takeFocus: boolean;
  /** True when the box takes the focus as the view opens, but only if nothing else has it. */
  readonly focusIfFree: boolean;
  readonly scroller: LogScroller;
  readonly clipboard: ClipboardWriter | undefined;
}

/** The conversation: the log, and the message box at the bottom of the window. */
export function ConversationView({
  canSend,
  exchanges,
  streaming,
  reading,
  draft,
  onDraftChange,
  onSend,
  onStop,
  editing,
  onEdit,
  onCancelEdit,
  onSendAgain,
  onTryAgain,
  picker,
  named,
  onChooseModel,
  settings,
  onSettings,
  thinkingSwitch,
  note,
  loading,
  waiting,
  asking,
  line,
  said,
  takeFocus,
  focusIfFree,
  scroller,
  clipboard,
}: ConversationViewProps) {
  const t = useT();
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const logRef = useRef<HTMLOListElement>(null);
  const latestRef = useRef<HTMLButtonElement>(null);
  const lineId = useId();
  const empty = exchanges.length === 0 && !loading;
  // The button goes away when the log follows again. The focus moves first, or it falls to the page.
  const keepFocus = useCallback((): void => {
    if (latestRef.current !== null && latestRef.current === document.activeElement) {
      logRef.current?.focus({ preventScroll: true });
    }
  }, []);
  const { following, keepAtEnd, goToEnd } = useFollowEnd(scroller, !empty, keepFocus);

  // The draft counts too: a taller message box must not cover the end of the log. So does the line of an edit.
  useLayoutEffect(() => {
    if (!empty) {
      keepAtEnd();
    }
  }, [empty, exchanges, draft, editing, waiting, loading, keepAtEnd]);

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

  // An edit starts in the box, with the caret after the text. When it ends, the Cancel button can be gone
  // with the focus on it. The box takes the focus then, and a control that still has it keeps it.
  const wasEditing = useRef(false);
  useEffect(() => {
    const box = inputRef.current;
    if (box === null || wasEditing.current === editing) {
      return;
    }
    wasEditing.current = editing;
    if (editing) {
      box.focus({ preventScroll: true });
      box.setSelectionRange(box.value.length, box.value.length);
      box.scrollTop = box.scrollHeight;
      return;
    }
    const active = document.activeElement;
    if (active === null || active === document.body) {
      box.focus({ preventScroll: true });
    }
  }, [editing]);

  // The button that starts a wait can leave with the focus on it, such as Load again. The box takes the focus then,
  // and a control that still has it keeps it.
  useEffect(() => {
    const active = document.activeElement;
    if (waiting && (active === null || active === document.body)) {
      inputRef.current?.focus({ preventScroll: true });
    }
  }, [waiting]);

  const submit = (): void => {
    if (!canSend || streaming || waiting || draft.trim() === "") {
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

  return (
    <div className={styles.conversation} data-empty={empty || undefined}>
      {empty ? (
        <div className={styles.hero}>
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
          aria-busy={streaming || waiting}
        >
          {exchanges.map((exchange, index) => (
            <ExchangeView
              key={exchange.id}
              exchange={exchange}
              last={index === exchanges.length - 1}
              streaming={streaming || !canSend || editing}
              reading={index === exchanges.length - 1 ? reading : null}
              onEdit={onEdit}
              onSendAgain={sendAgain}
              onTryAgain={tryAgain}
              clipboard={clipboard}
            />
          ))}
          {loading}
        </ol>
      )}
      {/* Beside the log, not in it: the log is busy during a reply. */}
      <ReadingStatus reading={reading} />
      <p className="visually-hidden" role="status">
        {said}
      </p>

      <div className={styles.dock}>
        {!empty && !following ? (
          <div className={styles.latest}>
            <Button ref={latestRef} size="small" icon={<IconArrowDown size={16} />} onClick={latest}>
              {t("action.latestMessage")}
            </Button>
          </div>
        ) : null}
        <p id={lineId} className={styles.line} role="status">
          {line}
        </p>
        {note}
        <MessageBox
          inputRef={inputRef}
          draft={draft}
          onDraftChange={onDraftChange}
          canSend={canSend}
          streaming={streaming}
          waiting={waiting}
          asking={asking}
          onSubmit={submit}
          onStop={onStop}
          picker={picker}
          named={named}
          lineId={lineId}
          onChooseModel={onChooseModel}
          settings={settings}
          onSettings={onSettings}
          thinkingSwitch={thinkingSwitch}
          editing={editing}
          onCancelEdit={onCancelEdit}
        />
      </div>
    </div>
  );
}
