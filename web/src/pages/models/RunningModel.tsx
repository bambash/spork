import type { UseQueryResult } from "@tanstack/react-query";

import { type FleetResponse, type Instance, StopReasonIdle, StopReasonSwap } from "../../api/types.gen";
import { formatClockTime, isNotAvailable, type Comeback, useInstanceLog } from "../serve/fleet";
import { adviceOf } from "../serve/advice";
import { InstanceTicket } from "../serve/InstanceTicket";
import { LaunchDetails } from "../serve/LaunchDetails";
import { messageOf } from "../serve/messages";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { EngineLog } from "./EngineLog";
import styles from "./Models.module.css";

/** The fleet query of the page: the instances, and the state of the read. */
export type FleetQuery = UseQueryResult<FleetResponse, unknown>;

/** The line that says what Spork unloaded by itself, and why. */
export function unloadedText(t: Translate, instance: Instance): string {
  const vars = { model: instance.model_name, time: formatClockTime(instance.stopped_at) ?? "" };
  switch (instance.stop_reason) {
    case StopReasonIdle:
      return t("serve.unloaded.idle", vars);
    case StopReasonSwap:
      return t("serve.unloaded.swap", vars);
    default:
      return t("serve.unloaded.other", vars);
  }
}

/** The line that says which model Spork loaded again by itself, and why. */
export function comebackText(t: Translate, comeback: Comeback): string {
  const vars = { model: comeback.instance.model_name, time: formatClockTime(comeback.instance.started_at) ?? "" };
  return comeback.failed === null
    ? t("serve.comeback.other", vars)
    : t("serve.comeback.named", { ...vars, failed: comeback.failed.model_name });
}

/** The ticket, the launch details and the engine log of the running instance. The log is read only while this shows. */
export function RunningModel({ instance }: { readonly instance: Instance }) {
  const t = useT();
  const failed = instance.state === "failed";
  const stoppedWithFailure = instance.state === "stopped" && instance.failure !== null;
  // The log is read for an instance that has one. A failure shows the log it kept.
  const log = useInstanceLog(failed || stoppedWithFailure ? null : instance.id);
  return (
    <>
      <InstanceTicket instance={instance}>
        {instance.state === "ready" ? <Link href="/chat">{t("action.openChat")}</Link> : null}
      </InstanceTicket>
      <LaunchDetails instance={instance} />
      {failed ? (
        <EngineLog
          lines={instance.failure?.log_tail ?? []}
          reading={false}
          failed={false}
          harmless={adviceOf(instance)?.harmless_lines ?? []}
        />
      ) : stoppedWithFailure ? null : (
        <EngineLog
          lines={log.data?.lines ?? []}
          reading={log.isPending}
          failed={log.isError}
          onReload={() => void log.refetch()}
        />
      )}
    </>
  );
}

/** Props of the running section. */
export interface RunningSectionProps {
  /** The fleet query of the page. */
  readonly fleet: FleetQuery;
  /** The instance that the page shows, or null. */
  readonly current: Instance | null;
}

/** The body of the closed section Running model: its states, then the running instance. */
export function RunningSection({ fleet, current }: RunningSectionProps) {
  const t = useT();
  const fleetOff = fleet.isError && isNotAvailable(fleet.error);
  if (fleet.isPending) {
    return (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("serve.fleet.reading")}
      </p>
    );
  }
  if (fleetOff) {
    return (
      <Notice kind="info" title={t("serve.notAvailable.title")}>
        {t("serve.notAvailable.body")}
      </Notice>
    );
  }
  if (fleet.isError) {
    return (
      <Notice
        kind="failure"
        title={t("serve.fleet.failed")}
        actions={
          <Button size="small" onClick={() => void fleet.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, fleet.error)}
      </Notice>
    );
  }
  if (current === null) {
    return <EmptyState title={t("serve.instance.empty")}>{t("serve.instance.hint")}</EmptyState>;
  }
  return <RunningModel instance={current} />;
}
