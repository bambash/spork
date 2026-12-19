import { useId, type ReactNode } from "react";

import styles from "./Card.module.css";
import { cx } from "./cx";

/** Props of the card. */
export interface CardProps {
  /** A heading. With it the card is a group that the heading names. */
  readonly title?: string;
  /** Controls or a status at the end of the heading row. */
  readonly aside?: ReactNode;
  readonly children: ReactNode;
  readonly className?: string | undefined;
}

/**
 * A surface with an edge, for one thing that stands apart from the page. Do
 * not put a card inside a card: use a rule or space inside it.
 *
 * A card with a title is a group, not a landmark. A page may hold many cards,
 * and landmarks are for the few parts of a page.
 */
export function Card({ title, aside, children, className }: CardProps) {
  const headingId = useId();
  if (!title) {
    return <div className={cx(styles.card, className)}>{children}</div>;
  }
  return (
    <div role="group" className={cx(styles.card, className)} aria-labelledby={headingId}>
      <div className={styles.header}>
        <h3 id={headingId} className={styles.title}>
          {title}
        </h3>
        {aside ? <div className={styles.aside}>{aside}</div> : null}
      </div>
      {children}
    </div>
  );
}
