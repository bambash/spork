import { useT, type Translate } from "../../strings";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { AdviceActionModels, type Instance } from "../../api/types.gen";
import { FailureAdvice } from "../serve/FailureAdvice";
import { adviceOf } from "../serve/advice";
import { failureText } from "../serve/refusal";
import { replacedNoteOf } from "../serve/swap";
import { EngineLog } from "../models/EngineLog";
import { RowProgress } from "../models/RowProgress";
import { stateText } from "../models/rows";
import { loadedNoteOf, type LoadWait, type WaitView } from "./loadWait";
import styles from "./ExchangeView.module.css";

/** The sentence that a screen reader hears for a wait, or an empty text. It is said once per change. */
export function saidOf(t: Translate, view: WaitView): string {
  return view.kind === "waiting" ? stateText(t, view.state) : "";
}

/** Props of the place of the reply during a wait. */
export interface LoadReplyProps {
  readonly wait: LoadWait;
  readonly view: WaitView;
  readonly instances: readonly Instance[];
}

/**
 * The last item of the log while a message waits for its model. It shows the
 * state of the load, and why the load stopped or failed. It does not announce
 * the state: the hidden status of the page does that.
 */
export function LoadReply({ wait, view, instances }: LoadReplyProps) {
  const t = useT();
  // The text is still in the box after a stop or a failure, unless it came from the log.
  const kept = wait.message.from === "draft" || wait.message.from === "edit";
  const keptNote = kept ? <p className={styles.quiet}>{t("chat.load.kept")}</p> : null;

  switch (view.kind) {
    case "waiting":
      return (
        <li className={styles.reply}>
          <p className={styles.quiet}>
            <Spinner size={14} /> {stateText(t, view.state)}
          </p>
          {view.state.kind === "progress" && view.state.instance !== null ? (
            <RowProgress label={t("ticket.progress")} value={view.state.instance.progress} />
          ) : null}
        </li>
      );
    case "ready":
      return (
        <li className={styles.reply}>
          <p className={styles.quiet}>
            <Spinner size={14} /> {t("chat.waiting")}
          </p>
        </li>
      );
    case "refused": {
      const text = failureText(t, view.failure, instances);
      return (
        <li className={styles.reply}>
          <Notice kind="failure" live title={text.title}>
            {text.body}
          </Notice>
          {keptNote}
        </li>
      );
    }
    case "failed": {
      const { instance } = view;
      const note = instance.replaces === undefined ? null : replacedNoteOf(t, instance.replaces, instances);
      const modelsAdvised = adviceOf(instance)?.action === AdviceActionModels;
      return (
        <li className={styles.reply}>
          {note === null ? null : <p className={styles.quiet}>{note}</p>}
          <FailureAdvice
            instance={instance}
            live
            primary={false}
            log={
              <EngineLog
                lines={instance.failure?.log_tail ?? []}
                reading={false}
                failed={false}
                harmless={adviceOf(instance)?.harmless_lines ?? []}
              />
            }
          />
          {modelsAdvised ? null : <Link href="/models">{t("action.openModels")}</Link>}
          {keptNote}
        </li>
      );
    }
      case "stopped": {
      const note = loadedNoteOf(t, view.instance, instances);
      return (
        <li className={styles.reply}>
          <p className={styles.quiet}>{t("chat.load.stopped")}</p>
          {note === null ? null : <p className={styles.quiet}>{note}</p>}
          {keptNote}
        </li>
      );
    }
  }
}
