import { useId, type ReactNode } from "react";

import { useT } from "../strings";
import { cx } from "./cx";
import { formatDate } from "./format";
import styles from "./GradeCard.module.css";

/** A grade of the Doctor: a summary of the findings (docs/design.md 3.3). */
export type Grade = "A" | "B" | "C";

/** Props of the grade card. */
export interface GradeCardProps {
  /** The grade. Null means that the Doctor has not run yet. */
  readonly grade: Grade | null;
  /** The day of the run. */
  readonly date?: Date;
  /**
   * The level of the card's heading. The default is 3, for a card inside a
   * section. A card that stands in for a section of a page takes 2.
   */
  readonly level?: 2 | 3;
  /** A line or a link under the card's text: the way to the findings. */
  readonly children?: ReactNode;
  readonly className?: string | undefined;
}

/**
 * The result of the Doctor as a framed card with a large serif letter and the
 * date, like the inspection notice in a restaurant window (docs/brand.md
 * 3.3). The grade is a prompt to look, not a score: the letter is ink, never
 * a status colour.
 */
export function GradeCard({ grade, date, level = 3, children, className }: GradeCardProps) {
  const t = useT();
  const titleId = useId();
  const Heading = level === 2 ? "h2" : "h3";
  const day = date ? formatDate(date) : null;
  return (
    <div role="group" className={cx(styles.card, className)} aria-labelledby={titleId}>
      <div className={styles.frame}>
        <Heading id={titleId} className={styles.title}>
          {t("grade.title")}
        </Heading>
        {grade ? (
          <p className={styles.letter}>
            <span aria-hidden="true">{grade}</span>
            <span className="visually-hidden">{t("grade.letter", { grade })}</span>
          </p>
        ) : (
          <p className={cx(styles.letter, styles.none)} aria-hidden="true">
            –
          </p>
        )}
        <p className={styles.date}>
          {grade && day ? t("grade.date", { date: day }) : null}
          {grade ? null : t("grade.none")}
        </p>
        {children ? <div className={styles.more}>{children}</div> : null}
      </div>
    </div>
  );
}
