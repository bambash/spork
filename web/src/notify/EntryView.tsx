import { createElement } from "react";
import { Link } from "wouter";

import { NotifySeverityProblem, NotifySeverityWarning, type NotificationEntry } from "../api/types.gen";
import { useT, type StringKey } from "../strings";
import { Button } from "../ui/Button";
import { IconCaution, IconFailure, IconInfo, type Icon } from "../ui/icons";
import { actionViewOf, targetPath, textOf } from "./kinds";
import styles from "./Notifications.module.css";

/** The icon and its name for a severity. The name keeps the meaning from depending on colour. */
function lookOf(severity: string): { readonly icon: Icon; readonly name: StringKey } {
  if (severity === NotifySeverityProblem) {
    return { icon: IconFailure, name: "notice.failure" };
  }
  if (severity === NotifySeverityWarning) {
    return { icon: IconCaution, name: "notice.caution" };
  }
  return { icon: IconInfo, name: "notice.info" };
}

/** Props of the content of a notification. */
export interface EntryViewProps {
  readonly entry: NotificationEntry;
  readonly place: "popup" | "list";
  /** The ID of the title, so the card can name itself by it. */
  readonly titleId: string;
  /** Called when a link of the card leads to another page. */
  readonly onNavigate: () => void;
  /** Called by an action that runs: true keeps a popup in sight. */
  readonly onHold: (held: boolean) => void;
  /** Opens the list. A card of an unknown kind offers it. */
  readonly onOpenList?: (() => void) | undefined;
}

/** The icon, the title, the text, the action and the link of one notification. */
export function EntryView({ entry, place, titleId, onNavigate, onHold, onOpenList }: EntryViewProps) {
  const t = useT();
  const text = textOf(t, entry);
  const { icon: SeverityIcon, name } = lookOf(entry.severity);
  const actionView = actionViewOf(entry);
  const path = targetPath(entry);
  return (
    <div className={styles.entry}>
      <SeverityIcon className={styles.icon} label={t(name)} />
      <div className={styles.text}>
        <p id={titleId} className={styles.title}>
          {text.title}
        </p>
        <p className={styles.body}>{text.body}</p>
        {actionView || path || (!text.known && onOpenList) ? (
          <div className={styles.actions}>
            {actionView ? createElement(actionView, { entry, place, onHold }) : null}
            {path ? (
              <Link href={path} className={styles.view} onClick={onNavigate}>
                {t("notify.view")}
              </Link>
            ) : null}
            {!text.known && onOpenList ? (
              <Button size="small" variant="quiet" onClick={onOpenList}>
                {t("notify.openList")}
              </Button>
            ) : null}
          </div>
        ) : null}
      </div>
    </div>
  );
}
