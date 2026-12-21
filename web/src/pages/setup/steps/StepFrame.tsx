import { useId, type ReactNode } from "react";

import { useT, type StringKey } from "../../../strings";
import { Button } from "../../../ui/Button";
import { Status, type StatusTone } from "../../../ui/Badge";
import type { StepId } from "../setupData";
import styles from "../Setup.module.css";

/** How a step shows: done, the one current step, skipped for this visit, or later. */
export type StepView = "done" | "current" | "skipped" | "later";

const titleKeys: Readonly<Record<StepId, StringKey>> = {
  engine: "setup.step.engine",
  folder: "setup.step.folder",
  model: "setup.step.model",
  load: "setup.step.load",
  reply: "setup.step.reply",
  connect: "setup.step.connect",
};

const statusKeys: Readonly<Record<StepView, StringKey>> = {
  done: "setup.status.done",
  current: "setup.status.next",
  skipped: "setup.status.skipped",
  later: "setup.status.later",
};

const toneOf: Readonly<Record<StepView, StatusTone>> = {
  done: "good",
  current: "info",
  skipped: "neutral",
  later: "neutral",
};

export interface StepFrameProps {
  readonly index: number;
  readonly id: StepId;
  readonly view: StepView;
  /** One line that says what is done. It shows only when the step is done. */
  readonly doneText?: string | undefined;
  /** The controls of the step. They show only while the step is current. */
  readonly children?: ReactNode;
  /** A control that stays while the step is done or current, such as Finish. */
  readonly footer?: ReactNode;
  readonly onSkip: () => void;
  readonly onDo: () => void;
}

/**
 * One step of the setup page: a heading with its state in words, and the
 * part that the state calls for. Only the current step is open. A skipped
 * step offers Do this step, and a later step shows its state alone.
 */
export function StepFrame({ index, id, view, doneText, children, footer, onSkip, onDo }: StepFrameProps) {
  const t = useT();
  const headingId = useId();
  return (
    <section className={styles.step} aria-labelledby={headingId} data-state={view}>
      <div className={styles.head}>
        <h2 id={headingId} className={styles.title}>
          {`${index}. ${t(titleKeys[id])}`}
        </h2>
        <Status tone={toneOf[view]}>{t(statusKeys[view])}</Status>
      </div>
      {view === "done" && doneText !== undefined ? <p className={styles.quiet}>{doneText}</p> : null}
      {view === "current" ? children : null}
      {view === "current" ? (
        <div className={styles.actions}>
          <Button size="small" variant="quiet" onClick={onSkip}>
            {t("setup.skip")}
          </Button>
        </div>
      ) : null}
      {view === "skipped" ? (
        <div className={styles.actions}>
          <Button size="small" onClick={onDo}>
            {t("setup.do")}
          </Button>
        </div>
      ) : null}
      {view === "done" || view === "current" ? footer : null}
    </section>
  );
}
