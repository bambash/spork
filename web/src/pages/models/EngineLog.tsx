import { useId, type ReactNode } from "react";

import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import styles from "./EngineLog.module.css";

/** Props of the engine log. */
export interface EngineLogProps {
  readonly lines: readonly string[];
  readonly reading: boolean;
  readonly failed: boolean;
  /** Reads the log again. The log of a ready instance sends no event, so the button does it. */
  readonly onReload?: () => void;
  /** The indexes of the lines that are expected at the start of the engine. They are dimmed. */
  readonly harmless?: readonly number[];
}

/** The last lines of the engine log, or what the page knows about them. */
export function EngineLog({ lines, reading, failed, onReload, harmless = [] }: EngineLogProps) {
  const t = useT();
  const noteId = useId();
  let body: ReactNode;
  if (reading) {
    body = <p className={styles.quiet}>{t("serve.log.reading")}</p>;
  } else if (failed) {
    body = <p className={styles.quiet}>{t("serve.log.failed")}</p>;
  } else if (lines.length === 0) {
    body = <p className={styles.quiet}>{t("serve.log.empty")}</p>;
  } else {
    // Only an index that names a line of this log dims a line.
    const quiet = new Set(harmless.filter((index) => index >= 0 && index < lines.length));
    body = (
      <>
        <pre
          className={styles.log}
          tabIndex={0}
          aria-label={t("serve.log.title")}
          aria-describedby={quiet.size > 0 ? noteId : undefined}
        >
          {lines.map((line, index) => (
            <span key={index} className={quiet.has(index) ? styles.dimmed : undefined}>
              {index > 0 ? "\n" : ""}
              {line}
            </span>
          ))}
        </pre>
        {quiet.size > 0 ? (
          <p id={noteId} className={styles.quiet}>
            {t("serve.failed.harmless")}
          </p>
        ) : null}
        {onReload ? (
          <Button size="small" variant="quiet" onClick={() => void onReload()}>
            {t("action.reloadLog")}
          </Button>
        ) : null}
      </>
    );
  }
  return (
    <>
      <h3 className={styles.logTitle}>{t("serve.log.title")}</h3>
      {body}
    </>
  );
}
