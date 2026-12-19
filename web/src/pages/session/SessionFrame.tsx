import { useEffect, useRef, useState, type ReactNode } from "react";

import { useT } from "../../strings";
import { Mark, Wordmark } from "../../ui/Mark";
import styles from "./SessionFrame.module.css";

/** Props of the frame of a page without a session. */
export interface SessionFrameProps {
  /** The literal fact, as the page title. */
  readonly title: string;
  /** The line beside the title. It may be flavoured. */
  readonly strapline: string;
  /** What happened, in one or two sentences. */
  readonly lead: string;
  /** The command that fixes it, and anything after it. */
  readonly children?: ReactNode;
}

/**
 * The page of a state without a session: signed out, a sign-in link that did
 * not work, no answer, another program, or a browser without the needed
 * crypto. It has the masthead of the workbench and no rail, because no page
 * of the workbench can be opened from here.
 *
 * It reads like a notice pinned by the pass: the fact as the title, what
 * happened, then the one command that fixes it.
 */
export function SessionFrame({ title, strapline, lead, children }: SessionFrameProps) {
  const t = useT();
  const titleRef = useRef<HTMLHeadingElement>(null);
  const documentTitle = t("shell.documentTitle", { page: title });

  useEffect(() => {
    document.title = documentTitle;
  }, [documentTitle]);

  // The page can replace the workbench while the user works in it. The
  // title takes the focus, so a screen reader says what happened.
  useEffect(() => {
    titleRef.current?.focus({ preventScroll: true });
  }, [title]);

  return (
    <div className={styles.frame}>
      <header className={styles.masthead}>
        <div className={styles.band}>
          <span className={styles.brand}>
            <Mark size={40} />
            <Wordmark />
          </span>
        </div>
      </header>
      <main id="main" className={styles.main}>
        <div className={styles.sheet}>
          <div className={styles.titles}>
            <h1 ref={titleRef} tabIndex={-1} className={styles.title}>
              {title}
            </h1>
            <p className={styles.strapline}>{strapline}</p>
          </div>
          <p className={styles.lead}>{lead}</p>
          {children ? <div className={styles.body}>{children}</div> : null}
        </div>
      </main>
    </div>
  );
}

/** The check of the daemon takes this long before the page says so, in milliseconds. */
export const STARTING_QUIET_MS = 600;

/** Props of the frame while the session starts. */
export interface StartingFrameProps {
  readonly label: string;
}

/**
 * The frame while the page checks the daemon. On loopback that takes a few
 * milliseconds, so the line shows only when it takes longer.
 */
export function StartingFrame({ label }: StartingFrameProps) {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setShown(true), STARTING_QUIET_MS);
    return () => clearTimeout(timer);
  }, []);
  return (
    <div className={styles.frame} aria-busy="true">
      <header className={styles.masthead}>
        <div className={styles.band}>
          <span className={styles.brand}>
            <Mark size={40} />
            <Wordmark />
          </span>
        </div>
      </header>
      <main id="main" className={styles.main}>
        <p className={styles.starting} role="status">
          {shown ? label : null}
        </p>
      </main>
    </div>
  );
}
