// The job of the Prep section: the running job with its phases, progress,
// output and Cancel, and the job that ended last.

import type { ReactNode } from "react";

import {
  PrepJobCancelled,
  PrepJobDone,
  PrepJobFailed,
  PrepJobInterrupted,
  type PrepJob,
} from "../../../api/types.gen";
import { useT } from "../../../strings";
import { Button } from "../../../ui/Button";
import { sizeText } from "../../../ui/format";
import { Meter } from "../../../ui/Meter";
import { Notice } from "../../../ui/Notice";
import { failureKey, PHASES, phaseKey, progressPercent, warningKeys } from "./prepData";
import styles from "./Prep.module.css";

/** The running job: its phases, the progress, the last lines of the output, and Cancel. */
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
            done: sizeText(t, job.done_bytes) ?? t("reading.none"),
            total: sizeText(t, job.total_bytes) ?? t("reading.none"),
          })}
        </p>
      ) : null}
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

/** The job that ended last: its result, its failure text, and its output. */
export function FinishedJob({ job }: { readonly job: PrepJob }) {
  const t = useT();
  const warnings = warningKeys(job.warnings);
  let result: ReactNode;
  if (job.state === PrepJobDone) {
    result = (
      <Notice kind="success" title={t("prep.job.done", { output: job.output_name })}>
        {job.output_path !== "" ? <p className={styles.path}>{job.output_path}</p> : null}
        {job.pack_bytes > 0 ? <p className={styles.quiet}>{sizeText(t, job.pack_bytes)}</p> : null}
      </Notice>
    );
  } else if (job.state === PrepJobCancelled) {
    result = <Notice kind="info" title={t("prep.job.cancelled", { source: job.source_title })} />;
  } else if (job.state === PrepJobInterrupted) {
    result = <Notice kind="caution" title={t("prep.job.interrupted", { source: job.source_title })} />;
  } else if (job.state === PrepJobFailed) {
    result = (
      <Notice kind="failure" title={t("prep.job.failed", { source: job.source_title })}>
        <p>{t(failureKey(job.code))}</p>
        {job.message !== "" ? <p>{job.message}</p> : null}
        {job.detail !== "" ? <pre className={styles.log}>{job.detail}</pre> : null}
      </Notice>
    );
  } else {
    // A state from a newer daemon: the page says so and shows no result.
    result = <Notice kind="info" title={t("prep.job.unknownState")} />;
  }
  return (
    <div className={styles.job}>
      {result}
      {warnings.map((key) => (
        <Notice key={key} kind="caution" title={t(key)} />
      ))}
    </div>
  );
}
