import { useId, type ReactNode } from "react";

import { cx } from "./cx";
import styles from "./Section.module.css";

/** Props of the section. */
export interface SectionProps {
  readonly title: string;
  /** An id for the section, so a link can point to it. */
  readonly id?: string;
  /** A count, a status or a link at the end of the heading row. */
  readonly aside?: ReactNode;
  readonly children: ReactNode;
  readonly className?: string | undefined;
}

/**
 * One part of a page: a rule, a heading, and the content. Pages are built
 * from sections, not from cards, so a page reads like a printed sheet.
 */
export function Section({ title, id, aside, children, className }: SectionProps) {
  const headingId = useId();
  return (
    <section id={id} className={cx(styles.section, className)} aria-labelledby={headingId}>
      <div className={styles.head}>
        <h2 id={headingId} className={styles.title}>
          {title}
        </h2>
        {aside ? <div className={styles.aside}>{aside}</div> : null}
      </div>
      {children}
    </section>
  );
}
