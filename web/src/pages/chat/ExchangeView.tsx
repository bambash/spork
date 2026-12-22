import { memo, useRef, type ReactNode } from "react";

import { useT, type Translate } from "../../strings";
import { Button, IconButton } from "../../ui/Button";
import { formatAmount } from "../../ui/format";
import { IconRetry } from "../../ui/icons";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import type { ClipboardWriter } from "../../ui/useCopy";
import type { ChatPromptProgress } from "../../api/types.gen";
import { messageOf } from "../serve/Serve";
import { splitThinking, type ChatOutcome } from "./chatStream";
import { CopyButton } from "./CopyButton";
import type { Exchange } from "./exchange";
import { Markdown } from "./Markdown";
import { percentOf } from "./ReadingStatus";
import styles from "./ExchangeView.module.css";

// The line under a reply: the wait, the speed, the reason it stopped, or the failure.
// A restored reply has no live announcement, and a stored failure has no text.
// While the engine reads the prompt, the wait shows how much it has read. The
// line is silent for a screen reader: ReadingStatus speaks it instead.
function replyNote(
  t: Translate,
  outcome: ChatOutcome | "streaming",
  waiting: boolean,
  restored: boolean,
  reading: ChatPromptProgress | null,
): ReactNode {
  if (outcome === "streaming") {
    if (!waiting) {
      return null;
    }
    return reading === null ? (
      <p className={styles.quiet}>
        <Spinner size={14} /> {t("chat.waiting")}
      </p>
    ) : (
      <p className={styles.quiet} aria-live="off">
        <Spinner size={14} />{" "}
        {t("chat.reading", {
          percent: percentOf(reading),
          read: formatAmount(reading.processed),
          total: formatAmount(reading.total),
        })}
      </p>
    );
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
        <Notice kind="caution" live={!restored} title={t("chat.cut.title")}>
          {t("chat.cut.body")}
        </Notice>
      );
    case "failed":
      return (
        <Notice kind="failure" live={!restored} title={t("chat.failed.title")}>
          {restored ? t("chat.failed.restored") : messageOf(t, outcome.error)}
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

/** Props of one exchange: its message and its reply. */
export interface ExchangeViewProps {
  readonly exchange: Exchange;
  /** True for the last exchange: its message can be edited, its reply can be tried again, and its actions always show under a reply. */
  readonly last: boolean;
  /** True while no action can send: a reply streams, an edit is open, or nothing can be sent. */
  readonly streaming: boolean;
  /** How much of the prompt the engine has read, for the reply that streams. Null otherwise. */
  readonly reading: ChatPromptProgress | null;
  readonly onEdit: (exchange: Exchange) => void;
  readonly onSendAgain: (exchange: Exchange) => void;
  readonly onTryAgain: (exchange: Exchange) => void;
  readonly clipboard: ClipboardWriter | undefined;
}

/**
 * One exchange of the log. The page keeps an exchange object while it does not
 * change, so the memo skips the exchanges of earlier replies while a new one streams.
 */
export const ExchangeView = memo(function ExchangeView({
  exchange,
  last,
  streaming,
  reading,
  onEdit,
  onSendAgain,
  onTryAgain,
  clipboard,
}: ExchangeViewProps) {
  const t = useT();
  const promptRef = useRef<HTMLParagraphElement>(null);
  const replyRef = useRef<HTMLDivElement>(null);
  const parts = splitThinking(exchange.text);
  const thinking = [exchange.thinking.trim(), parts.thinking].filter((part) => part !== "").join("\n\n");
  const hasReply = parts.reply.trim() !== "";
  const live = exchange.outcome === "streaming";
  // A reply stopped before its first word is not shown. Its message shows as not answered instead.
  const dropped = exchange.outcome !== "streaming" && exchange.outcome.kind === "stopped" && !hasReply;
  const unanswered = !live && !hasReply;
  const restored = exchange.restored === true;
  return (
    <>
      {/* A reply stored without its prompt has no user message to draw. */}
      {exchange.prompt === "" ? null : (
        <li className={styles.user}>
          <p className="visually-hidden">{t("chat.you")}</p>
          <p ref={promptRef} className={styles.bubble}>
            {exchange.prompt}
          </p>
          {unanswered ? (
            <div className={styles.unanswered}>
              <p className={styles.quiet}>{t("chat.unanswered")}</p>
              <Button size="small" variant="quiet" disabled={streaming} onClick={() => onSendAgain(exchange)}>
                {t("action.sendAgain")}
              </Button>
            </div>
          ) : null}
          <div className={styles.actions} data-shown={(last && unanswered) || undefined}>
            <CopyButton text={exchange.prompt} target={promptRef} clipboard={clipboard} />
            {last ? (
              <Button
                size="small"
                variant="quiet"
                aria-label={t("action.editAndSend")}
                disabled={streaming}
                onClick={() => onEdit(exchange)}
              >
                {t("action.edit")}
              </Button>
            ) : null}
          </div>
        </li>
      )}
      {dropped ? null : (
        <li className={styles.reply}>
          {/* A reply read back does not know its model, unless it is the last one. The name is never a guess. */}
          <p className={styles.who}>{exchange.modelName !== "" ? exchange.modelName : t("chat.reply.label")}</p>
          {thinking !== "" ? <Thinking text={thinking} live={live && !hasReply} /> : null}
          {hasReply ? (
            <div ref={replyRef} className={styles.text}>
              <Markdown text={parts.reply} />
            </div>
          ) : null}
          {replyNote(t, exchange.outcome, live && !hasReply && thinking === "", restored, reading)}
          {!live && hasReply ? (
            <div className={styles.actions} data-shown={last || undefined}>
              <CopyButton text={parts.reply} target={replyRef} clipboard={clipboard} />
              {last ? (
                <IconButton
                  label={t("action.tryAgain")}
                  variant="quiet"
                  size="small"
                  disabled={streaming}
                  onClick={() => onTryAgain(exchange)}
                >
                  <IconRetry size={16} />
                </IconButton>
              ) : null}
            </div>
          ) : null}
        </li>
      )}
    </>
  );
});
