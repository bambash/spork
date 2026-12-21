import { useRef, useState, type ReactNode } from "react";

import { ApiError } from "../../api/errors";
import type { Engine, EngineRelease } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { formatDate, sizeText } from "../../ui/format";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { ModelCard } from "../discover/ModelCard";
import { messageOf } from "../serve/Serve";
import {
  currentInstall,
  failureKey,
  installPlan,
  lastEnded,
  newestRelease,
  otherReleases,
  releaseInstallable,
  useCancelInstall,
  useCheckReleases,
  useEngineInstalls,
  useEngineReleases,
  useStartInstall,
} from "./installData";
import { InstallConfirm } from "./InstallConfirm";
import { InstallProgress, InstallResult } from "./InstallViews";
import { checksumKey, sourceNameKey, unavailableKey } from "./repoData";
import styles from "./Engines.module.css";

/** Props of the releases of one engine. */
export interface ReleasePanelProps {
  readonly engine: Engine;
}

/** The code that the daemon sends when an install of the engine already runs. */
const RUNNING_CODE = "engine_install_running";

/**
 * A release whose install waits for the answer to the question before an
 * unverified install. The repository is the one that the dialog showed when it
 * opened, so a refresh of the list does not change the words under the person.
 */
interface Pending {
  readonly release: EngineRelease;
  readonly isNewest: boolean;
  readonly repository: string;
}

/**
 * The releases of an engine and its installs: a check for updates on
 * request, the newest release with its notes and one button that installs
 * it (and makes it the default when it updates an older default copy), the
 * steps of a running install with Cancel, and the result of the last one.
 * A release that Spork verifies installs in one click. A release that Spork
 * cannot verify asks first and says what that means. A release that Spork
 * cannot install has its button off and the reason beside it.
 */
