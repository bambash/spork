// The frames the gallery shows its pieces in. The gallery is a reference for
// contributors, not a page of the product: its captions and its sample data
// are written here, in plain words, and are not part of the string table.

import type { ReactNode } from "react";

import { cx } from "../../ui/cx";
import styles from "./Gallery.module.css";

/**
 * A state that the gallery forces on the controls inside a frame. The style
 * sheet of each component answers to the `data-demo` attribute of an
 * ancestor, so a state shows without a pointer or a keyboard.
 */
export type Demo = "hover" | "focus" | "active";

/** Props of a group. */
export interface GroupProps {
  /** The name of the group. Leave it out when the section has one group. */
  readonly title?: string;
  /** When to use the component, in a sentence or two. */
  readonly note?: ReactNode;
  readonly children: ReactNode;
}

/** One component or one family of tokens, under a small heading. */
export function Group({ title, note, children }: GroupProps) {
  return (
    <div className={styles.group}>
      {title ? <h3 className={styles.groupTitle}>{title}</h3> : null}
      {note ? <p className={styles.note}>{note}</p> : null}
      {children}
    </div>
  );
}

/** A row of specimens that wraps. */
export function Specimens({ children }: { readonly children: ReactNode }) {
  return <div className={styles.specimens}>{children}</div>;
}

/** Props of a specimen. */
export interface SpecimenProps {
  /** The name of the variant or the state. */
  readonly label: string;
  readonly demo?: Demo;
  /** Gives the specimen the full width. */
  readonly wide?: boolean;
  /** Gives the specimen the width of a form field. */
  readonly field?: boolean;
  readonly children: ReactNode;
}

/** One piece in one state, with its name above it. */
export function Specimen({ label, demo, wide = false, field = false, children }: SpecimenProps) {
  return (
    <figure className={cx(styles.specimen, wide && styles.wide, field && styles.field)}>
      <figcaption className={styles.caption}>{label}</figcaption>
      <div className={styles.stage} data-demo={demo}>
        {children}
      </div>
    </figure>
  );
}

/** One column of a state matrix. */
export interface MatrixColumn {
  readonly id: string;
  readonly label: string;
  readonly demo?: Demo;
}

/** One row of a state matrix. */
export interface MatrixRow {
  readonly label: string;
  /** Returns the control for the column with this id. */
  readonly render: (column: string) => ReactNode;
}

/** Props of the state matrix. */
export interface MatrixProps {
  readonly caption: string;
  readonly columns: readonly MatrixColumn[];
  readonly rows: readonly MatrixRow[];
}

/** Variants down the side, states across the top. */
export function Matrix({ caption, columns, rows }: MatrixProps) {
  return (
    <div className={styles.matrixScroll}>
      <table className={styles.matrix}>
        <caption className="visually-hidden">{caption}</caption>
        <thead>
          <tr>
            <td />
            {columns.map((column) => (
              <th key={column.id} scope="col">
                {column.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.label}>
              <th scope="row">{row.label}</th>
              {columns.map((column) => (
                <td key={column.id} data-demo={column.demo}>
                  {row.render(column.id)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** The states most controls have. */
export const controlStates: readonly MatrixColumn[] = [
  { id: "rest", label: "Rest" },
  { id: "hover", label: "Hover", demo: "hover" },
  { id: "focus", label: "Focus", demo: "focus" },
  { id: "active", label: "Active", demo: "active" },
  { id: "disabled", label: "Disabled" },
];
