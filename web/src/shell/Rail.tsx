import { useId } from "react";
import { Link, useLocation } from "wouter";

import { nav, navGroups, type NavGroup } from "../app/nav";
import { themeChoices, usePrefs, type ThemeChoice } from "../app/prefs";
import { routeById } from "../app/routes";
import type { SporkUpdate } from "../api/types.gen";
import { SporkUpdateLink } from "../notify/SporkUpdateLink";
import { useT, type StringKey } from "../strings";
import { Button } from "../ui/Button";
import { Spark } from "../ui/Mark";
import { Segmented } from "../ui/Segmented";
import { Switch } from "../ui/Switch";
import styles from "./Rail.module.css";

/** Reports whether a route path is the current page, or a page under it. */
export function isCurrent(location: string, path: string): boolean {
  if (path === "/") {
    return location === "/";
  }
  return location === path || location.startsWith(`${path}/`);
}

interface RailGroupProps {
  readonly group: NavGroup;
  readonly onNavigate?: (() => void) | undefined;
}

function RailGroup({ group, onNavigate }: RailGroupProps) {
  const t = useT();
  const titleId = useId();
  const [location] = useLocation();
  const entries = nav.filter((entry) => entry.group === group.id);
  return (
    <div className={styles.group}>
      <p id={titleId} className={styles.groupTitle}>
        {t(group.title)}
      </p>
      <ul aria-labelledby={titleId} className={styles.entries}>
        {entries.map((entry) => {
          const route = routeById(entry.route);
          if (!route) {
            return null;
          }
          const current = isCurrent(location, route.path);
          return (
            <li key={entry.route}>
              <Link
                href={route.path}
                className={styles.entry}
                aria-current={current ? "page" : undefined}
                onClick={onNavigate}
              >
                {current ? <Spark className={styles.marker} /> : null}
                {t(route.title)}
              </Link>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

const themeLabels: Readonly<Record<ThemeChoice, StringKey>> = {
  system: "prefs.theme.system",
  linen: "prefs.theme.linen",
  "cast-iron": "prefs.theme.castIron",
};

/** Props of the rail. */
export interface RailProps {
  /** Called when the user picks a page. The drawer closes on it. */
  readonly onNavigate?: () => void;
  /** The version of the daemon. Nothing shows until it is known. */
  readonly version?: string | null | undefined;
  /** A newer release of Spork, beside the version. */
  readonly update?: SporkUpdate | null | undefined;
  /** Signs this browser out. The control shows only when it is given. */
  readonly onSignOut?: (() => void) | undefined;
}

/**
 * The navigation, in groups that read like the sections of a menu: a serif
 * heading, then the pages as plain words. Under it, the two preferences that
 * belong to this browser, the theme and plain speech, with the control that
 * signs this browser out, and the version of Spork.
 */
export function Rail({ onNavigate, version, update, onSignOut }: RailProps) {
  const t = useT();
  const { theme, setTheme, plainSpeech, setPlainSpeech } = usePrefs();
  return (
    <div className={styles.rail}>
      <nav aria-label={t("rail.label")} className={styles.nav}>
        {navGroups.map((group) => (
          <RailGroup key={group.id} group={group} onNavigate={onNavigate} />
        ))}
      </nav>
      {/* A landmark, so that a reader who moves by landmark finds the two
          preferences. They are not part of the navigation. */}
      <section aria-label={t("prefs.label")} className={styles.foot}>
        <Segmented
          label={t("prefs.theme")}
          size="small"
          stretch
          value={theme}
          onChange={setTheme}
          options={themeChoices.map((choice) => ({
            value: choice,
            label: t(themeLabels[choice]),
          }))}
        />
        <Switch
          label={t("prefs.plainSpeech")}
          checked={plainSpeech}
          onChange={(event) => setPlainSpeech(event.target.checked)}
        />
        {onSignOut || version ? (
          <div className={styles.session}>
            {onSignOut ? (
              <Button variant="quiet" size="small" className={styles.signOut} onClick={onSignOut}>
                {t("action.signOut")}
              </Button>
            ) : null}
            {version ? <span className={styles.version}>{t("rail.version", { version })}</span> : null}
            {version && update ? <SporkUpdateLink update={update} className={styles.version} /> : null}
          </div>
        ) : null}
      </section>
    </div>
  );
}
