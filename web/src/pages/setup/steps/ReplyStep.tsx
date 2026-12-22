import { useEffect, useRef, useState, type FormEvent } from "react";

import { useApiClient } from "../../../api/provider";
import type { Instance } from "../../../api/types.gen";
import { useT } from "../../../strings";
import { Button } from "../../../ui/Button";
import { Link } from "../../../ui/Link";
import { Notice } from "../../../ui/Notice";
import { Spinner } from "../../../ui/Spinner";
import { TextArea } from "../../../ui/TextArea";
import { NO_SETTINGS } from "../../chat/chatSettings";
import { chatRequest, splitThinking, streamChat } from "../../chat/chatStream";
import { Markdown } from "../../chat/Markdown";
import { messageOf } from "../../serve/Serve";
import styles from "../Setup.module.css";

type Status = "idle" | "streaming" | "stopped" | "failed";

/**
 * The first reply: one prompt to the loaded model, and its reply as it
 * streams. The request is the one of the Chat page. A finished reply counts as
 * the first reply of this visit.
 */
export function ReplyStep({
  instance,
  onReplied,
}: {
  readonly instance: Instance;
  /** Called once with the model name and the text of the finished reply. */
  readonly onReplied: (model: string, text: string) => void;
}) {
  const t = useT();
  const client = useApiClient();
  const [text, setText] = useState(() => t("setup.reply.prompt"));
  const [status, setStatus] = useState<Status>("idle");
  const [reply, setReply] = useState("");
  const [failure, setFailure] = useState<string | null>(null);
  const controller = useRef<AbortController | null>(null);
  // The reply as it streams, for the call when the stream ends.
  const replyRef = useRef("");

  // A reply that is still open stops when the step leaves the page.
  useEffect(() => () => controller.current?.abort(), []);

  const send = async (): Promise<void> => {
    const prompt = text.trim();
    if (prompt === "" || controller.current !== null) {
      return;
    }
    const abort = new AbortController();
    controller.current = abort;
    setStatus("streaming");
    setReply("");
    replyRef.current = "";
    setFailure(null);
    const outcome = await streamChat({
      client,
      request: chatRequest(instance.served_name, [{ role: "user", content: prompt }], NO_SETTINGS),
      signal: abort.signal,
      now: Date.now,
      onText: (piece) => {
        replyRef.current += piece;
        setReply((current) => current + piece);
      },
    });
    if (controller.current !== abort) {
      return;
    }
    controller.current = null;
    switch (outcome.kind) {
      case "done":
        onReplied(instance.model_name, splitThinking(replyRef.current).reply);
        return;
      case "stopped":
        setStatus("stopped");
        return;
      case "cut":
        setStatus("failed");
        setFailure(t("setup.reply.cut"));
        return;
      case "failed":
        setStatus("failed");
        setFailure(messageOf(t, outcome.error));
        return;
    }
  };

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    void send();
  };
  const streaming = status === "streaming";
  const shown = splitThinking(reply).reply;

  return (
    <>
      <form className={styles.form} onSubmit={onSubmit} noValidate>
        <TextArea
          label={t("chat.input.label")}
          rows={2}
          value={text}
          onChange={(event) => setText(event.target.value)}
          disabled={streaming}
        />
        <div className={styles.actions}>
          {streaming ? (
            <Button variant="plain" onClick={() => controller.current?.abort()}>
              {t("action.stop")}
            </Button>
          ) : (
            <Button type="submit" variant="primary" disabled={text.trim() === ""}>
              {t("action.send")}
            </Button>
          )}
        </div>
      </form>
      {streaming && shown === "" ? (
        <p className={styles.quiet}>
          <Spinner size={16} />
        </p>
      ) : null}
      {shown === "" ? null : <Markdown text={shown} />}
      {status === "stopped" ? <p className={styles.quiet}>{t("setup.reply.stopped")}</p> : null}
      {status === "failed" && failure !== null ? (
        <Notice
          kind="failure"
          live
          title={t("setup.reply.failed")}
          actions={
            <Button size="small" onClick={() => void send()}>
              {t("action.tryAgain")}
            </Button>
          }
        >
          {failure}
        </Notice>
      ) : null}
      <p className={styles.quiet}>
        <Link href="/chat">{t("action.openChat")}</Link>
      </p>
    </>
  );
}
