// The job of the Prep section: the running job with its phases, progress,
// output and Cancel, and the job that ended last.

import { useEffect, useState, type ReactNode } from "react";

import {
  PrepJobCancelled,
  PrepJobDone,
  PrepJobFailed,
  PrepJobInterrupted,
  PrepJobRunning,
  PrepPhaseConvert,
  type PrepJob,
} from "../../../api/types.gen";
import { useT } from "../../../strings";
import { Button } from "../../../ui/Button";
import { sizeText } from "../../../ui/format";
import { Meter } from "../../../ui/Meter";
import { Notice } from "../../../ui/Notice";
import {
  currentPhaseText,
  elapsedText,
  failureKey,
  PHASES,
  phaseKey,
  progressPercent,
  shownDoneBytes,
  warningKeys,
} from "./prepData";
import styles from "./Prep.module.css";

/**
 * The time since a job started, counted each second while the job runs. The
 * timer stops when the job ends and is cleared when the view goes away. The
 * time is plain text, not a live region, so a reader is not told each second.
 */
function JobClock({ startedAt, active }: { readonly startedAt: string; readonly active: boolean }) {
  const t = useT();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) {
      return undefined;
    }
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [active, startedAt]);
  const time = elapsedText(startedAt, now);
  if (time === null) {
    return null;
  }
  return <p className={styles.quiet}>{t("prep.job.elapsed", { time })}</p>;
}

/**
 * The running job: its phases, the progress, the time since it started, the
 * last lines of the output, and Cancel. The phase sits in a status line, so a
 * change of phase is read out; the rest is read on demand.
 */
export function RunningJob({
  job,
  onCancel,
}: {
  readonly job: PrepJob;
  readonly onCancel: () => void;
}) {
  const t = useT();
  const current = PHASES.indexOf(job.phase);
  const hasTotal = job.total_bytes > 0;
  return (
    <div className={styles.job}>
      <h3 className={styles.subhead}>{t("prep.job.title", { source: job.source_title })}</h3>
      <p role="status" className={styles.quiet}>
        {currentPhaseText(t, job)}
      </p>
      <ol className={styles.phases} aria-label={t("prep.job.phases")}>
        {PHASES.map((phase, index) => {
          const key = phaseKey(phase);
          return (
            <li
              key={phase}
              className={index < current ? styles.done : undefined}
              aria-current={phase === job.phase ? "step" : undefined}
            >
              {key === null ? phase : t(key)}
            </li>
          );
        })}
      </ol>
      <Meter
        label={t("prep.job.meter")}
        value={hasTotal ? progressPercent(job) : null}
        max={100}
        unit="%"
      />
      {hasTotal ? (
        <p className={styles.quiet}>
          {t("prep.job.progress", {
            done: sizeText(t, shownDoneBytes(job)) ?? t("reading.none"),
            total: sizeText(t, job.total_bytes) ?? t("reading.none"),
          })}
        </p>
      ) : null}
      <JobClock startedAt={job.started_at} active={job.state === PrepJobRunning} />
      {job.phase === PrepPhaseConvert ? <p className={styles.quiet}>{t("prep.job.patience")}</p> : null}
      {job.section !== "" ? <p className={styles.quiet}>{t("prep.job.section", { name: job.section })}</p> : null}
      {warningKeys(job.warnings).map((key) => (
        <Notice key={key} kind="caution" title={t(key)} />
      ))}
      {job.log_tail.length > 0 ? (
        <>
          <p className={styles.quiet}>{t("prep.job.log")}</p>
          <pre className={styles.log}>{job.log_tail.join("\n")}</pre>
        </>
      ) : null}
      <p className={styles.quiet}>{t("prep.job.restartNote")}</p>
      <div className={styles.actions}>
        <Button
          size="small"
          variant="quiet"
          aria-label={t("prep.job.cancel.named", { source: job.source_title })}
          onClick={onCancel}
        >
          {t("prep.job.cancel")}
        </Button>
      </div>
    </div>
  );
}

/**
 * The job that ended last: its result, its failure text, and its output.
 * `live` says that the job ended while the page was open, so its result is
 * announced. A result that was already over when the page opened is not.
 * The drafter notice of a done job is shown by the history, not here.
 */
export function FinishedJob({ job, live }: { readonly job: PrepJob; readonly live: boolean }) {
  const t = useT();
  let result: ReactNode;
  if (job.state === PrepJobDone) {
    result = (
      <Notice kind="success" live={live} title={t("prep.job.done", { output: job.output_name })}>
        {job.output_path !== "" ? <p className={styles.path}>{job.output_path}</p> : null}
        {job.pack_bytes > 0 ? <p className={styles.quiet}>{sizeText(t, job.pack_bytes)}</p> : null}
      </Notice>
    );
  } else if (job.state === PrepJobCancelled) {
    result = <Notice kind="info" live={live} title={t("prep.job.cancelled", { source: job.source_title })} />;
  } else if (job.state === PrepJobInterrupted) {
    result = <Notice kind="caution" live={live} title={t("prep.job.interrupted", { source: job.source_title })} />;
  } else if (job.state === PrepJobFailed) {
    result = (
      <Notice kind="failure" live={live} title={t("prep.job.failed", { source: job.source_title })}>
        <p>{t(failureKey(job.code))}</p>
        {job.message !== "" ? <p>{job.message}</p> : null}
        {job.detail !== "" ? <pre className={styles.log}>{job.detail}</pre> : null}
      </Notice>
    );
  } else {
    // A state from a newer daemon: the page says so and shows no result.
    result = <Notice kind="info" live={live} title={t("prep.job.unknownState")} />;
  }
  return (
    <div className={styles.job}>
      {result}
      {job.state === PrepJobDone
        ? null
        : warningKeys(job.warnings).map((key) => <Notice key={key} kind="caution" title={t(key)} />)}
    </div>
  );
}
