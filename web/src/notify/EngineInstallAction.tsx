import { useEffect, useRef } from "react";

import { ApiError } from "../api/errors";
import { CodeEngineInstallRunning, EngineStepRunning, NotifyKindEngineUpdateFailed } from "../api/types.gen";
import {
  currentInstall,
  releaseInstallable,
  stepKey,
  useCancelInstall,
  useEngineInstalls,
  useEngineReleases,
  useStartInstall,
} from "../pages/engines/installData";
import { InstallProgress } from "../pages/engines/InstallViews";
import { unavailableKey } from "../pages/engines/repoData";
import { isLocalRefusal, useControlSettings } from "../pages/settings/workbench";
import { useT } from "../strings";
import { Button } from "../ui/Button";
import type { ActionProps } from "./kinds";
import styles from "./Notifications.module.css";

/** Reports whether the daemon refused a start because a job of the engine runs. That is not a failure: the list shows the job. */
function isRunningRefusal(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeEngineInstallRunning;
}

/**
 * The one-click update of an engine. For a release that Spork verifies, the
 * click is the confirmation: it installs the version of the notification and
 * makes it the default. A release that Spork cannot verify gets a note that
 * sends the owner to the Engines page instead. An engine that needs a
 * confirmation gets the same note, because only its dialog sends one. While
 * the job runs, the card shows its progress and holds the popup in sight.
 * A model that runs keeps its engine until it is loaded again.
 */
export function EngineInstallAction({ entry, onHold }: ActionProps) {
  const t = useT();
  const engine = entry.params["engine"] ?? "";
  const engineName = entry.params["engine_name"] ?? engine;
  const version = entry.params["version"] ?? "";
  const control = useControlSettings();
  const installs = useEngineInstalls(engine);
  // The cached release list says whether Spork verifies the release. The read asks nobody.
  const releases = useEngineReleases(engine);
  const start = useStartInstall(engine);
  const cancel = useCancelInstall(engine);
  const running = currentInstall(installs.data?.installs ?? []);
  // A second click before the first answer is one start, not two.
  const sending = useRef(false);

  const holding = running !== null || start.isPending;
  useEffect(() => {
    onHold(holding);
  }, [holding, onHold]);

  // The button waits for the jobs and the setting, so it never shows for a job that runs.
  if (installs.isPending || control.isPending || releases.isPending) {
    return null;
  }

  if (running !== null) {
    const step = running.steps.find((s) => s.state === EngineStepRunning);
    return (
      <div className={styles.progress}>
        <p className={styles.step}>
          {t("notify.engineInstall.running", {
            engine_name: engineName,
            version: running.version,
            step: t(step ? stepKey(step.name) : "engines.install.stepState.waiting"),
          })}
        </p>
        <InstallProgress
          compact
          engine={{ name: engineName }}
          job={running}
          canCancel
          cancelling={cancel.isPending}
          onCancel={() => cancel.mutate(running.id)}
        />
      </div>
    );
  }

  const localOnly = control.data?.can_change === false || (start.isError && isLocalRefusal(start.error));
  if (localOnly) {
    return <p className={styles.note}>{t("notify.engineInstall.localOnly")}</p>;
  }

  // The copy is installed and only the change of the default failed. The
  // words of the notice say so, and there is nothing to install again.
  if (entry.kind === NotifyKindEngineUpdateFailed && entry.params["step"] === "make_default") {
    return null;
  }

  // An engine whose facts say it needs a confirmation installs on the Engines page only: View opens it.
  if (releases.data?.install.needs_confirm === true) {
    return <p className={styles.note}>{t("notify.engineInstall.confirm")}</p>;
  }

  // The one-click button needs a release that the cached list names as verified. Any other case
  // (the version is missing, the list is empty, or its read failed) leads to the Engines page instead.
  const cached = releases.data;
  const release = cached?.releases.find((candidate) => candidate.version === version);
  if (cached === undefined || release === undefined) {
    return <p className={styles.note}>{t("notify.engineInstall.unknown")}</p>;
  }
  // A release with an empty checksum label never gets the button: the page says why it cannot install.
  if (!releaseInstallable(release)) {
    return <p className={styles.note}>{t(unavailableKey(release))}</p>;
  }
  if (!release.verified) {
    return <p className={styles.note}>{t("notify.engineInstall.unverified")}</p>;
  }

  // A refusal that is not a running job shows the reason of the daemon.
  const refusal = start.isError && !isRunningRefusal(start.error);
  const refusalText =
    start.error instanceof ApiError && start.error.message !== ""
      ? start.error.message
      : t("notify.engineInstall.failed");
  return (
    <>
      <Button
        size="small"
        variant="primary"
        busy={start.isPending}
        onClick={() => {
          if (sending.current) {
            return;
          }
          sending.current = true;
          // The repository is the one that the cached list showed, so the daemon refuses the start if it changed.
          start.mutate(
            { version, make_default: true, repository: cached.repository },
            {
              onSettled: () => {
                sending.current = false;
              },
            },
          );
        }}
      >
        {entry.kind === NotifyKindEngineUpdateFailed
          ? t("notify.engineInstall.retry")
          : t("notify.engineInstall.start", {
              engine_name: engineName,
              version,
            })}
      </Button>
      {refusal ? (
        <p className={styles.note} role="alert">
          {refusalText}
        </p>
      ) : null}
    </>
  );
}
