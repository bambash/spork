import { EngineStepRunning, type Engine, type EngineInstall } from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { Meter } from "../../ui/Meter";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { checkSkipped, failureKey, isCancelled, isDone, stepKey, stepStateKey } from "./installData";
import styles from "./Engines.module.css";

/**
 * The steps of a running install, the output, and Cancel. Only the title and
 * the current step sit in the live region; the rest is read on demand.
 */
export function InstallProgress({
  engine,
  job,
  canCancel,
  cancelling,
  onCancel,
  compact = false,
}: {
  readonly engine: Pick<Engine, "name">;
  readonly job: EngineInstall;
  readonly canCancel: boolean;
  readonly cancelling: boolean;
  readonly onCancel: () => void;
  /** A card of a notification: the bar of a download and Cancel, without the steps and the output. */
  readonly compact?: boolean;
}) {
  const t = useT();
  const title = t("engines.install.title", { engine: engine.name, version: job.version });
  const current = job.steps.find((step) => step.state === EngineStepRunning);
  if (compact) {
    return (
      <div className={styles.release}>
        {current !== undefined && current.total_bytes > 0 ? (
          <Meter label={t("notify.engineInstall.progress")} value={current.done_bytes} max={current.total_bytes} />
        ) : null}
        <div className={styles.actions}>
          <Button
            size="small"
            variant="quiet"
            disabled={!canCancel}
            busy={cancelling}
            aria-label={t("engines.install.cancel.named", { engine: engine.name, version: job.version })}
            onClick={onCancel}
          >
            {t("engines.install.cancel")}
          </Button>
        </div>
      </div>
    );
  }
  return (
    <div className={styles.release}>
      <p className={styles.text} role="status">
        <Spinner size={16} />{" "}
        {current === undefined
          ? t("engines.install.statusNoStep", { title })
          : t("engines.install.status", { title, step: t(stepKey(current.name)) })}
      </p>
      <ol className={styles.steps} aria-label={t("engines.install.steps")}>
        {job.steps.map((step) => (
          <li key={step.name}>
            {step.state === EngineStepRunning && step.total_bytes > 0 ? (
              <Meter label={t(stepKey(step.name))} value={step.done_bytes} max={step.total_bytes} />
            ) : (
              <span>
                {t(stepKey(step.name))}: {t(stepStateKey(step.state))}
                {step.note !== "" ? ` (${step.note})` : ""}
              </span>
            )}
          </li>
        ))}
      </ol>
      {job.warnings.map((warning) => (
        <p key={warning} className={styles.quiet}>
          {warning}
        </p>
      ))}
      {job.log_tail.length > 0 ? (
        <>
          <p className={styles.quiet}>{t("engines.install.log")}</p>
          <pre className={styles.log}>{job.log_tail.join("\n")}</pre>
        </>
      ) : null}
      <div className={styles.actions}>
        <Button
          size="small"
          variant="quiet"
          disabled={!canCancel}
          busy={cancelling}
          aria-label={t("engines.install.cancel.named", { engine: engine.name, version: job.version })}
          onClick={onCancel}
        >
          {t("engines.install.cancel")}
        </Button>
      </div>
      <p className={styles.quiet}>{t("engines.install.restartNote")}</p>
    </div>
  );
}

/** The plain words of a failure that has them, or the message of the daemon. */
function failureText(t: Translate, code: string, message: string): string {
  const key = failureKey(code);
  return key === null ? message : t(key);
}

/** The result of the install that ended last. */
export function InstallResult({ engine, job }: { readonly engine: Engine; readonly job: EngineInstall }) {
  const t = useT();
  if (isDone(job)) {
    return (
      <Notice kind="success" title={t("engines.install.done", { engine: engine.name, version: job.version })}>
        <p className={styles.text}>
          {job.made_default ? t("engines.install.done.default") : t("engines.install.done.plain")}
        </p>
        {job.default_error !== "" ? (
          <p className={styles.text}>{t("engines.install.done.defaultFailed", { reason: job.default_error })}</p>
        ) : null}
        {checkSkipped(job) ? <p className={styles.quiet}>{t("engines.install.checkSkipped")}</p> : null}
      </Notice>
    );
  }
  if (isCancelled(job)) {
    return (
      <Notice kind="info" title={t("engines.install.cancelled", { engine: engine.name, version: job.version })}>
        {job.message}
      </Notice>
    );
  }
  return (
    <Notice kind="failure" title={t("engines.install.failed", { engine: engine.name, version: job.version })}>
      <p className={styles.text}>{t("engines.install.failedAt", { step: t(stepKey(job.failed_step)) })}</p>
      <p className={styles.text}>{failureText(t, job.code, job.message)}</p>
      {job.code !== "" ? <p className={styles.quiet}>{t("engines.install.failedCode", { code: job.code })}</p> : null}
      {job.detail !== "" ? <pre className={styles.log}>{job.detail}</pre> : null}
      {job.log_tail.length > 0 ? (
        <>
          <p className={styles.quiet}>{t("engines.install.log")}</p>
          <pre className={styles.log}>{job.log_tail.join("\n")}</pre>
        </>
      ) : null}
    </Notice>
  );
}
