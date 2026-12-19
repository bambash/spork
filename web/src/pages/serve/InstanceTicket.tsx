import type { ReactNode } from "react";

import type { Instance } from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
import { Status, type StatusTone } from "../../ui/Badge";
import { formatAmount } from "../../ui/format";
import { Ticket } from "../../ui/Ticket";
import styles from "./InstanceTicket.module.css";

/** How an instance state looks: its tone, its word, and whether it still loads. */
interface StateView {
  readonly tone: StatusTone;
  readonly text: StringKey;
  /** True while the engine reads the model, so the ticket shows a load bar. */
  readonly loads: boolean;
}

/** The look of each state of an instance. */
export const stateView: Readonly<Record<string, StateView>> = {
  queued: { tone: "waiting", text: "instance.state.queued", loads: true },
  starting: { tone: "waiting", text: "instance.state.starting", loads: true },
  loading: { tone: "live", text: "instance.state.loading", loads: true },
  ready: { tone: "good", text: "instance.state.ready", loads: false },
  stopping: { tone: "waiting", text: "instance.state.stopping", loads: false },
  stopped: { tone: "neutral", text: "instance.state.stopped", loads: false },
  failed: { tone: "failure", text: "instance.state.failed", loads: false },
};

// A state that this workbench does not know shows as such, and never as a guess.
const unknownView: StateView = { tone: "neutral", text: "instance.state.unknown", loads: false };

/** Props of the instance ticket. */
export interface InstanceTicketProps {
  readonly instance: Instance;
  /** The one-row form for the pass. */
  readonly compact?: boolean;
  /** Controls under the status row (full form only). */
  readonly children?: ReactNode;
}

/**
 * One loaded model, as a ticket: its ID, its name, its state and, while it
 * loads, its progress. The full form also shows the engine and the load time,
 * and it takes the controls of the page.
 */
export function InstanceTicket({ instance, compact = false, children }: InstanceTicketProps) {
  const t = useT();
  const view = stateView[instance.state] ?? unknownView;
  const status = <Status tone={view.tone}>{t(view.text)}</Status>;
  const progress = view.loads ? { progress: instance.state === "loading" ? instance.progress : null } : {};

  if (compact) {
    return <Ticket number={instance.id} title={instance.model_name} status={status} compact {...progress} />;
  }

  const loadTime =
    instance.load_seconds !== null && instance.state === "ready"
      ? t("instance.loadTime", {
          time: t("amount.unit", { amount: formatAmount(instance.load_seconds), unit: t("unit.seconds") }),
        })
      : null;
  // The engine's own text about its load. It is data, shown unchanged.
  const engineDetail =
    instance.detail !== "" && (instance.state === "starting" || instance.state === "loading") ? (
      <p className={styles.engineDetail}>{instance.detail}</p>
    ) : null;
  const controls =
    engineDetail || children ? (
      <>
        {engineDetail}
        {children}
      </>
    ) : undefined;

  return (
    <Ticket
      number={instance.id}
      title={instance.model_name}
      status={status}
      detail={t("instance.detail", { engine: instance.engine_name, name: instance.served_name })}
      {...(loadTime !== null ? { figure: loadTime } : {})}
      {...progress}
      level={3}
    >
      {controls}
    </Ticket>
  );
}
