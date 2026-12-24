import { useEffect, useId, useRef, useState, type ReactNode, type RefObject } from "react";
import { useLocation } from "wouter";

import { ApiError } from "../../api/errors";
import { CodeInstanceNotFound, type Instance } from "../../api/types.gen";
import { useT, type StringKey, type Translate } from "../../strings";
import { Status, type StatusTone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { formatAmount, formatPercent, sizeText } from "../../ui/format";
import { IconUnload } from "../../ui/icons";
import { Link } from "../../ui/Link";
import { Meter } from "../../ui/Meter";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import type { UsedOfTotal } from "../../vitals/vitalsData";
import { faultWord } from "../models/engineFault";
import { UnloadDialog } from "../models/UnloadDialog";
import { adviceOf } from "../serve/advice";
import { canUnload, isNotAvailable, useFleet, useUnloadInstance } from "../serve/fleet";
import { messageOf } from "../serve/messages";
import { stateView } from "../serve/InstanceTicket";
import { shownInstance, sinceLoadText, useMinute } from "./loadedModel";
import styles from "./LoadedModelCard.module.css";

/** Props of the card. */
export interface LoadedModelCardProps {
  /** The GPU memory in use on the machine, from the last sample. Null when it has no reading. */
  readonly memory: UsedOfTotal | null;
  /** True while the checklist shows: the empty card then has no action. */
  readonly checklist: boolean;
  /** False while the invite holds the one primary button of Home. */
  readonly primary: boolean;
}

const unknownView: { readonly tone: StatusTone; readonly text: StringKey; readonly loads: boolean } = {
  tone: "neutral",
  text: "instance.state.unknown",
  loads: false,
};

/** Reports whether an unload failed because the daemon no longer knows the instance: no notice then. */
function isGone(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeInstanceNotFound;
}

/** The facts of a loaded model, in the words of the page, each one only when it is known. */
function factsOf(t: Translate, instance: Instance, now: number): string[] {
  const facts: string[] = [];
  const version = instance.engine_version;
  const engine = version === "" ? instance.engine_name : t("home.card.engine", { engine: instance.engine_name, version });
  facts.push(engine);
  if (instance.context_length > 0) {
    facts.push(t("home.card.context", { count: formatAmount(instance.context_length) }));
  }
  const since = instance.state === "ready" ? sinceLoadText(t, instance.ready_at, now) : null;
  if (since !== null) {
    facts.push(since);
  }
  // The GPU memory that the engine holds. A ready model with no reading shows no line.
  const held = instance.state === "ready" ? sizeText(t, instance.gpu_memory_bytes) : null;
  if (held !== null) {
    facts.push(t("instance.held.gpu", { size: held }));
  }
  return facts;
}

/** The loaded model: the name, the state, the facts, the progress or the cause, the memory and the actions. */
function LoadedInstance({
  instance,
  memory,
  primary,
  now,
  unloading,
  onUnload,
  unloadRef,
}: {
  readonly instance: Instance;
  readonly memory: UsedOfTotal | null;
  readonly primary: boolean;
  readonly now: number;
  readonly unloading: boolean;
  readonly onUnload: (instance: Instance) => void;
  /** The focus returns to Unload when the person keeps the model. */
  readonly unloadRef: RefObject<HTMLButtonElement | null>;
}) {
  const t = useT();
  const [, navigate] = useLocation();
  const view = stateView[instance.state] ?? unknownView;
  const fault = faultWord(instance);
  const ready = instance.state === "ready";
  const failed = instance.state === "failed";
  const busyUnload = instance.state === "stopping" || unloading;
  const progress = view.loads && instance.progress !== null ? t("home.card.progress", { percent: formatPercent(instance.progress) }) : null;
  const cause = failed ? (adviceOf(instance)?.cause ?? instance.failure?.message ?? null) : null;
  const primaryVariant = primary ? "primary" : "plain";

  let actions: ReactNode;
  if (failed) {
    actions = (
      <Button variant={primaryVariant} onClick={() => navigate("/models")}>
        {t("action.openModels")}
      </Button>
    );
  } else {
    actions = (
      <>
        {ready ? (
          <Button variant={primaryVariant} onClick={() => navigate("/chat")}>
            {t("action.openChat")}
          </Button>
        ) : null}
        {canUnload(instance) ? (
          <Button ref={unloadRef} icon={<IconUnload />} busy={busyUnload} onClick={() => onUnload(instance)}>
            {t("action.unload")}
          </Button>
        ) : null}
        {ready ? (
          <Link href="/models" className={styles.another}>
            {t("home.card.another")}
          </Link>
        ) : null}
      </>
    );
  }

  return (
    <div className={styles.body}>
      <div className={styles.info}>
        <div className={styles.head}>
          <h3 className={styles.name}>{instance.model_name}</h3>
          <Status tone={fault === null ? view.tone : "caution"}>{t(fault ?? view.text)}</Status>
        </div>
        <ul className={styles.facts}>
          {factsOf(t, instance, now).map((fact) => (
            <li key={fact}>{fact}</li>
          ))}
        </ul>
        {progress !== null ? <p className={styles.note}>{progress}</p> : null}
        {view.loads && instance.detail !== "" ? <p className={styles.note}>{instance.detail}</p> : null}
        {cause !== null ? <p className={styles.note}>{cause}</p> : null}
        {ready ? (
          <Meter
            label={t("machine.gpuMemory")}
            value={memory?.used ?? null}
            max={memory?.total ?? 0}
            note={t("home.card.memoryNote")}
          />
        ) : null}
      </div>
      <div className={styles.actions}>{actions}</div>
    </div>
  );
}

/**
 * The model that Home serves: its name, its state, its engine and version,
 * its context, and how long ago it loaded. A ready model shows the GPU memory
 * of the machine, which includes every program, and says so. Unload takes one
 * press when no reply runs. While a reply runs, the question of Models comes first.
 * After an unload, the focus goes to the empty card's text.
 */
export function LoadedModelCard({ memory, checklist, primary }: LoadedModelCardProps) {
  const t = useT();
  const headingId = useId();
  const [, navigate] = useLocation();
  const fleet = useFleet();
  const unload = useUnloadInstance();
  const now = useMinute();
  const emptyRef = useRef<HTMLParagraphElement>(null);
  // The instance whose unload the focus follows. It is cleared when that unload fails, when
  // another instance takes the card, or when the focus has moved. A later unload then moves nothing.
  const focusFor = useRef<string | null>(null);
  // The instance whose unload the question asks about. A reply in flight is cut by an unload,
  // so the question comes first. The unload runs at once otherwise.
  const [asking, setAsking] = useState<Instance | null>(null);
  const unloadRef = useRef<HTMLButtonElement>(null);
  // Set when the person keeps the model: the focus then goes back to Unload.
  const keptRef = useRef(false);
  const instance = fleet.data ? shownInstance(fleet.data.instances) : null;

  // After an unload the button goes away: the focus moves to the empty card's text.
  useEffect(() => {
    const target = focusFor.current;
    if (target === null) {
      return;
    }
    if (instance === null) {
      focusFor.current = null;
      emptyRef.current?.focus();
    } else if (instance.id !== target) {
      focusFor.current = null;
    }
  }, [instance]);

  // After "Keep it loaded" the question closes, and the focus returns to Unload.
  useEffect(() => {
    if (asking === null && keptRef.current) {
      keptRef.current = false;
      unloadRef.current?.focus();
    }
  }, [asking]);

  const onUnload = (current: Instance): void => {
    if (current.in_flight > 0) {
      setAsking(current);
      return;
    }
    doUnload(current);
  };

  const doUnload = (current: Instance): void => {
    if (unload.isPending) {
      return;
    }
    unload.reset();
    focusFor.current = current.id;
    unload.mutate(current.id, {
      onError: () => {
        focusFor.current = null;
      },
    });
  };

  let body: ReactNode;
  if (fleet.isPending) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("serve.fleet.reading")}
      </p>
    );
  } else if (fleet.isError && isNotAvailable(fleet.error)) {
    body = (
      <Notice kind="info" title={t("serve.notAvailable.title")}>
        {t("serve.notAvailable.body")}
      </Notice>
    );
  } else if (fleet.isError) {
    body = (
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
  } else if (instance === null) {
    body = (
      <div className={styles.empty}>
        <p ref={emptyRef} tabIndex={-1} className={styles.nothing}>
          {t("home.serving.empty")}
        </p>
        <p className={styles.quiet}>{t("home.card.hint")}</p>
        {checklist ? null : (
          <Button variant={primary ? "primary" : "plain"} onClick={() => navigate("/models")}>
            {t("action.openModels")}
          </Button>
        )}
      </div>
    );
  } else {
    body = (
      <LoadedInstance
        instance={instance}
        memory={memory}
        primary={primary}
        now={now}
        unloading={unload.isPending && unload.variables === instance.id}
        onUnload={onUnload}
        unloadRef={unloadRef}
      />
    );
  }

  const unloadFailed = unload.isError && !isGone(unload.error);
  const question =
    asking !== null ? (
      <UnloadDialog
        instance={asking}
        onUnload={() => {
          const current = asking;
          setAsking(null);
          doUnload(current);
        }}
        onClose={() => {
          keptRef.current = true;
          setAsking(null);
        }}
      />
    ) : null;
  return (
    <Card>
      <section aria-labelledby={headingId} className={styles.part}>
        <h2 id={headingId} className={styles.kicker}>
          {t("home.serving.title")}
        </h2>
        {body}
        {question}
        {unloadFailed ? (
          <Notice kind="failure" live title={t("serve.unloadFailed.title")} onDismiss={() => unload.reset()}>
            {messageOf(t, unload.error)}
          </Notice>
        ) : null}
      </section>
    </Card>
  );
}
