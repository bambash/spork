import type { ReactNode } from "react";

import { cx } from "./cx";
import styles from "./EmptyState.module.css";

/** Props of the empty state. */
export interface EmptyStateProps {
  /** The fact, in a few words: "Nothing is loaded". */
  readonly title: string;
  /**
   * Sets the title in the serif italic. Use it for a flavoured title, which
   * has a literal twin in the string table.
   */
  readonly voice?: boolean;
  /** What will appear here, or what to do next. Always literal. */
  readonly children?: ReactNode;
  /** One control or link for the next step. */
  readonly action?: ReactNode;
  readonly className?: string | undefined;
}

/**
 * What a section shows before it has anything to show. It says the fact, then
 * what belongs here, then the next step. It invents no data.
 */
export function EmptyState({ title, voice = false, children, action, className }: EmptyStateProps) {
  return (
    <div className={cx(styles.empty, className)}>
      <p className={voice ? styles.voice : styles.title}>{title}</p>
      {children ? <div className={styles.body}>{children}</div> : null}
      {action ? <div className={styles.action}>{action}</div> : null}
    </div>
  );
}
