// The notice of a loaded model whose engine failed inside a request. It says how
// often the engine failed, what it said, and whether it runs now. The advice and
// its one action show from the second failure on.

import {
  EngineFaultServing,
  EngineFaultStarting,
  EngineFaultStopped,
  type Instance,
} from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
import { formatAmount } from "../../ui/format";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { formatClockTime } from "../serve/fleet";
import styles from "./Models.module.css";

/** Props of the notice. */
export interface EngineFaultNoticeProps {
  /** The ready instance whose field engine_fault is set. */
  readonly instance: Instance;
}

/** The sentence of each phase. A phase that this workbench does not know has none. */
const phaseWords: Readonly<Record<string, StringKey>> = {
  [EngineFaultStopped]: "models.fault.stopped",
  [EngineFaultStarting]: "models.fault.starting",
  [EngineFaultServing]: "models.fault.serving",
};

/**
 * The notice of an engine that failed inside a request. It is a named group. The
 * phase sentence is a status line that is always in the page, so a change of the
 * phase is read out. The notice needs no action from the person, and it has no
 * state of its own.
 */
export function EngineFaultNotice({ instance }: EngineFaultNoticeProps) {
  const t = useT();
  const fault = instance.engine_fault;
  if (fault === undefined) {
    return null;
  }
  const title = t("models.fault.title");
  const phase = phaseWords[fault.phase];
  const time = formatClockTime(fault.last_at) ?? "";
  const count =
    fault.count === 1
      ? t("models.fault.count.one", { model: instance.model_name, time })
      : t("models.fault.count.other", { model: instance.model_name, count: formatAmount(fault.count), time });
  // The wire holds null for no advice; the type of the field reads it as absent.
  const advice = fault.advice ?? null;
  const kind = fault.phase === EngineFaultServing && fault.count === 1 ? "info" : "caution";

  return (
    <div role="group" aria-label={title}>
      <Notice
        kind={kind}
        title={title}
        actions={advice === null ? null : <Link href="/models/engines">{t("action.openEngines")}</Link>}
      >
        <p className={styles.wrapText}>{count}</p>
        <p role="status" className={styles.wrapText}>
          {phase === undefined ? "" : t(phase)}
        </p>
        <p className={styles.wrapText}>
          {fault.message === "" ? (
            t("models.fault.noText")
          ) : (
            <>
              {t("models.fault.said")} <code className={styles.wrapText}>{fault.message}</code>
            </>
          )}
        </p>
        {advice === null ? null : (
          <>
            <p className={styles.wrapText}>{advice.cause}</p>
            <p className={styles.wrapText}>{advice.next_step}</p>
          </>
        )}
      </Notice>
    </div>
  );
}
