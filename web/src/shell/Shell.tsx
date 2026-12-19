import { useEffect, useState, type ReactNode } from "react";
import { Link } from "wouter";

import { useT } from "../strings";
import { Button } from "../ui/Button";
import { Dialog } from "../ui/Dialog";
import { IconNavigation } from "../ui/icons";
import { Mark, Wordmark } from "../ui/Mark";
import { Pass } from "./Pass";
import { Rail } from "./Rail";
import styles from "./Shell.module.css";

/** The window width from which the rail stands beside the page. */
export const RAIL_QUERY = "(min-width: 56.25rem)";

/** Props of the shell. */
export interface ShellProps {
  /** The current page. */
  readonly children: ReactNode;
}

/**
 * The frame of every page: the masthead with the mark and the pass, the rail
 * with the navigation, and the main area.
 *
 * A narrow window has no room for the rail. This is also the case at 200
 * percent zoom. The navigation then opens from a button in the masthead, as a
 * drawer.
 */
export function Shell({ children }: ShellProps) {
  const t = useT();
  const [drawerOpen, setDrawerOpen] = useState(false);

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
          <Pass />
        </div>
      </header>

      <div className={styles.rail}>
        <Rail />
      </div>

      <main id="main" tabIndex={-1} className={styles.main}>
        {children}
      </main>

      <Dialog
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        title={t("rail.open")}
        hideTitle
        variant="drawer"
      >
        <Rail onNavigate={() => setDrawerOpen(false)} />
      </Dialog>
    </div>
  );
}
