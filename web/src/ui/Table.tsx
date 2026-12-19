import {
  useEffect,
  useId,
  useRef,
  useState,
  type HTMLAttributes,
  type ReactNode,
  type TableHTMLAttributes,
  type TdHTMLAttributes,
  type ThHTMLAttributes,
} from "react";

import { cx } from "./cx";
import styles from "./Table.module.css";

/** Props of the table. */
export interface TableProps extends TableHTMLAttributes<HTMLTableElement> {
  /** The caption names the table. A screen reader reads it first. */
  readonly caption: string;
  /** Shows the caption above the table. Without it only a screen reader gets it. */
  readonly showCaption?: boolean;
  readonly children: ReactNode;
}

/**
 * A dense table for data. It scrolls sideways inside its own box when it is
 * wider than the page, so the page itself never scrolls sideways.
 *
 * While the box scrolls, it takes the focus and has the name of the table,
 * so the arrow keys can scroll it in every browser. A box that does not
 * scroll is no stop for the Tab key.
 */
export function Table({ caption, showCaption = false, className, children, ...rest }: TableProps) {
  const captionId = useId();
  const box = useRef<HTMLDivElement>(null);
  const [scrolls, setScrolls] = useState(false);

  useEffect(() => {
    const element = box.current;
    if (!element || typeof ResizeObserver !== "function") {
      return;
    }
    // The widths are whole pixels. One pixel of rounding is not a scroll.
    const observer = new ResizeObserver(() => {
      setScrolls(element.scrollWidth > element.clientWidth + 1);
    });
    // The box changes with the window, the table with its content.
    observer.observe(element);
    if (element.firstElementChild) {
      observer.observe(element.firstElementChild);
    }
    return () => observer.disconnect();
  }, []);

  return (
    <div
      ref={box}
      className={cx(styles.scroll, className)}
      {...(scrolls ? { tabIndex: 0, role: "group", "aria-labelledby": captionId } : {})}
    >
      <table {...rest} className={styles.table}>
        <caption id={captionId} className={showCaption ? styles.caption : "visually-hidden"}>
          {caption}
        </caption>
        {children}
      </table>
    </div>
  );
}

/** The head of a table. */
export function THead(props: HTMLAttributes<HTMLTableSectionElement>) {
  return <thead {...props} />;
}

/** The body of a table. */
export function TBody(props: HTMLAttributes<HTMLTableSectionElement>) {
  return <tbody {...props} />;
}

/** Props of a table row. */
export interface TRProps extends HTMLAttributes<HTMLTableRowElement> {
  /**
   * Marks the row that the page shows in detail, such as the model in a side
   * panel. A screen reader calls it the current one. A table that only shows
   * data has no selected row: that state belongs to a grid.
   */
  readonly current?: boolean;
}

/** A row of a table. */
export function TR({ current = false, className, ...rest }: TRProps) {
  return (
    <tr
      {...rest}
      className={cx(styles.row, className)}
      aria-current={current ? "true" : undefined}
    />
  );
}

/** Props of a header cell. */
export interface THProps extends ThHTMLAttributes<HTMLTableCellElement> {
  /** Aligns the header with a column of numbers. */
  readonly numeric?: boolean;
}

/**
 * A header cell. It names a column. A header at the start of a row takes
 * `scope="row"`.
 */
export function TH({ numeric = false, scope = "col", className, ...rest }: THProps) {
  return <th {...rest} scope={scope} className={cx(numeric && styles.numeric, className)} />;
}

/** Props of a data cell. */
export interface TDProps extends TdHTMLAttributes<HTMLTableCellElement> {
  /** A number: the data face, tabular figures, aligned to the right. */
  readonly numeric?: boolean;
  /** An ID, a path or a command: the data face, aligned to the left. */
  readonly mono?: boolean;
}

/** A data cell. */
export function TD({ numeric = false, mono = false, className, ...rest }: TDProps) {
  return (
    <td
      {...rest}
      className={cx(numeric && styles.numeric, (numeric || mono) && styles.mono, className)}
    />
  );
}
