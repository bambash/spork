import { createContext, useContext, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

import styles from "./Page.module.css";

/** The id of the page title. The app moves the focus there after a navigation. */
export const PAGE_TITLE_ID = "page-title";

// The element in the page header that holds the page's own controls.
const ActionsContext = createContext<HTMLElement | null>(null);

/** Props of the page. */
export interface PageProps {
  /** The literal title. */
  readonly title: string;
  /** The line beside the title. It may be flavoured. */
  readonly strapline: string;
  readonly children: ReactNode;
}

/**
 * One page: the header with the title and the strapline, then the content.
 * The shell builds the header from the route registry, so every page has the
 * same one. A page adds its own controls to the header with PageActions.
 */
export function Page({ title, strapline, children }: PageProps) {
  const [actions, setActions] = useState<HTMLElement | null>(null);
  return (
    <ActionsContext.Provider value={actions}>
      <div className={styles.page}>
        <div className={styles.header}>
          <div className={styles.titles}>
            <h1 id={PAGE_TITLE_ID} tabIndex={-1} className={styles.title}>
              {title}
            </h1>
            <p className={styles.strapline}>{strapline}</p>
          </div>
          <div ref={setActions} className={styles.actions} />
        </div>
        <div className={styles.body}>{children}</div>
      </div>
    </ActionsContext.Provider>
  );
}

/**
 * Puts the controls of a page into its header, at the end of the title row.
 * Render it anywhere inside the page.
 */
export function PageActions({ children }: { readonly children: ReactNode }) {
  const target = useContext(ActionsContext);
  return target ? createPortal(children, target) : null;
}
