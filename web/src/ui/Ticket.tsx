import { useId, type ReactNode } from "react";

import { useT } from "../strings";
import { CutText } from "./CutText";
import { cx } from "./cx";
import { formatPercent, sizeText, wholePercent } from "./format";
import { Spinner } from "./Spinner";
import styles from "./Ticket.module.css";

/** Props of the ticket. */
export interface TicketProps {
  /** The number of the order, as text. It is set in the data face. */
  readonly number: string;
  /** What was ordered: the name of the model, or of the request. */
  readonly title: string;
  /** A short status. Use a Status label: a word with its icon. */
  readonly status: ReactNode;
  /** A time or an age, at the end of the number row. */
  readonly time?: string;
  /** One line under the title: the engine and the format, for example. */
  readonly detail?: ReactNode;
  /**
   * The memory that the order holds, in bytes. The ticket shows it in MB or
   * GB at the end of the status row. A count that is missing or cannot be
   * right shows nothing.
   */
  readonly bytes?: number | null;
  /**
   * One figure at the end of the status row that is not a size: a speed, for
   * example. A size goes in `bytes`, and wins when both are given.
   */
  readonly figure?: ReactNode;
  /**
   * The progress of a load. A number from 0 to 1 shows a thin bar and the
   * percentage. Null means that the engine reports no value: the ticket then
   * shows that the load runs, and no number. Leave it out for an order that
   * does not load.
   */
  readonly progress?: number | null;
  /**
   * The level of the heading in the full form. The default is 3, for a
   * ticket inside a section of a page.
   */
  readonly level?: 2 | 3 | 4 | 5 | 6;
  /** The one-row form that hangs on the pass. */
  readonly compact?: boolean;
  /** Controls under the status row. */
  readonly children?: ReactNode;
  readonly className?: string | undefined;
}

interface TicketProgressProps {
  readonly value: number | null;
  readonly compact?: boolean;
}

// The bar of a load. It has the name "Loading" for a screen reader. Without
// a value it has no fill and no number, so it makes no claim.
function TicketProgress({ value, compact = false }: TicketProgressProps) {
  const t = useT();
  // A value that cannot be right counts as no value.
  const known = value !== null && Number.isFinite(value) && value >= 0;
  const text = known ? formatPercent(value) : null;
  return (
    <div className={styles.progress}>
      <div
        role="progressbar"
        aria-label={t("ticket.progress")}
        {...(known
          ? {
              "aria-valuemin": 0,
              "aria-valuemax": 100,
              "aria-valuenow": wholePercent(value),
              "aria-valuetext": formatPercent(value),
            }
          : {})}
        className={cx(styles.track, !known && styles.unknown)}
      >
        {known ? (
          <div className={styles.fill} style={{ width: `${Math.min(100, value * 100)}%` }} />
        ) : null}
      </div>
      {/* The bar says the same to a screen reader. */}
      {text !== null ? (
        <span className={styles.percent} aria-hidden="true">
          {text}
        </span>
      ) : compact ? null : (
        <span className={styles.percent}>
          <Spinner size={14} />
        </span>
      )}
    </div>
  );
}

/**
 * A real order: a loaded model or a request (docs/brand.md 3.3). The top edge
 * is perforated, the number is monospaced, the status is short. Do not use
 * the shape for anything that is not an order.
 */
export function Ticket({
  number,
  title,
  status,
  time,
  detail,
  bytes,
  figure,
  progress,
  level = 3,
  compact = false,
  children,
  className,
}: TicketProps) {
  const t = useT();
  const titleId = useId();
  const label = t("ticket.number", { number });
  if (compact) {
    // The pass is in the masthead, before the title of the page. A heading
    // there would come before the first heading of the page, so the name is
    // a plain line that names the ticket.
    return (
      <article
        className={cx(styles.ticket, styles.compact, className)}
        aria-labelledby={titleId}
      >
        <span className={styles.number}>{label}</span>
        <CutText id={titleId} className={styles.title} text={title} />
        <span className={styles.state}>{status}</span>
        {progress !== undefined ? <TicketProgress value={progress} compact /> : null}
      </article>
    );
  }
  const Heading = `h${level}` as const;
  const shown = sizeText(t, bytes) ?? figure;
  return (
    <article className={cx(styles.ticket, className)}>
      <div className={styles.head}>
        <span className={styles.number}>{label}</span>
        {time ? <span className={styles.time}>{time}</span> : null}
      </div>
      <div className={styles.body}>
        <Heading className={styles.title}>{title}</Heading>
        {detail ? <p className={styles.detail}>{detail}</p> : null}
      </div>
      <div className={styles.foot}>
        <span className={styles.state}>{status}</span>
        {shown ? <span className={styles.figure}>{shown}</span> : null}
      </div>
      {progress !== undefined ? <TicketProgress value={progress} /> : null}
      {children ? <div className={styles.actions}>{children}</div> : null}
    </article>
  );
}
