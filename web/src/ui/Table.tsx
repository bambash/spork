import {
  createContext,
  useContext,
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

/** Tells the rows and cells below whether the table stacks. */
const StackContext = createContext(false);

/** Props of the table. */
export interface TableProps extends TableHTMLAttributes<HTMLTableElement> {
  /** The caption names the table. A screen reader reads it first. */
  readonly caption: string;
  /** Shows the caption above the table. Without it only a screen reader gets it. */
  readonly showCaption?: boolean;
  /**
   * Stacks the rows under a container width of 36rem: each cell is a block
   * with its column name above it. Use it for a table of items with actions.
   * A table of figures does not stack, and it scrolls in its own box.
   */
  readonly stack?: boolean;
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
export function Table({
  caption,
  showCaption = false,
  stack = false,
  className,
  children,
  ...rest
}: TableProps) {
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
      className={cx(styles.scroll, stack && styles.stack, className)}
      {...(scrolls ? { tabIndex: 0, role: "group", "aria-labelledby": captionId } : {})}
    >
      {/* A stacked table is a block in some browsers, which drops the roles
          of a table. The roles are set below, on the table and its rows and
          cells, only when it stacks. */}
      <table {...rest} role={stack ? "table" : undefined} className={styles.table}>
        <caption id={captionId} className={showCaption ? styles.caption : "visually-hidden"}>
          {caption}
        </caption>
        <StackContext.Provider value={stack}>{children}</StackContext.Provider>
      </table>
    </div>
  );
}

/** The head of a table. */
export function THead(props: HTMLAttributes<HTMLTableSectionElement>) {
  const stacked = useContext(StackContext);
  return <thead role={stacked ? "rowgroup" : undefined} {...props} />;
}

/** The body of a table. */
export function TBody(props: HTMLAttributes<HTMLTableSectionElement>) {
  const stacked = useContext(StackContext);
  return <tbody role={stacked ? "rowgroup" : undefined} {...props} />;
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
  const stacked = useContext(StackContext);
  return (
    <tr
      {...rest}
      role={stacked ? "row" : undefined}
      className={cx(styles.row, className)}
      aria-current={current ? "true" : undefined}
    />
  );
}

/** Props of a header cell. */
export interface THProps extends ThHTMLAttributes<HTMLTableCellElement> {
  /** Aligns the header with a column of numbers. */
  readonly numeric?: boolean;
  /** The column name, shown above the value of a stacked table only. */
  readonly label?: string;
}

/**
 * A header cell. It names a column. A header at the start of a row takes
 * `scope="row"`.
 */
export function TH({
  numeric = false,
  scope = "col",
  label,
  className,
  children,
  ...rest
}: THProps) {
  const stacked = useContext(StackContext);
  return (
    <th
      {...rest}
      scope={scope}
      role={stacked ? (scope === "row" ? "rowheader" : "columnheader") : undefined}
      className={cx(numeric && styles.numeric, className)}
    >
      {label === undefined ? null : (
        <span className={styles.label} aria-hidden="true">
          {label}
        </span>
      )}
      {children}
    </th>
  );
}

/** Props of a data cell. */
export interface TDProps extends TdHTMLAttributes<HTMLTableCellElement> {
  /** A number: the data face, tabular figures, aligned to the right. */
  readonly numeric?: boolean;
  /** An ID, a path or a command: the data face, aligned to the left. */
  readonly mono?: boolean;
  /**
   * The column name. A stacked table shows it above the value. A screen
   * reader already has it from the column head, so the label is hidden from it.
   */
  readonly label?: string;
}

/** Tells whether a value has anything to show. An empty value has no label. */
function hasContent(node: ReactNode): boolean {
  if (node === null || node === undefined || typeof node === "boolean") {
    return false;
  }
  if (typeof node === "string") {
    return node.trim() !== "";
  }
  if (Array.isArray(node)) {
    return node.some(hasContent);
  }
  return true;
}

/** A data cell. */
export function TD({ numeric = false, mono = false, label, className, children, ...rest }: TDProps) {
  const stacked = useContext(StackContext);
  return (
    <td
      {...rest}
      role={stacked ? "cell" : undefined}
      className={cx(numeric && styles.numeric, (numeric || mono) && styles.mono, className)}
    >
      {label === undefined || !hasContent(children) ? null : (
        <span className={styles.label} aria-hidden="true">
          {label}
        </span>
      )}
      {children}
    </td>
  );
}
