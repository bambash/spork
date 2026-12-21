import type { ReactNode } from "react";

import {
  AdviceActionDoctor,
  AdviceActionEngines,
  AdviceActionLaunchSettings,
  AdviceActionLoadAgain,
  AdviceActionModels,
  AdviceActionReport,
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
  /** The engine log, for the closed Details. */
  readonly log: ReactNode;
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
export function FailureAdvice({ instance, live, primary = true, onOpenSettings, onLoadAgain, log }: FailureAdviceProps) {
  const t = useT();
  const advice = adviceOf(instance);
  const failure = instance.failure;
  const title = t(instance.ready_at === null ? "serve.failed.load" : "serve.failed.exited");
  const variant = primary ? "primary" : "plain";

  let action: ReactNode = null;
  if (advice === null) {
    if (onLoadAgain) {
      action = (
        <Button variant={variant} onClick={onLoadAgain}>
          {t("action.loadAgain")}
        </Button>
      );
    }
  } else {
    switch (advice.action) {
      case AdviceActionLaunchSettings:
        action = onOpenSettings ? (
          <Button variant={variant} onClick={onOpenSettings}>
            {t("action.openLaunchSettings")}
          </Button>
        ) : null;
        break;
      case AdviceActionLoadAgain:
        action = onLoadAgain ? (
          <Button variant={variant} onClick={onLoadAgain}>
            {t("action.loadAgain")}
          </Button>
        ) : null;
        break;
      case AdviceActionReport: {
        const href = actionHref(advice.action, advice.report_url);
        action = href === null ? null : <Link href={href} external>{t("action.reportProblem")}</Link>;
        break;
      }
      case AdviceActionEngines:
        action = <Link href="/engines">{t("action.openEngines")}</Link>;
        break;
      case AdviceActionDoctor:
        action = <Link href="/doctor">{t("action.openDoctor")}</Link>;
        break;
      case AdviceActionModels:
        action = <Link href="/models">{t("action.openModels")}</Link>;
        break;
      default:
        // An unknown action shows no action. The page does not guess at it.
        action = null;
    }
  }

  const cause = advice?.cause ?? t("serve.failed.fallbackCause");
  const step = advice?.next_step ?? t("serve.failed.fallbackStep");
  const codeText = t("serve.failed.codes", { code: "\uE000", class: "\uE001" });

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
