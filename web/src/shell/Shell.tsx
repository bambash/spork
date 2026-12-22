import { useEffect, useState, useSyncExternalStore, type ReactElement, type ReactNode } from "react";
import { Link } from "wouter";

import type { SporkUpdate } from "../api/types.gen";
import { useT } from "../strings";
import { Button } from "../ui/Button";
import { Dialog } from "../ui/Dialog";
import { IconNavigation } from "../ui/icons";
import { Mark, Wordmark } from "../ui/Mark";
import { Machine } from "./Machine";
import { Pass } from "./Pass";
import { Rail } from "./Rail";
import styles from "./Shell.module.css";

/** The window width from which the rail stands beside the page. */
export const RAIL_QUERY = "(min-width: 56.25rem)";

// Subscribes to the change of the rail breakpoint. Without matchMedia the
// window counts as wide, so the readings show in full.
function subscribeRail(listener: () => void): () => void {
  if (typeof window.matchMedia !== "function") {
    return () => undefined;
  }
  const query = window.matchMedia(RAIL_QUERY);
  query.addEventListener("change", listener);
  return () => query.removeEventListener("change", listener);
}

function railIsWide(): boolean {
  return typeof window.matchMedia !== "function" || window.matchMedia(RAIL_QUERY).matches;
}

/** Props of the shell. */
export interface ShellProps {
  /** The current page. */
  readonly children: ReactNode;
  /** A quiet line at the end of the masthead, such as "live updates paused". */
  readonly status?: ReactNode;
  /** A notice above every page, such as the one of demo mode. */
  readonly notice?: ReactNode;
  /** The compact tickets of the loaded models, for the pass. */
  readonly tickets?: readonly ReactElement[];
  /** True while a reply streams in this window. It lights the pilot light of the pass. */
  readonly generating?: boolean;
  /** The version of the daemon, for the foot of the rail. */
  readonly version?: string | null | undefined;
  /** A newer release of Spork, for the foot of the rail. */
  readonly sporkUpdate?: SporkUpdate | null | undefined;
  /** Signs this browser out. The rail shows the control when it is given. */
  readonly onSignOut?: (() => void) | undefined;
  /** Controls at the end of the band, before the status line, such as the notification button. */
  readonly tools?: ReactNode;
  /** What floats above the page, such as the popups of the notifications. */
  readonly overlay?: ReactNode;
}

/**
 * The frame of every page: the masthead with the mark and the pass, the rail
 * with the navigation, and the main area.
 *
 * A narrow window has no room for the rail. This is also the case at 200
 * percent zoom. The navigation then opens from a button in the masthead, as a
 * drawer.
 */
export function Shell({
  children,
  status,
  notice,
  tickets,
  generating = false,
  version,
  sporkUpdate,
  onSignOut,
  tools,
  overlay,
}: ShellProps) {
  const t = useT();
  const [drawerOpen, setDrawerOpen] = useState(false);
  const wide = useSyncExternalStore(subscribeRail, railIsWide);

  // The drawer belongs to the narrow layout. When the window grows and the
  // rail returns, an open drawer would show the navigation twice.
  useEffect(() => {
    if (typeof window.matchMedia !== "function") {
      return;
    }
    const wide = window.matchMedia(RAIL_QUERY);
    const onChange = (): void => {
      if (wide.matches) {
        setDrawerOpen(false);
      }
    };
    wide.addEventListener("change", onChange);
    return () => wide.removeEventListener("change", onChange);
  }, []);

  return (
    <div className={styles.shell}>
      <a href="#main" className={styles.skip}>
        {t("shell.skip")}
      </a>

      <header className={styles.masthead}>
        <div className={styles.band}>
          <div className={styles.brand}>
            <Link href="/" className={styles.home} aria-label={t("shell.home")}>
              <Mark size={40} />
              <Wordmark />
            </Link>
          </div>
          <Button
            variant="quiet"
            className={styles.navButton}
            icon={<IconNavigation />}
            aria-haspopup="dialog"
            aria-expanded={drawerOpen}
            onClick={() => setDrawerOpen(true)}
          >
            <span className={styles.navButtonText}>{t("rail.open")}</span>
          </Button>
          {/* Below the rail breakpoint the pass keeps its room for the models: the
              readings then live in the drawer. */}
          <Pass generating={generating} machine={wide ? <Machine /> : null}>
            {tickets}
          </Pass>
          {tools ? <div className={styles.tools}>{tools}</div> : null}
          {/* One live region that stays, so a screen reader hears the line
              when it comes. */}
          <div className={status ? styles.status : "visually-hidden"} role="status">
            {status}
          </div>
        </div>
      </header>

      <div className={styles.rail}>
        <Rail version={version} update={sporkUpdate} onSignOut={onSignOut} />
      </div>

      <main id="main" tabIndex={-1} className={styles.main}>
        {notice ? <div className={styles.notice}>{notice}</div> : null}
        {children}
      </main>
      {overlay}

      <Dialog
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        title={t("rail.open")}
        hideTitle
        variant="drawer"
      >
        {/* The box keeps the row of the rail as high as the rail. The rail has
            a minimum height in percent, which counts as zero while the drawer
            sizes its rows. Without the box, a short window squeezes the row,
            and the rail runs over the readings below it. */}
        <div>
          <Rail
            version={version}
            update={sporkUpdate}
            onSignOut={onSignOut}
            onNavigate={() => setDrawerOpen(false)}
          />
        </div>
        <Machine layout="stack" onNavigate={() => setDrawerOpen(false)} />
      </Dialog>
    </div>
  );
}
