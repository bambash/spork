import type { UseMutationResult, UseQueryResult } from "@tanstack/react-query";
import { useRef, useState } from "react";

import { ApiError } from "../../api/errors";
import {
  EngineReleaseBlockedNotAccepted,
  type Engine,
  type EngineInstall,
  type EngineInstallFacts,
  type EngineInstallRequest,
  type EngineRelease,
  type EngineReleases,
} from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { formatDate, sizeText } from "../../ui/format";
import { Notice } from "../../ui/Notice";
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
import { checksumKey, unavailableKey } from "./repoData";
import styles from "./Engines.module.css";

/** The code that the daemon sends when an install of the engine already runs. */
const RUNNING_CODE = "engine_install_running";

/**
 * A release whose install waits for the answer to the question before an
 * unverified install. The repository is the one that the dialog showed when it
 * opened, so a refresh of the list does not change the words under the person.
 */
export interface Pending {
  readonly release: EngineRelease;
  readonly isNewest: boolean;
  readonly repository: string;
}

/** The state and the actions of the releases of one engine, shared by the action area and the details. */
export interface ReleaseFlow {
  readonly engine: Engine;
  /** The releases are offered: the engine has a channel and its repository has no problem. */
  readonly offered: boolean;
  readonly read: UseQueryResult<EngineReleases>;
  readonly data: EngineReleases | undefined;
  readonly newest: EngineRelease | null;
  readonly others: EngineRelease[];
  readonly canInstall: boolean;
  readonly running: EngineInstall | null;
  readonly ended: EngineInstall | null;
  readonly check: UseMutationResult<EngineReleases, unknown, void>;
  readonly start: UseMutationResult<EngineInstall, unknown, EngineInstallRequest>;
  readonly cancel: UseMutationResult<EngineInstall, unknown, string>;
  /** A refusal of the start that is not a running install: the page shows it. */
  readonly startRefused: boolean;
  readonly startError: unknown;
  /** The plain words of the refusal, or null when the daemon's message shows. */
  readonly refusalKey: StringKey | null;
  readonly confirmFacts: EngineInstallFacts | undefined;
  readonly pending: Pending | null;
  readonly setPending: (pending: Pending | null) => void;
  /**
   * Starts an install from the repository that the page showed: the request
   * names it, so the daemon refuses the install when the repository changed.
   * Only the dialog of an engine that needs a confirmation sends confirmed.
   */
  readonly startInstall: (release: EngineRelease, isNewest: boolean, repository: string, confirmed?: boolean) => void;
  /** The words of the install button of a release. */
  readonly buttonText: (release: EngineRelease, isNewest: boolean) => string;
  /** Installs at once, or asks first. */
  readonly askInstall: (release: EngineRelease, isNewest: boolean) => void;
}

/**
 * The releases of one engine and its installs, as one object. The queries
 * run only while `active` is true. The releases are read only when they are
 * offered, so an engine with no channel asks for none; the installs are read
 * whenever the engine is active, so a running install shows even when the
 * releases are not offered.
 */
export function useReleaseFlow(engine: Engine, active: boolean, offered: boolean): ReleaseFlow {
  const t = useT();
  const read = useEngineReleases(engine.id, active && offered);
  const check = useCheckReleases(engine.id);
  const installs = useEngineInstalls(engine.id, active);
  const start = useStartInstall(engine.id);
  const cancel = useCancelInstall(engine.id);
  const [pending, setPending] = useState<Pending | null>(null);

  const data = read.data;
  const jobs = installs.data?.installs ?? [];
  const running = currentInstall(jobs);
  const ended = running === null ? lastEnded(jobs) : null;
  const canInstall = data?.can_install ?? false;
  // An engine whose facts say it needs a confirmation asks in one dialog, for every release of it.
  const confirmFacts = data?.install.needs_confirm === true ? data.install : undefined;
  const newest = data === undefined ? null : newestRelease(data);
  const others = data === undefined ? [] : otherReleases(data.releases, newest);
  // A refusal because a job runs is not a failure: the list is read again and shows that job.
  const startRefused = start.isError && !(start.error instanceof ApiError && start.error.code === RUNNING_CODE);
  // A refusal that names a confirmation shows the plain words of the page, not the daemon's message.
  const refusalKey = start.error instanceof ApiError ? failureKey(start.error.code) : null;

  const startInstall = (release: EngineRelease, isNewest: boolean, repository: string, confirmed = false): void => {
    start.reset();
    const request = installPlan(engine, release, isNewest).request;
    start.mutate({ ...request, repository, ...(confirmed ? { confirm: true } : {}) });
  };

  const buttonText = (release: EngineRelease, isNewest: boolean): string =>
    installPlan(engine, release, isNewest).kind === "update"
      ? t("engines.release.update", { engine: engine.name, version: release.version })
      : t("engines.release.install", { engine: engine.name, version: release.version });

  const askInstall = (release: EngineRelease, isNewest: boolean): void => {
    if (confirmFacts === undefined && release.verified) {
      startInstall(release, isNewest, data?.repository ?? "");
    } else {
      setPending({ release, isNewest, repository: data?.repository ?? "" });
    }
  };

  return {
    engine,
    offered,
    read,
    data,
    newest,
    others,
    canInstall,
    running,
    ended,
    check,
    start,
    cancel,
    startRefused,
    startError: start.error,
    refusalKey,
    confirmFacts,
    pending,
    setPending,
    startInstall,
    buttonText,
    askInstall,
  };
}

