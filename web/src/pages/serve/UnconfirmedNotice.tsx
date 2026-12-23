// The notice of an instance whose unload Spork cannot confirm. It says what
// happened and the one thing to do: Unload again. The cause and the processes
// are behind a closed disclosure, one step away.

import { useState } from "react";

import type { Instance } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { IconUnload } from "../../ui/icons";
import { Notice } from "../../ui/Notice";
import styles from "../models/Models.module.css";

/** Props of the notice of a stuck unload. */
export interface UnconfirmedNoticeProps {
  /** The instance whose stop is not confirmed. Its field stop_unconfirmed is set. */
  readonly instance: Instance;
  /** True while the request of this notice's button is on its way. */
  readonly pending: boolean;
  /** Runs the stop of the instance again. The page sends the DELETE. */
  readonly onRetry: (instance: Instance) => void;
}

/**
 * The notice of a stuck unload. It is a named group with one status line. The
 * group is not live, so a screen reader does not read the whole notice again
 * when a line in it changes. The status line speaks at each try.
 */
export function UnconfirmedNotice({ instance, pending, onRetry }: UnconfirmedNoticeProps) {
  const t = useT();
  const stop = instance.stop_unconfirmed;
  const retrying = stop?.retrying === true;
  const busy = pending || retrying;
  // A try that fails at once can end before a read of the fleet shows it, so the request of this notice counts as a try too.
  // The change of a try is read during the render, not in an effect: a try that
  // ends without a stop shows its result once and opens the steps.
  const [seen, setSeen] = useState(busy);
  const [again, setAgain] = useState(false);
  const [steps, setSteps] = useState(false);
  if (seen !== busy) {
    setSeen(busy);
    if (busy) {
      setAgain(false);
    } else {
      setAgain(true);
      setSteps(true);
    }
  }

  return (
    <div role="group" aria-label={t("serve.stopFailed.title")}>
      <Notice
        kind="caution"
        title={t("serve.stopFailed.title")}
        actions={
          <Button
            size="small"
            icon={<IconUnload />}
            busy={busy}
            aria-label={t("serve.unconfirmed.retryModel", { model: instance.model_name })}
            onClick={() => {
              if (!busy) {
                onRetry(instance);
              }
            }}
          >
            {t("serve.unconfirmed.retry")}
          </Button>
        }
      >
        <p>{t("serve.unconfirmed.body", { model: instance.model_name })}</p>
        {/* The one part that a screen reader reads when it changes. It is always in the page: a status that arrives with its text is often not read. */}
        <p role="status">{busy ? t("serve.unconfirmed.trying") : again ? t("serve.unconfirmed.again") : ""}</p>
        <Disclosure label={t("serve.unconfirmed.steps")} open={steps} onOpenChange={setSteps} headingLevel={3}>
          <p className={styles.wrapText}>{stop?.message ?? ""}</p>
          <p>{t("serve.unconfirmed.safe")}</p>
        </Disclosure>
      </Notice>
    </div>
  );
}
