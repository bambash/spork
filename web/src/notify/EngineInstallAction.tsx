import { useEffect, useRef } from "react";

import { ApiError } from "../api/errors";
import { CodeEngineInstallRunning, EngineStepRunning, NotifyKindEngineUpdateFailed } from "../api/types.gen";
import {
  currentInstall,
  stepKey,
  useCancelInstall,
  useEngineInstalls,
  useStartInstall,
} from "../pages/engines/installData";
import { InstallProgress } from "../pages/engines/InstallViews";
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
 * The one-click update of an engine. The click is the confirmation: it
 * installs the version of the notification and makes it the default. While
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
  if (installs.isPending || control.isPending) {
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
          start.mutate(
            { version, make_default: true },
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
