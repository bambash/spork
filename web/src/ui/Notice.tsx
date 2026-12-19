import type { ReactNode } from "react";

import { useT, type StringKey } from "../strings";
import { IconButton } from "./Button";
import { cx } from "./cx";
import { IconCaution, IconClose, IconFailure, IconInfo, IconSuccess, type Icon } from "./icons";
import styles from "./Notice.module.css";

/** The kind of a notice. */
export type NoticeKind = "success" | "caution" | "failure" | "info";

const kinds: Readonly<Record<NoticeKind, { icon: Icon; name: StringKey }>> = {
  success: { icon: IconSuccess, name: "notice.success" },
  caution: { icon: IconCaution, name: "notice.caution" },
  failure: { icon: IconFailure, name: "notice.failure" },
  info: { icon: IconInfo, name: "notice.info" },
};

/** Props of the notice. */
export interface NoticeProps {
  readonly kind: NoticeKind;
  /** The literal fact, in a few words. */
  readonly title: string;
  /** What happened, why, and what to do next. */
  readonly children?: ReactNode;
  /** Buttons or links for the next step. */
  readonly actions?: ReactNode;
  /** Shows a button that removes the notice. */
  readonly onDismiss?: () => void;
  /**
   * Set this when the notice appears because of something that just
   * happened. A failure or a caution then is an alert: a screen reader reads
   * it at once. A success or an information is a status. Some screen readers
   * do not read a status that arrives together with its text, so a page must
   * not depend on it for something the user has to know.
   */
  readonly live?: boolean;
  readonly className?: string | undefined;
}

/**
 * A message in the flow of the page. The icon has its own outline for each
 * kind and a name for a screen reader, so the kind never depends on colour.
 */
export function Notice({
  kind,
  title,
  children,
  actions,
  onDismiss,
  live = false,
  className,
}: NoticeProps) {
  const t = useT();
  const { icon: KindIcon, name } = kinds[kind];
  const urgent = kind === "failure" || kind === "caution";
  return (
    <div
      className={cx(styles.notice, styles[kind], className)}
      role={live ? (urgent ? "alert" : "status") : undefined}
    >
      <KindIcon className={styles.icon} label={t(name)} />
      <div className={styles.text}>
        <p className={styles.title}>{title}</p>
        {children ? <div className={styles.body}>{children}</div> : null}
        {actions ? <div className={styles.actions}>{actions}</div> : null}
      </div>
      {onDismiss ? (
        <IconButton
          label={t("action.dismiss")}
          variant="quiet"
          size="small"
          className={styles.dismiss}
          onClick={onDismiss}
        >
          <IconClose size={16} />
        </IconButton>
      ) : null}
    </div>
  );
}
