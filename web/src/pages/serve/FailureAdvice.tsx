import type { ReactNode } from "react";

import {
  AdviceActionDoctor,
  AdviceActionEngines,
  AdviceActionLaunchSettings,
  AdviceActionLoadAgain,
  AdviceActionModels,
  AdviceActionReport,
  FailureRepliesRunning,
  type Instance,
} from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { actionHref, adviceOf } from "./advice";
import styles from "./FailureAdvice.module.css";

/** Props of the failure notice. */
export interface FailureAdviceProps {
  /** The failed instance. */
  readonly instance: Instance;
  /** Announces the notice, because this page started the load. */
  readonly live: boolean;
  /** False when another control of the page is primary, so the action is plain. */
  readonly primary?: boolean | undefined;
  /** Opens the launch settings of the model. Without it, the action is not shown. */
  readonly onOpenSettings?: (() => void) | undefined;
  /** Loads the model again with its saved settings. Without it, the action is not shown. */
  readonly onLoadAgain?: (() => void) | undefined;
  /** A load of the page is pending: Load again shows busy and is off. */
  readonly loadPending?: boolean | undefined;
  /** The engine log, for the closed Details. */
  readonly log: ReactNode;
  /** True on the Models page. Its link to Models would lead to the page itself, so it is not shown. */
  readonly onModelsPage?: boolean | undefined;
}

/**
 * Splits a string at its code and class values, so that the values show in
 * code font. The template holds the markers, and the caller passes them in.
 */
function withCode(template: string, code: string, cls: string): ReactNode {
  const parts = template.split(/(\uE000|\uE001)/);
  return parts.map((part, index) => {
    if (part === "\uE000") {
      return <code key={index}>{code}</code>;
    }
    if (part === "\uE001") {
      return <code key={index}>{cls}</code>;
    }
    return part;
  });
}

/**
 * The notice of a failed load: the cause, one next step and one action. The
 * raw detail sits in a closed Details disclosure.
 */
export function FailureAdvice({
  instance,
  live,
  primary = true,
  loadPending = false,
  onOpenSettings,
  onLoadAgain,
  log,
  onModelsPage = false,
}: FailureAdviceProps) {
  const t = useT();
  const advice = adviceOf(instance);
  const failure = instance.failure;
  const title = t(instance.ready_at === null ? "serve.failed.load" : "serve.failed.exited");
  const variant = primary ? "primary" : "plain";

  // The load again action shows busy and is off while a load of the page is pending.
  const loadAgain = onLoadAgain ? (
    <Button variant={variant} busy={loadPending} disabled={loadPending} onClick={onLoadAgain}>
      {t("action.loadAgain")}
    </Button>
  ) : null;
  const action: ReactNode = advice === null ? loadAgain : actionOf(advice.action);

  // The action of the advice. An unknown action shows none: the page does not guess at it.
  function actionOf(name: string): ReactNode {
    switch (name) {
      case AdviceActionLaunchSettings:
        return onOpenSettings ? (
          <Button variant={variant} onClick={onOpenSettings}>
            {t("action.openLaunchSettings")}
          </Button>
        ) : null;
      case AdviceActionLoadAgain:
        return loadAgain;
      case AdviceActionReport: {
        const href = actionHref(name, advice?.report_url);
        return href === null ? null : (
          <Link href={href} external>
            {t("action.reportProblem")}
          </Link>
        );
      }
      case AdviceActionEngines:
        return <Link href="/models/engines">{t("action.openEngines")}</Link>;
      case AdviceActionDoctor:
        return <Link href="/doctor">{t("action.openDoctor")}</Link>;
      case AdviceActionModels:
        return onModelsPage ? null : <Link href="/models">{t("action.openModels")}</Link>;
      default:
        return null;
    }
  }

  // An empty text on the wire reads as a missing one, so the notice has no empty paragraph.
  // A wait that ended with the replies still running is known: the daemon says so, and no engine log exists for it.
  const repliesRunning = advice === null && failure?.code === FailureRepliesRunning;
  const cause =
    advice !== null && advice.cause !== ""
      ? advice.cause
      : t(repliesRunning ? "serve.failed.repliesRunning" : "serve.failed.fallbackCause");
  const step =
    advice !== null && advice.next_step !== ""
      ? advice.next_step
      : t(repliesRunning ? "serve.failed.repliesRunningStep" : "serve.failed.fallbackStep");
  // An empty class is left out of the line, as an empty message is.
  const codeText = failure?.class ? t("serve.failed.codes", { code: "\uE000", class: "\uE001" }) : t("serve.failed.codeOnly", { code: "\uE000" });

  return (
    <>
      <Notice kind="failure" live={live} title={title} actions={action}>
        <p className={styles.paragraph}>{cause}</p>
        <p className={styles.paragraph}>
          <strong>{t("serve.failed.nextStep")}</strong> {step}
        </p>
      </Notice>
      <Disclosure label={t("serve.failed.details")}>
        <div className={styles.details}>
          <p className={styles.paragraph}>{failure?.message ?? ""}</p>
          <p className={styles.paragraph}>
            {withCode(codeText, failure?.code ?? "", failure?.class ?? "")}
          </p>
          {log}
        </div>
      </Disclosure>
    </>
  );
}
