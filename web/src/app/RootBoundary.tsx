import { Component, type ReactNode } from "react";

import { translate } from "../strings";
import styles from "./RootBoundary.module.css";

/** Props of the root boundary. */
export interface RootBoundaryProps {
  /** The whole workbench. */
  readonly children: ReactNode;
}

interface RootBoundaryState {
  readonly error: Error | null;
}

/**
 * Keeps the window from going blank when the workbench itself fails: the
 * shell, the rail, the pass or the preferences. A page that fails has its
 * own boundary inside the shell (shell/PageBoundary.tsx). This one is the
 * last.
 *
 * The page it shows stands alone. It reads the string table directly and
 * always speaks plainly, because the preferences may be what failed. It is
 * built from plain elements with its own style sheet, because any shared
 * component may be what failed.
 *
 * It is a class: React lets only a class catch such an error.
 */
export class RootBoundary extends Component<RootBoundaryProps, RootBoundaryState> {
  override state: RootBoundaryState = { error: null };

  static getDerivedStateFromError(error: unknown): RootBoundaryState {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }

  override componentDidCatch(): void {
    // The browser tab would else keep the name of a page that is gone.
    document.title = translate("appfail.title", true);
  }

  override render(): ReactNode {
    const { error } = this.state;
    if (!error) {
      return this.props.children;
    }
    return (
      <main className={styles.page}>
        <div role="alert" className={styles.message}>
          <h1 className={styles.title}>{translate("appfail.title", true)}</h1>
          <p>{translate("appfail.body", true)}</p>
          {/* The message of the error is data, not copy: it shows as it is,
              in the data face, so the user can quote it. */}
          {error.message ? (
            <p>
              {translate("pagefail.detail", true)}{" "}
              <span className={styles.detail}>{error.message}</span>
            </p>
          ) : null}
        </div>
        <button type="button" className={styles.reload} onClick={() => window.location.reload()}>
          {translate("action.reload", true)}
        </button>
      </main>
    );
  }
}
