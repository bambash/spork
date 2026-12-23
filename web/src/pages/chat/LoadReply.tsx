import { useT, type Translate } from "../../strings";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { AdviceActionModels, InstanceLoading, InstanceQueued, InstanceReady, InstanceStarting, type Instance } from "../../api/types.gen";
import { FailureAdvice } from "../serve/FailureAdvice";
import { adviceOf } from "../serve/advice";
import { messageOf } from "../serve/Serve";
import { failureText } from "../serve/refusal";
import { cancelNoteOf, replacedNoteOf } from "../serve/swap";
import { EngineLog } from "../models/EngineLog";
import { RowProgress } from "../models/RowProgress";
import { stateText } from "../models/rows";
import { loadedNoteOf, type LoadWait, type WaitView } from "./loadWait";
import styles from "./ExchangeView.module.css";

/** The sentence that a screen reader hears for a wait, or an empty text. It is said once per change. */
export function saidOf(t: Translate, view: WaitView): string {
  return view.kind === "waiting" ? stateText(t, view.state) : "";
}

/**
 * The sentence on what is loaded. A cancel that the page sent has its own note, from its answer and the list.
 * Any other instance uses the list as it is now.
 */
function loadedNote(t: Translate, instance: Instance | null, instances: readonly Instance[], cancelled: Instance | null): string | null {
  if (cancelled !== null && instance !== null && cancelled.id === instance.id) {
    const note = cancelNoteOf(t, cancelled, instances);
    if (note !== null) {
      return note;
    }
  }
  return loadedNoteOf(t, instance, instances);
}

/** Props of the place of the reply during a wait. */
export interface LoadReplyProps {
  readonly wait: LoadWait;
  readonly view: WaitView;
  readonly instances: readonly Instance[];
  /** The error of the newest cancel, or null. It says that the load did not cancel. */
  readonly cancelError: unknown;
  /** The answer of the newest cancel, or null. Its note says what the cancel did. */
  readonly cancelled: Instance | null;
  /** True while a cancel of this load is out. Until its answer the load is stopping: it does not keep loading. */
  readonly cancelling: boolean;
  /** Loads the model again and sends the message when it is ready. Undefined when that cannot be done now. */
  readonly onLoadAgain?: (() => void) | undefined;
}

/**
 * The last item of the log while a message waits for its model. It shows the
 * state of the load, and why the load stopped or failed. It does not announce
 * the state: the hidden status of the page does that.
 */
export function LoadReply({ wait, view, instances, cancelError, cancelled, cancelling, onLoadAgain }: LoadReplyProps) {
  const t = useT();
  // The text is still in the box after a stop or a failure, unless it came from the log.
  const kept = wait.message.from === "draft" || wait.message.from === "edit";
  const keptNote = kept ? <p className={styles.quiet}>{t("chat.load.kept")}</p> : null;
  // A cancel that is out: the load is stopping, and nothing says that it keeps loading until the answer comes.
  if (cancelling && wait.started && (view.kind === "stopped" || view.kind === "stopping")) {
    return (
      <li className={styles.reply}>
        <p className={styles.quiet}>
          <Spinner size={14} /> {t("chat.load.stopping")}
        </p>
        {keptNote}
      </li>
    );
  }
  // A cancel that failed says so. The load goes on, and the message is not sent.
  const cancelNotice =
    wait.started && cancelError !== null && cancelError !== undefined ? (
      <Notice kind="failure" live title={t("models.load.cancelFailed")}>
        {messageOf(t, cancelError)}
      </Notice>
    ) : null;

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
            onLoadAgain={onLoadAgain}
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
    case "stopping":
      // The answer of the start is still out. The wait ends with the answer: a cancel is sent only if the list allows it.
      return (
        <li className={styles.reply}>
          <p className={styles.quiet}>
            <Spinner size={14} /> {t("chat.load.stopping")}
          </p>
          {keptNote}
        </li>
      );
    case "gone":
      // The list held the load and no longer does. The page claims nothing about the load itself.
      return (
        <li className={styles.reply}>
          <p className={styles.quiet}>{t("chat.load.ended")}</p>
          {loadedNote(t, null, instances, cancelled) === null ? null : (
            <p className={styles.quiet}>{loadedNote(t, null, instances, cancelled)}</p>
          )}
          {keptNote}
        </li>
      );
    case "stopped": {
      const { instance } = view;
      // A model that is ready is a fact: the load finished, and nothing was stopped.
      if (instance !== null && instance.state === InstanceReady) {
        return (
          <li className={styles.reply}>
            <p className={styles.quiet}>{loadedNote(t, instance, instances, cancelled)}</p>
            {keptNote}
          </li>
        );
      }
      // A load that this page started and that still waits or loads: Stop cancelled nothing, and the load goes on.
      const going =
        instance !== null &&
        (instance.state === InstanceQueued || instance.state === InstanceStarting || instance.state === InstanceLoading);
      if (wait.started && going) {
        return (
          <li className={styles.reply}>
            <p className={styles.quiet}>
              <Spinner size={14} /> {t("chat.load.goesOn", { model: wait.model.name })}
            </p>
            {cancelNotice}
            {keptNote}
          </li>
        );
      }
      const note = loadedNote(t, instance, instances, cancelled);
      return (
        <li className={styles.reply}>
          <p className={styles.quiet}>{t("chat.load.stopped")}</p>
          {note === null ? null : <p className={styles.quiet}>{note}</p>}
          {cancelNotice}
          {keptNote}
        </li>
      );
    }
  }
}
