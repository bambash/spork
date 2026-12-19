import { Component, type ReactNode } from "react";

import { useT } from "../strings";
import { Button } from "../ui/Button";
import { Notice } from "../ui/Notice";
import styles from "./PageBoundary.module.css";

/** Props of the page boundary. */
export interface PageBoundaryProps {
  /** The content of one page. */
  readonly children: ReactNode;
}

interface PageBoundaryState {
  readonly error: Error | null;
}

/**
 * Keeps the shell when a page fails. A page can throw while it renders, and
 * the code of a page that loads on demand can fail to arrive. React would
 * then remove the whole workbench. With the boundary, the masthead and the
 * navigation stay, and the page area says what failed.
 *
 * It is a class: React lets only a class catch such an error. Each route has
 * its own boundary, so another page starts clean.
 */
export class PageBoundary extends Component<PageBoundaryProps, PageBoundaryState> {
  override state: PageBoundaryState = { error: null };

  static getDerivedStateFromError(error: unknown): PageBoundaryState {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }

  override render(): ReactNode {
    const { error } = this.state;
    return error ? <PageFailure error={error} /> : this.props.children;
  }
}

// The message of the error is data, not copy: it is shown as it is, in the
// data face, so the user can quote it.
function PageFailure({ error }: { readonly error: Error }) {
  const t = useT();
  return (
    <Notice
      kind="failure"
      live
      title={t("pagefail.title")}
      actions={<Button onClick={() => window.location.reload()}>{t("action.reload")}</Button>}
    >
      <p>{t("pagefail.body")}</p>
      {error.message ? (
        <p>
          {t("pagefail.detail")} <span className={styles.detail}>{error.message}</span>
        </p>
      ) : null}
    </Notice>
  );
}