export function ReleasePanel({ engine }: ReleasePanelProps) {
  const t = useT();
  const releases = useEngineReleases(engine.id);
  const check = useCheckReleases(engine.id);
  const installs = useEngineInstalls(engine.id);
  const start = useStartInstall(engine.id);
  const cancel = useCancelInstall(engine.id);
  const [pending, setPending] = useState<Pending | null>(null);
  const back = useRef<HTMLButtonElement>(null);

  const data = releases.data;
  const jobs = installs.data?.installs ?? [];
  const running = currentInstall(jobs);
  const ended = running === null ? lastEnded(jobs) : null;
  const canInstall = data?.can_install ?? false;
  // An engine whose facts say it needs a confirmation asks in one dialog, for every release of it.
  const confirmFacts = data?.install.needs_confirm === true ? data.install : undefined;
  const newest = data === undefined ? null : newestRelease(data);
  const newestChecksum = newest === null ? undefined : checksumKey(newest.checksum);
  const pendingChecksum = pending === null ? undefined : checksumKey(pending.release.checksum);
  // An ID that Spork does not know has no name, so the list names no build.
  const sourceKey = data === undefined ? undefined : sourceNameKey(data.channel);
  const others = data === undefined ? [] : otherReleases(data.releases, newest);
  // A mirror of signed releases needs the acceptance, but the install checks the signature.
  const signedMirror = data?.releases.some((release) => release.signed && !release.verified) ?? false;
  const checkedAt = data?.checked_at ? formatDate(new Date(data.checked_at)) : null;
  // A refusal because a job runs is not a failure: the list is read again and shows that job.
  const startRefused = start.isError && !(start.error instanceof ApiError && start.error.code === RUNNING_CODE);
  // A refusal that names a confirmation shows the plain words of the page, not the daemon's message.
  const refusalKey = start.error instanceof ApiError ? failureKey(start.error.code) : null;

  // Only the dialog of an engine that needs a confirmation sends confirm: true.
  const startInstall = (release: EngineRelease, isNewest: boolean, confirmed = false): void => {
    start.reset();
    const request = installPlan(engine, release, isNewest).request;
    start.mutate(confirmed ? { ...request, confirm: true } : request);
  };

  const buttonText = (release: EngineRelease, isNewest: boolean): string =>
    installPlan(engine, release, isNewest).kind === "update"
      ? t("engines.release.update", { engine: engine.name, version: release.version })
      : t("engines.release.install", { version: release.version });

  const installButton = (release: EngineRelease, isNewest: boolean): ReactNode => (
    <Button
      size="small"
      variant={isNewest ? "primary" : "plain"}
      disabled={!canInstall || running !== null || !releaseInstallable(release)}
      busy={start.isPending && start.variables?.version === release.version}
      onClick={() => {
        if (confirmFacts === undefined && release.verified) {
          startInstall(release, isNewest);
        } else {
          setPending({ release, isNewest, repository: data?.repository ?? "" });
        }
      }}
    >
      {buttonText(release, isNewest)}
    </Button>
  );

  const trustBadge = (release: EngineRelease): ReactNode =>
    release.verified ? (
      <Badge tone="good">{t("engines.release.verified")}</Badge>
    ) : (
      <Badge tone="caution">{t("engines.release.notVerified")}</Badge>
    );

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

      {data !== undefined && sourceKey !== undefined ? (
        <p className={styles.quiet}>{t("engines.release.source", { source: t(sourceKey) })}</p>
      ) : null}
      {newest !== null && data !== undefined ? (
        <div className={styles.release}>
          <p className={styles.text}>
            {data.default_comparable
              ? t("engines.release.newest", { version: newest.version })
              : t("engines.release.latestOf", { repo: data.repository, version: newest.version })}{" "}
            {newest.published_at ? t("engines.release.published", { date: formatDate(new Date(newest.published_at)) ?? "" }) : null}
          </p>
          {newest.installed ? (
            <p className={styles.quiet}>{t("engines.release.installed", { engine: engine.name, version: newest.version })}</p>
          ) : (
            <>
              <div className={styles.actions}>
                {installButton(newest, true)}
                {trustBadge(newest)}
              </div>
              <p className={styles.quiet}>
                {!releaseInstallable(newest)
                  ? t(unavailableKey(newest))
                  : installPlan(engine, newest, true).kind === "update"
                    ? t("engines.release.update.hint", { size: sizeOf(newest) })
                    : t("engines.release.install.hint", { size: sizeOf(newest) })}
              </p>
            </>
          )}
          {newestChecksum !== undefined ? <p className={styles.quiet}>{t(newestChecksum)}</p> : null}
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
      {data !== undefined && data.libraries_licence !== undefined && data.libraries_licence !== "" ? (
        <p className={styles.quiet}>
          {/* Basalt downloads its libraries from NVIDIA when no copy has them. The upstream llama.cpp release carries them. */}
          {t(engine.id === "basalt" ? "engines.release.librariesNotice" : "engines.release.librariesIncluded", {
            engine: engine.name,
          })}{" "}
          <Link href={data.libraries_licence} external>
            {t("engines.release.librariesLicence")}
          </Link>
        </p>
      ) : null}
      {signedMirror ? <p className={styles.quiet}>{t("engines.release.signedMirror")}</p> : null}

      {others.length > 0 ? (
        <div className={styles.release}>
          <p className={styles.quiet}>{t("engines.release.others")}</p>
          <ul className={styles.copyList} aria-label={t("engines.release.others")}>
            {others.map((release) => (
              <li key={release.tag} className={styles.aside}>
                {installButton(release, false)}
                {release.prerelease ? <Badge>{t("engines.release.prerelease")}</Badge> : null}
                {trustBadge(release)}
                {releaseInstallable(release) ? null : <span className={styles.quiet}>{t(unavailableKey(release))}</span>}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {startRefused ? (
        <Notice kind="failure" live title={t("engines.install.startFailed")} onDismiss={() => start.reset()}>
          {refusalKey === null ? messageOf(t, start.error) : t(refusalKey)}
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

      {pending !== null && confirmFacts !== undefined ? (
        <InstallConfirm
          engineName={engine.name}
          release={pending.release}
          facts={confirmFacts}
          repository={pending.repository}
          checksum={checksumKey(pending.release.checksum)}
          onCancel={() => setPending(null)}
          onInstall={() => {
            setPending(null);
            startInstall(pending.release, pending.isNewest, true);
          }}
        />
      ) : null}
      {pending !== null && confirmFacts === undefined ? (
        <Dialog
          open
          onClose={() => setPending(null)}
          kind="confirm"
          title={t("engines.release.confirm.title")}
          initialFocus={back}
          actions={
            <>
              <Button ref={back} onClick={() => setPending(null)}>
                {t("engines.release.confirm.back")}
              </Button>
              <Button
                variant="primary"
                onClick={() => {
                  setPending(null);
                  startInstall(pending.release, pending.isNewest);
                }}
              >
                {buttonText(pending.release, pending.isNewest)}
              </Button>
            </>
          }
        >
          {/* With a checksum sentence, the sentence says where the checksum comes from, so the body does not. */}
          <p className={styles.text}>
            {t(pendingChecksum === undefined ? "engines.release.confirm.body" : "engines.release.confirm.bodyChecksum", {
              engine: engine.name,
              version: pending.release.version,
              repo: pending.repository,
            })}
          </p>
          <p className={styles.text}>{t("engines.release.confirm.runs")}</p>
          {pending.release.signed ? <p className={styles.text}>{t("engines.release.confirm.signed")}</p> : null}
          {pendingChecksum !== undefined ? <p className={styles.text}>{t(pendingChecksum)}</p> : null}
        </Dialog>
      ) : null}
    </section>
  );
}