/** The install button of one release. A release that Spork cannot install has its button off. */
export function InstallButton({
  flow,
  release,
  isNewest,
  primary = false,
}: {
  readonly flow: ReleaseFlow;
  readonly release: EngineRelease;
  readonly isNewest: boolean;
  /** The one primary button of the page. Only the recommended engine passes it. */
  readonly primary?: boolean;
}) {
  return (
    <Button
      size="small"
      variant={primary && isNewest ? "primary" : "plain"}
      disabled={!flow.canInstall || flow.running !== null || !releaseInstallable(release)}
      busy={flow.start.isPending && flow.start.variables?.version === release.version}
      onClick={() => flow.askInstall(release, isNewest)}
    >
      {flow.buttonText(release, isNewest)}
    </Button>
  );
}

/** The trust of a release: verified by Spork, or not. */
export function TrustBadge({ release }: { readonly release: EngineRelease }) {
  const t = useT();
  return release.verified ? (
    <Badge tone="good">{t("engines.release.verified")}</Badge>
  ) : (
    <Badge tone="caution">{t("engines.release.notVerified")}</Badge>
  );
}

/**
 * The action area of an engine: the check for releases, the newest release
 * with its one install button, and the progress and the result of an install.
 * It stays outside the closed details, so a running install stays in view.
 * The primary button is set only for the recommended engine. A release that
 * waits for an acceptance says so, and a button opens the details at the
 * accept step.
 */
export function ReleaseAction({
  flow,
  primary,
  onAccept,
}: {
  readonly flow: ReleaseFlow;
  readonly primary: boolean;
  readonly onAccept: () => void;
}) {
  const t = useT();
  const { engine, data, newest, check, read, canInstall, running, ended, cancel, offered } = flow;
  const checked = data !== undefined && data.checked_at !== null;
  // Before any check, an engine with no copy has one step: look for its releases.
  const checkFirst = engine.installations.length === 0 && !checked;
  const sizeOf = (release: EngineRelease): string =>
    sizeText(t, release.archive_bytes > 0 ? release.archive_bytes : null) ?? t("engines.unknown");
  const checksum = newest === null ? undefined : checksumKey(newest.checksum);
  // Without releases to offer, the area shows only an install that runs, failed or refused: the rest is not there to show.
  if (!offered && running === null && ended === null && !flow.startRefused && !cancel.isError) {
    return null;
  }

  return (
    <section className={styles.releases} aria-label={t("engines.release.title")}>
      {offered ? (
        <>
          <div className={styles.actions}>
            <Button
              size="small"
              variant={checkFirst && primary ? "primary" : "plain"}
              busy={check.isPending}
              onClick={() => check.mutate()}
            >
              {checkFirst ? t("engines.release.checkFirst") : t("engines.release.check")}
            </Button>
          </div>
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
          {read.isError ? (
            <Notice
              kind="failure"
              title={t("engines.release.readFailed")}
              actions={
                <Button size="small" onClick={() => void read.refetch()}>
                  {t("action.tryAgain")}
                </Button>
              }
            >
              {messageOf(t, read.error)}
            </Notice>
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
                    <InstallButton flow={flow} release={newest} isNewest primary={primary} />
                    <TrustBadge release={newest} />
                  </div>
                  <p className={styles.quiet}>
                    {!releaseInstallable(newest)
                      ? t(unavailableKey(newest))
                      : installPlan(engine, newest, true).kind === "update"
                        ? t("engines.release.update.hint", { size: sizeOf(newest) })
                        : t("engines.release.install.hint", { size: sizeOf(newest) })}
                  </p>
                  {newest.blocked === EngineReleaseBlockedNotAccepted ? (
                    <div className={styles.actions}>
                      <Button size="small" onClick={onAccept}>
                        {t("engines.release.openAccept")}
                      </Button>
                    </div>
                  ) : null}
                </>
              )}
              {checksum === undefined ? null : <p className={styles.quiet}>{t(checksum)}</p>}
            </div>
          ) : data !== undefined && data.checked_at !== null ? (
            <p className={styles.quiet}>{t("engines.release.none")}</p>
          ) : null}
        </>
      ) : null}

      {flow.startRefused ? (
        <Notice kind="failure" live title={t("engines.install.startFailed")} onDismiss={() => flow.start.reset()}>
          {flow.refusalKey === null ? messageOf(t, flow.startError) : t(flow.refusalKey, { engine: engine.name })}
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
      {offered && data !== undefined && !canInstall ? <p className={styles.quiet}>{t("engines.release.localOnly")}</p> : null}
    </section>
  );
}

/**
 * The question before an install that Spork cannot verify or that needs a
 * confirmation. It opens from an install button and sends the install only
 * on its own confirm action. Focus goes back to the button on close.
 */
export function ReleaseDialogs({ flow }: { readonly flow: ReleaseFlow }) {
  const t = useT();
  const back = useRef<HTMLButtonElement>(null);
  const { engine, pending, confirmFacts, setPending, startInstall, buttonText } = flow;
  if (pending === null) {
    return null;
  }
  if (confirmFacts !== undefined) {
    return (
      <InstallConfirm
        engineName={engine.name}
        release={pending.release}
        facts={confirmFacts}
        repository={pending.repository}
        checksum={checksumKey(pending.release.checksum)}
        onCancel={() => setPending(null)}
        onInstall={() => {
          setPending(null);
          startInstall(pending.release, pending.isNewest, pending.repository, true);
        }}
      />
    );
  }
  const pendingChecksum = checksumKey(pending.release.checksum);
  return (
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
              startInstall(pending.release, pending.isNewest, pending.repository);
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
  );
}
