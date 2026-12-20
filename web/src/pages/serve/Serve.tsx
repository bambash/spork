import { useEffect, useRef, useState, type ReactNode } from "react";

import {
  ApiError,
  NoAnswerError,
  NotSignedInError,
  UnexpectedAnswerError,
} from "../../api/errors";
import {
  CodeBusy,
  CodeInstanceNotFound,
  FailureStopFailed,
  type Instance,
  type Model,
  StopReasonIdle,
  StopReasonSwap,
} from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount, sizeText } from "../../ui/format";
import { IconLoad, IconUnload } from "../../ui/icons";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import {
  type Comeback,
  canUnload,
  currentInstance,
  formatClockTime,
  isActive,
  isNotAvailable,
  lastAutoUnload,
  lastComeback,
  useFleet,
  useInstanceLog,
  useLoadModel,
  useModelSettings,
  useModels,
  useUnloadInstance,
} from "./fleet";
import { InstanceTicket } from "./InstanceTicket";
import { LaunchDetails } from "./LaunchDetails";
import styles from "./Serve.module.css";
import { SettingsPanel } from "./SettingsPanel";
import { fieldErrors, type StartOptions } from "./settings";
import { UnloadRules } from "./UnloadRules";

/**
 * The text of an error for a person. The message of these errors is a fixed
 * text of the workbench, or a text of the daemon for people. Any other error
 * shows the generic text.
 */
export function messageOf(t: Translate, error: unknown): string {
  if (
    error instanceof ApiError ||
    error instanceof NoAnswerError ||
    error instanceof UnexpectedAnswerError ||
    error instanceof NotSignedInError
  ) {
    return error.message;
  }
  return t("request.unknownError");
}

// A load that the daemon refused because another instance runs.
function isBusy(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeBusy;
}

// The unload of an instance that the daemon no longer knows needs no notice:
// the fleet query is refreshed when the unload settles.
function isGone(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeInstanceNotFound;
}

interface EngineLogProps {
  readonly lines: readonly string[];
  readonly reading: boolean;
  readonly failed: boolean;
  /** Reads the log again. The log of a ready instance sends no event, so the button does it. */
  readonly onReload?: () => void;
}

// The last lines of the engine log, or what the page knows about them.
function EngineLog({ lines, reading, failed, onReload }: EngineLogProps) {
  const t = useT();
  let body: ReactNode;
  if (reading) {
    body = <p className={styles.quiet}>{t("serve.log.reading")}</p>;
  } else if (failed) {
    body = <p className={styles.quiet}>{t("serve.log.failed")}</p>;
  } else if (lines.length === 0) {
    body = <p className={styles.quiet}>{t("serve.log.empty")}</p>;
  } else {
    body = (
      <>
        <pre className={styles.log} tabIndex={0} aria-label={t("serve.log.title")}>
          {lines.join("\n")}
        </pre>
        {onReload ? (
          <Button size="small" variant="quiet" onClick={() => void onReload()}>
            {t("action.reloadLog")}
          </Button>
        ) : null}
      </>
    );
  }
  return (
    <>
      <h3 className={styles.logTitle}>{t("serve.log.title")}</h3>
      {body}
    </>
  );
}

