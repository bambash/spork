import type { ReactNode } from "react";

import { cx } from "./cx";
import styles from "./LeaderList.module.css";

/** One line of a leader list. */
export interface LeaderItem {
  readonly label: string;
  /** The value. Give a number its unit. Null shows a dash: not known yet. */
  readonly value: ReactNode | null;
}

/** Props of the leader list. */
export interface LeaderListProps {
  readonly items: readonly LeaderItem[];
  /** Text a screen reader gets for a value that is not known yet. */
  readonly unknownText: string;
  readonly className?: string | undefined;
}

/**
 * Facts as the lines of a menu: the name, a row of dots, the value. The dots
 * lead the eye across the gap, so the list stays easy to read when it is
 * wide. It is a description list for a screen reader.
 */
export function LeaderList({ items, unknownText, className }: LeaderListProps) {
  return (
    <dl className={cx(styles.list, className)}>
      {items.map((item, index) => (
        // Two lines may share a label, so the place is part of the key.
        <div key={`${index}:${item.label}`} className={styles.row}>
          <dt className={styles.label}>{item.label}</dt>
          <dd className={styles.value}>
            {item.value ?? (
              <>
                <span aria-hidden="true">—</span>
                <span className="visually-hidden">{unknownText}</span>
              </>
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}
