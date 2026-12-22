import { useRef } from "react";

import { useT } from "../../strings";
import { IconButton } from "../../ui/Button";
import { IconCheck, IconCopy } from "../../ui/icons";
import { useCopy } from "../../ui/useCopy";
import { useModelFacts } from "./fleet";
import styles from "./RequestName.module.css";

/** Props of the line that shows the name to use in requests. */
export interface RequestNameProps {
  /** The ID of the model. */
  readonly model: string;
  /** The name to show while the model list has none, or null. */
  readonly fallback: string | null;
}

/**
 * The name that a request sends for a model, with a button that copies it.
 * The name is the one that the daemon gives, else the fallback. With neither,
 * the line shows nothing.
 */
export function RequestName({ model, fallback }: RequestNameProps) {
  const t = useT();
  const facts = useModelFacts(model);
  const name = facts.data?.request_name ?? fallback;
  const target = useRef<HTMLElement>(null);
  const { state, copy } = useCopy(name ?? "", target);
  if (name === null || name === "") {
    return null;
  }
  return (
    <div className={styles.line}>
      <span className={styles.label}>{t("serve.requestName.label")}</span>
      <div className={styles.value}>
        <code ref={target} className={styles.name}>
          {name}
        </code>
        <IconButton
          label={t(state === "copied" ? "command.copied" : "action.copy")}
          variant="quiet"
          size="small"
          onClick={copy}
        >
          {state === "copied" ? <IconCheck size={16} /> : <IconCopy size={16} />}
        </IconButton>
      </div>
      <p className={state === "byHand" ? styles.byHand : "visually-hidden"} role="status">
        {state === "byHand" ? t("command.copyByHand") : state === "copied" ? t("command.copied") : null}
      </p>
    </div>
  );
}
