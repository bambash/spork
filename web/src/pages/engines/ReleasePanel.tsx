import type { ReactNode } from "react";

import { ApiError } from "../../api/errors";
import type { Engine, EngineRelease } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { formatDate, sizeText } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { ModelCard } from "../discover/ModelCard";
import { messageOf } from "../serve/Serve";
import {
  currentInstall,
  installPlan,
  lastEnded,
  newestRelease,
  otherReleases,
  useCancelInstall,
  useCheckReleases,
  useEngineInstalls,
  useEngineReleases,
  useStartInstall,
} from "./installData";
import { InstallProgress, InstallResult } from "./InstallViews";
import styles from "./Engines.module.css";

/** Props of the releases of one engine. */
export interface ReleasePanelProps {
  readonly engine: Engine;
}

/** The code that the daemon sends when an install of the engine already runs. */
const RUNNING_CODE = "engine_install_running";

/**
 * The releases of an engine and its installs: a check for updates on
 * request, the newest release with its notes and one button that installs
 * it (and makes it the default when it updates an older default copy), the
 * steps of a running install with Cancel, and the result of the last one.
 * The click on Install or Update is the confirmation.
 */
export function ReleasePanel({ engine }: ReleasePanelProps) {
  const t = useT();
  const releases = useEngineReleases(engine.id);
  const check = useCheckReleases(engine.id);
  const installs = useEngineInstalls(engine.id);
  const start = useStartInstall(engine.id);
  const cancel = useCancelInstall(engine.id);

  const data = releases.data;
  const jobs = installs.data?.installs ?? [];
  const running = currentInstall(jobs);
  const ended = running === null ? lastEnded(jobs) : null;
  const canInstall = data?.can_install ?? false;
  const newest = data === undefined ? null : newestRelease(data.releases);
  const others = data === undefined ? [] : otherReleases(data.releases, newest);
  const checkedAt = data?.checked_at ? formatDate(new Date(data.checked_at)) : null;
  // A refusal because a job runs is not a failure: the list is read again and shows that job.
  const startRefused = start.isError && !(start.error instanceof ApiError && start.error.code === RUNNING_CODE);

  const installButton = (release: EngineRelease, isNewest: boolean): ReactNode => {
    const plan = installPlan(engine, release, isNewest);
    return (
      <Button
        size="small"
        variant={isNewest ? "primary" : "plain"}
        disabled={!canInstall || running !== null}
        busy={start.isPending && start.variables?.version === release.version}
        onClick={() => {
          start.reset();
          start.mutate(plan.request);
        }}
      >
        {plan.kind === "update"
          ? t("engines.release.update", { engine: engine.name, version: release.version })
          : t("engines.release.install", { version: release.version })}
      </Button>
    );
  };

  const sizeOf = (release: EngineRelease): string =>
    sizeText(t, release.archive_bytes > 0 ? release.archive_bytes : null) ?? t("engines.unknown");

  return (
    <section className={styles.releases} aria-label={t("engines.release.title")}>
      <p className={styles.quiet}>{t("engines.release.title")}</p>
      <div className={styles.actions}>
        <Button size="small" busy={check.isPending} onClick={() => check.mutate()}>
          {t("engines.release.check")}
        </Button>
      </div>
      {data === undefined ? null : (
        <p className={styles.quiet}>
          {checkedAt === null ? t("engines.release.neverChecked") : t("engines.release.checkedAt", { time: checkedAt })}
        </p>
      )}
      {check.isError ? (
        <Notice kind="failure" live title={t("engines.release.checkFailed")} onDismiss={() => check.reset()}>
          {messageOf(t, check.error)}
        </Notice>
      ) : null}
      {data !== undefined && data.check_error !== "" ? (
        <Notice kind="caution" title={t("engines.release.checkFailed")}>
          {data.check_error}
        </Notice>
      ) : null}

      {newest !== null ? (
        <div className={styles.release}>
          <p className={styles.text}>
            {t("engines.release.newest", { version: newest.version })}{" "}
            {newest.published_at ? t("engines.release.published", { date: formatDate(new Date(newest.published_at)) ?? "" }) : null}
          </p>
          {newest.installed ? (
            <p className={styles.quiet}>{t("engines.release.installed", { engine: engine.name, version: newest.version })}</p>
          ) : (
            <>
              <div className={styles.actions}>{installButton(newest, true)}</div>
              <p className={styles.quiet}>
                {installPlan(engine, newest, true).kind === "update"
                  ? t("engines.release.update.hint", { size: sizeOf(newest) })
                  : t("engines.release.install.hint", { size: sizeOf(newest) })}
              </p>
            </>
          )}
          {newest.notes !== "" ? (
            <details>
              <summary>{t("engines.release.notes")}</summary>
              <ModelCard text={newest.notes} />
              {newest.notes_cut ? <p className={styles.quiet}>{t("engines.release.notesCut")}</p> : null}
            </details>
          ) : null}
        </div>
      ) : data !== undefined && data.checked_at !== null ? (
        <p className={styles.quiet}>{t("engines.release.none")}</p>
      ) : null}

      {others.length > 0 ? (
        <div className={styles.release}>
          <p className={styles.quiet}>{t("engines.release.others")}</p>
          <ul className={styles.copyList} aria-label={t("engines.release.others")}>
            {others.map((release) => (
              <li key={release.tag} className={styles.aside}>
                {installButton(release, false)}
                {release.prerelease ? <Badge>{t("engines.release.prerelease")}</Badge> : null}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {startRefused ? (
        <Notice kind="failure" live title={t("engines.install.startFailed")} onDismiss={() => start.reset()}>
          {messageOf(t, start.error)}
        </Notice>
      ) : null}
      {running !== null ? (
        <InstallProgress
          engine={engine}
          job={running}
          canCancel={canInstall}
          cancelling={cancel.isPending}
          onCancel={() => cancel.mutate(running.id)}
        />
      ) : null}
      {cancel.isError ? (
        <Notice kind="failure" live title={t("engines.install.cancelFailed")} onDismiss={() => cancel.reset()}>
          {messageOf(t, cancel.error)}
        </Notice>
      ) : null}
      {ended !== null ? <InstallResult engine={engine} job={ended} /> : null}
      {data !== undefined && !canInstall ? <p className={styles.quiet}>{t("engines.release.localOnly")}</p> : null}
    </section>
  );
}