// The line that says what Spork unloaded by itself, and why.
function unloadedText(t: Translate, instance: Instance): string {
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

// The line that says which model Spork loaded again by itself, and why.
function comebackText(t: Translate, comeback: Comeback): string {
  const vars = { model: comeback.instance.model_name, time: formatClockTime(comeback.instance.started_at) ?? "" };
  return comeback.failed === null
    ? t("serve.comeback.other", vars)
    : t("serve.comeback.named", { ...vars, failed: comeback.failed.model_name });
}

/** The page that loads a model, shows the running one, and unloads it. */
export function Serve() {
  const t = useT();
  const models = useModels();
  const fleet = useFleet();
  const load = useLoadModel();
  const unload = useUnloadInstance();
  /** The instance that a Load of this page started: its ready notice shows on this page. */
  const [startedId, setStartedId] = useState<string | null>(null);
  /** The model whose Load runs now. */
  const [loadingModel, setLoadingModel] = useState<string | null>(null);
  /** The model whose settings panel is open. */
  const [settingsFor, setSettingsFor] = useState<Model | null>(null);
  const modelSettings = useModelSettings(settingsFor?.id ?? null);
  const emptyRef = useRef<HTMLDivElement>(null);
  const focusEmpty = useRef(false);

  const current = fleet.data ? currentInstance(fleet.data.instances) : null;
  const unloaded = fleet.data ? lastAutoUnload(fleet.data.instances) : null;
  const comeback = fleet.data ? lastComeback(fleet.data.instances) : null;
  const anyActive = fleet.data?.instances.some(isActive) ?? false;
  const fleetOff = fleet.isError && isNotAvailable(fleet.error);
  const modelsOff = fleetOff || (models.isError && isNotAvailable(models.error));
  // Called unconditionally: the log of a failed instance comes from its failure.
  const log = useInstanceLog(current === null || current.state === "failed" ? null : current.id);

  // When the ticket goes away after an unload, the focus would fall to the body.
  useEffect(() => {
    if (current === null && focusEmpty.current) {
      focusEmpty.current = false;
      emptyRef.current?.focus();
    }
  }, [current]);

  const onLoad = (model: Model, options?: StartOptions): void => {
    if (load.isPending) {
      return;
    }
    load.reset();
    unload.reset();
    setLoadingModel(model.id);
    load.mutate(options === undefined ? { model: model.id } : { model: model.id, options }, {
      onSuccess: (instance) => {
        setStartedId(instance.id);
        if (options !== undefined) {
          setSettingsFor(null);
        }
      },
      onSettled: () => setLoadingModel(null),
    });
  };

  const onOpenSettings = (model: Model): void => {
    load.reset();
    setSettingsFor(model);
  };

  const onUnload = (instance: Instance): void => {
    if (unload.isPending) {
      return;
    }
    unload.reset();
    focusEmpty.current = true;
    unload.mutate(instance.id);
  };

  let running: ReactNode;
  if (fleet.isPending) {
    running = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("serve.fleet.reading")}
      </p>
    );
  } else if (fleetOff) {
    running = (
      <Notice kind="info" title={t("serve.notAvailable.title")}>
        {t("serve.notAvailable.body")}
      </Notice>
    );
  } else if (fleet.isError) {
    running = (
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
  } else if (current === null) {
    running = (
      <div ref={emptyRef} tabIndex={-1}>
        <EmptyState title={t("serve.instance.empty")}>{t("serve.instance.hint")}</EmptyState>
      </div>
    );
  } else {
    const unloading = unload.isPending && unload.variables === current.id;
    const started = current.id === startedId;
    running = (
      <>
        <InstanceTicket instance={current}>
          {canUnload(current) ? (
            <Button
              icon={<IconUnload />}
              busy={current.state === "stopping" || unloading}
              onClick={() => onUnload(current)}
            >
              {t("action.unload")}
            </Button>
          ) : null}
          {current.state === "ready" ? <Link href="/chat">{t("action.openChat")}</Link> : null}
        </InstanceTicket>
        <LaunchDetails instance={current} />

        {current.state === "ready" && started ? (
          <Notice kind="success" live title={t("serve.ready.title")}>
            {t("serve.ready.body")}
          </Notice>
        ) : null}

        {current.state === "failed" ? (
          <>
            <Notice
              kind="failure"
              live={started}
              title={t(current.ready_at === null ? "serve.failed.load" : "serve.failed.exited")}
            >
              {current.failure?.message}
            </Notice>
            <EngineLog lines={current.failure?.log_tail ?? []} reading={false} failed={false} />
          </>
        ) : current.state === "stopped" && current.failure !== null ? (
          <Notice
            kind="caution"
            title={t(
              current.failure.code === FailureStopFailed ? "serve.stopFailed.title" : "serve.endedAway.title",
            )}
          >
            {current.failure.message}
          </Notice>
        ) : (
          <EngineLog
            lines={log.data?.lines ?? []}
            reading={log.isPending}
            failed={log.isError}
            onReload={() => void log.refetch()}
          />
        )}

        {unload.isError && !isGone(unload.error) ? (
          <Notice kind="failure" live title={t("serve.unloadFailed.title")} onDismiss={() => unload.reset()}>
            {messageOf(t, unload.error)}
          </Notice>
        ) : null}
      </>
    );
  }

  const list: Model[] = models.data?.models ?? [];
  let modelList: ReactNode;
  if (modelsOff) {
    modelList = <p className={styles.quiet}>{t("serve.notAvailable.short")}</p>;
  } else if (models.isPending) {
    modelList = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("serve.models.reading")}
      </p>
    );
  } else if (models.isError) {
    modelList = (
      <Notice
        kind="failure"
        title={t("serve.models.failed")}
        actions={
          <Button size="small" onClick={() => void models.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, models.error)}
      </Notice>
    );
  } else if (list.length === 0) {
    modelList = (
      <EmptyState title={t("serve.models.empty")} action={<Link href="/models">{t("action.openModels")}</Link>}>
        {t("serve.models.emptyHint")}
      </EmptyState>
    );
  } else {
    modelList = (
      <>
        {anyActive ? <p className={styles.quiet}>{t("serve.oneAtATime")}</p> : null}
        {load.isError && settingsFor === null ? (
          <Notice
            kind="failure"
            live
            onDismiss={() => load.reset()}
            title={t(isBusy(load.error) ? "serve.busy.title" : "serve.failed.load")}
          >
            {isBusy(load.error) ? t("serve.oneAtATime") : messageOf(t, load.error)}
          </Notice>
        ) : null}
        <Table caption={t("serve.models.caption")}>
          <THead>
            <TR>
              <TH>{t("serve.col.name")}</TH>
              <TH>{t("serve.col.engine")}</TH>
              <TH>{t("serve.col.format")}</TH>
              <TH numeric>{t("serve.col.size")}</TH>
              <TH numeric>{t("serve.col.context")}</TH>
              <TH>
                <span className="visually-hidden">{t("serve.col.action")}</span>
              </TH>
            </TR>
          </THead>
          <TBody>
            {list.map((model) => (
              <TR key={model.id}>
                <TD>
                  {model.name}
                  {model.demo ? (
                    <>
                      {" "}
                      <Badge>{t("serve.demo")}</Badge>
                    </>
                  ) : null}
                </TD>
                <TD>{model.engine}</TD>
                <TD>{model.format.toUpperCase()}</TD>
                <TD numeric>{sizeText(t, model.size_bytes) ?? t("reading.none")}</TD>
                <TD numeric>
                  {model.context_length > 0
                    ? t("serve.context.tokens", { amount: formatAmount(model.context_length) })
                    : t("reading.none")}
                </TD>
                <TD>
                  <span className={styles.actions}>
                    <Button
                      size="small"
                      variant="plain"
                      icon={<IconLoad />}
                      busy={loadingModel === model.id}
                      aria-label={t("serve.loadModel", { model: model.name })}
                      onClick={() => onLoad(model)}
                    >
                      {t("action.load")}
                    </Button>
                    <Button
                      size="small"
                      variant="quiet"
                      aria-label={t("serve.settings.openModel", { model: model.name })}
                      onClick={() => onOpenSettings(model)}
                    >
                      {t("serve.settings.open")}
                    </Button>
                  </span>
                </TD>
              </TR>
            ))}
          </TBody>
        </Table>
        {settingsFor !== null ? (
          <SettingsPanel
            model={settingsFor}
            settings={modelSettings.data}
            readError={modelSettings.isError ? messageOf(t, modelSettings.error) : null}
            busy={load.isPending}
            problems={fieldErrors(load.error)}
            loadMessage={
              load.isError ? (isBusy(load.error) ? t("serve.oneAtATime") : messageOf(t, load.error)) : null
            }
            describeError={(error) => messageOf(t, error)}
            onLoad={(options) => onLoad(settingsFor, options)}
            onClose={() => setSettingsFor(null)}
          />
        ) : null}
      </>
    );
  }

  return (
    <div className={styles.serve}>
      <Section title={t("serve.instance.title")}>
        {comeback !== null ? <p className={styles.quiet}>{comebackText(t, comeback)}</p> : null}
        {unloaded !== null ? <p className={styles.quiet}>{unloadedText(t, unloaded)}</p> : null}
        {running}
        {fleet.isSuccess ? <UnloadRules instance={current !== null && isActive(current) ? current : null} /> : null}
      </Section>
      <Section title={t("serve.models.title")}>{modelList}</Section>
    </div>
  );
}
