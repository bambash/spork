import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";

import { ApiError } from "../../api/errors";
import {
  CodeInstanceNotFound,
  EngineStateWorking,
  FailureStopFailed,
  type Instance,
  type Model,
  StopReasonIdle,
  StopReasonSwap,
} from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount } from "../../ui/format";
import { IconUnload } from "../../ui/icons";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { useEngines } from "../engines/engineData";
import {
  type Comeback,
  canUnload,
  currentInstance,
  formatClockTime,
  isActive,
  isDraft,
  isNotAvailable,
  lastAutoUnload,
  lastComeback,
  useFleet,
  useFleetPolicy,
  useInstanceLog,
  useModels,
  useUnloadInstance,
  withoutDrafts,
} from "./fleet";
import { adviceOf } from "./advice";
import { FailureAdvice } from "./FailureAdvice";
import { FIT_DEBOUNCE_MS, labelsOf, optionsKeyOf, useDebounced, useEngineChecks, useFitList, useModelFit } from "./fit";
import { FitPanel } from "./FitPanel";
import { InstanceTicket } from "./InstanceTicket";
import { LaunchDetails } from "./LaunchDetails";
import { ModelFactsPanel } from "./ModelFacts";
import { ModelList } from "./ModelList";
import { messageOf } from "./messages";
import { useModelRows } from "./openRows";
import styles from "./Serve.module.css";
import { LaunchSettings } from "./SettingsPanel";
import { fieldErrors, type StartOptions } from "./settings";
import { UnloadRules } from "./UnloadRules";

// The page of the list of models keeps its import path: other pages take messageOf from here.
export { messageOf } from "./messages";

/** The settings of the open row whose fit the page asks for: the model, and the options as text (see optionsKeyOf). */
interface FitDraft {
  readonly id: string;
  readonly key: string;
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
  /** The indexes of the lines that are expected at the start of the engine. They are dimmed. */
  readonly harmless?: readonly number[];
}

// The last lines of the engine log, or what the page knows about them.
function EngineLog({ lines, reading, failed, onReload, harmless = [] }: EngineLogProps) {
  const t = useT();
  const noteId = useId();
  let body: ReactNode;
  if (reading) {
    body = <p className={styles.quiet}>{t("serve.log.reading")}</p>;
  } else if (failed) {
    body = <p className={styles.quiet}>{t("serve.log.failed")}</p>;
  } else if (lines.length === 0) {
    body = <p className={styles.quiet}>{t("serve.log.empty")}</p>;
  } else {
    // Only an index that names a line of this log dims a line.
    const quiet = new Set(harmless.filter((index) => index >= 0 && index < lines.length));
    body = (
      <>
        <pre
          className={styles.log}
          tabIndex={0}
          aria-label={t("serve.log.title")}
          aria-describedby={quiet.size > 0 ? noteId : undefined}
        >
          {lines.map((line, index) => (
            <span key={index} className={quiet.has(index) ? styles.dimmed : undefined}>
              {index > 0 ? "\n" : ""}
              {line}
            </span>
          ))}
        </pre>
        {quiet.size > 0 ? (
          <p id={noteId} className={styles.quiet}>
            {t("serve.failed.harmless")}
          </p>
        ) : null}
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
  const unload = useUnloadInstance();
  // A draft model does not load alone, so the list, the fit reads and Load again leave it out.
  // The list keeps its identity between renders: useModelRows compares it to the last one.
  const servable = useMemo(
    () => (models.data === undefined ? undefined : withoutDrafts(models.data.models)),
    [models.data],
  );
  const rows = useModelRows(servable);
  const { load, failedModel, loadText, loadTitle, modelSettings, openId, loadingModel } = rows;
  /** The instance that a Load of this page started: its ready notice shows on this page. */
  const [startedId, setStartedId] = useState<string | null>(null);
  /** The name of the model whose load started last, for the polite announcement. */
  const [announced, setAnnounced] = useState<string | null>(null);
  const emptyRef = useRef<HTMLDivElement>(null);
  const focusEmpty = useRef(false);
  /** The model whose settings a failure opened: its first control takes the focus when the panel mounts. */
  const pendingSettings = useRef<string | null>(null);
  const settingsRef = useRef<HTMLDivElement | null>(null);

  const current = fleet.data ? currentInstance(fleet.data.instances) : null;
  // The model of the failed instance, when the list holds it. The list may still be read.
  const listed = current?.state === "failed" ? servable?.find((m) => m.id === current.model) : undefined;
  const unloaded = fleet.data ? lastAutoUnload(fleet.data.instances) : null;
  const comeback = fleet.data ? lastComeback(fleet.data.instances) : null;
  const anyActive = fleet.data?.instances.some(isActive) ?? false;
  const engines = useEngines();
  // A rule that could not be read is a problem: it opens the section that holds it.
  const policy = useFleetPolicy();
  const policyFailed = policy.isError && !isNotAvailable(policy.error);
  const fleetOff = fleet.isError && isNotAvailable(fleet.error);
  const modelsOff = fleetOff || (models.isError && isNotAvailable(models.error));
  // Called unconditionally: the log of a failed instance comes from its failure.
  const log = useInstanceLog(current === null || current.state === "failed" ? null : current.id);

  // The fit of the models: the labels of the list, and the verdict of the open row. The form
  // reports its settings; the verdict asks for them after the pause that FIT_DEBOUNCE_MS sets.
  const [fitDraft, setFitDraft] = useState<FitDraft | null>(null);
  const fitRequest = useMemo(() => (fitDraft !== null && fitDraft.id === openId ? fitDraft : null), [fitDraft, openId]);
  const shownRequest = useDebounced(fitRequest, FIT_DEBOUNCE_MS);
  const fitList = useFitList(
    servable?.map((model) => model.id),
    anyActive,
  );
  useEngineChecks(servable, fitList.data);
  const fitModel = useModelFit(
    shownRequest?.id ?? null,
    shownRequest?.key ?? null,
    modelSettings.data !== undefined,
  );
  const fitLabels = useMemo(() => labelsOf(fitList.data), [fitList.data]);
  // The header of the open row shows the verdict of its settings once it has loaded. While an answer for
  // other settings is on show (placeholder data), the header shows no label: that answer is not for the form.
  const openLabel =
    fitModel.data !== undefined && fitModel.data.model === openId ? (fitModel.data.verdict?.label ?? null) : null;
  const fitOf = (model: Model): string | null => {
    if (model.id !== openId) {
      return fitLabels.get(model.id) ?? null;
    }
    if (fitModel.isPlaceholderData) {
      return null;
    }
    return openLabel ?? fitLabels.get(model.id) ?? null;
  };
  const reportFit = (id: string, options: StartOptions | null, changed: boolean): void => {
    const key = optionsKeyOf(options, changed);
    setFitDraft(key === null ? null : { id, key });
  };

  // When the ticket goes away after an unload, the focus would fall to the body.
  useEffect(() => {
    if (current === null && focusEmpty.current) {
      focusEmpty.current = false;
      emptyRef.current?.focus();
    }
  }, [current]);

  const onLoad = (model: Model, options: StartOptions | undefined): void => {
    if (load.isPending) {
      return;
    }
    unload.reset();
    setAnnounced(null);
    rows.onLoad(model, options, (instance) => {
      setStartedId(instance.id);
      setAnnounced(model.name);
    });
  };

  // The first control of the settings panel takes the focus.
  const focusSettings = (): void => {
    settingsRef.current?.querySelector<HTMLElement>("input, select, textarea, button")?.focus();
  };

  const onOpenSettings = (model: Model): void => {
    if (openId === model.id) {
      focusSettings();
      return;
    }
    // The panel mounts when its row opens, and the ref below moves the focus into it then.
    pendingSettings.current = model.id;
    rows.open(model);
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

        {/* An action needs the model in the list. Without it, the action is absent. */}
        {current.state === "failed" ? (
          <FailureAdvice
            instance={current}
            live={started}
            primary={openId === null}
            loadPending={load.isPending}
            onLoadAgain={listed === undefined ? undefined : () => onLoad(listed, undefined)}
            onOpenSettings={listed === undefined ? undefined : () => onOpenSettings(listed)}
            log={
              <EngineLog
                lines={current.failure?.log_tail ?? []}
                reading={false}
                failed={false}
                harmless={adviceOf(current)?.harmless_lines ?? []}
              />
            }
          />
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

  const list: Model[] = servable ?? [];
  // A file of an unknown type is no draft, so it is not counted here.
  const drafts = (models.data?.models ?? []).filter(isDraft).length;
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
  } else if (list.length === 0 && drafts > 0) {
    modelList = (
      <EmptyState title={t("serve.models.empty")} action={<Link href="/models">{t("action.openModels")}</Link>}>
        {t("serve.models.onlyDrafts")}
      </EmptyState>
    );
  } else if (list.length === 0) {
    // One next step: an engine when none works, else a model to download or add.
    const noEngine = engines.data !== undefined && !engines.data.engines.some((e) => e.state === EngineStateWorking);
    modelList = noEngine ? (
      <EmptyState title={t("serve.models.empty")} action={<Link href="/engines">{t("action.openEngines")}</Link>}>
        {t("serve.models.noEngine")}
      </EmptyState>
    ) : (
      <EmptyState title={t("serve.models.empty")} action={<Link href="/discover">{t("action.findModel")}</Link>}>
        {t("serve.models.noModel")}
      </EmptyState>
    );
  } else {
    modelList = (
      <>
        {anyActive ? <p className={styles.quiet}>{t("serve.oneAtATime")}</p> : null}
        {load.isError && failedModel !== openId ? (
          <Notice kind="failure" live onDismiss={() => load.reset()} title={loadTitle}>
            {loadText}
          </Notice>
        ) : null}
        <p className="visually-hidden" aria-live="polite">
          {announced === null ? "" : t("models.loadStarted", { model: announced })}
        </p>
        <ModelList
          models={list}
          instances={fleet.data?.instances ?? []}
          openId={openId}
          label={t("serve.models.caption")}
          onToggle={rows.onToggle}
          onClose={rows.close}
          fitOf={fitOf}
          renderBody={(model) => (
            <div
              ref={(el) => {
                settingsRef.current = el;
                if (el !== null && pendingSettings.current === model.id) {
                  pendingSettings.current = null;
                  focusSettings();
                }
              }}
            >
              <LaunchSettings
                settings={modelSettings.data}
                readError={modelSettings.isError ? messageOf(t, modelSettings.error) : null}
                busy={loadingModel === model.id}
                locked={load.isPending && loadingModel !== model.id}
                problems={failedModel === model.id ? fieldErrors(load.error) : {}}
                loadMessage={failedModel === model.id ? loadText : null}
                loadTitle={loadTitle}
                describeError={(error) => messageOf(t, error)}
                onLoad={(options, changed) => (changed ? onLoad(model, options) : onLoad(model, undefined))}
                onDraftChange={(options, changed) => reportFit(model.id, options, changed)}
                fit={
                  <FitPanel
                    model={model.id}
                    answer={fitModel.data}
                    busy={fitModel.isFetching || fitModel.isPlaceholderData}
                    checking={fitModel.isPlaceholderData}
                  />
                }
              />
              <div className={styles.factsPart}>
                <ModelFactsPanel model={model.id} describeError={(error) => messageOf(t, error)} />
              </div>
            </div>
          )}
        />
        {drafts > 0 ? (
          <p className={styles.quiet}>
            {t("serve.models.drafts", { count: formatAmount(drafts) })} <Link href="/models">{t("action.openModels")}</Link>
          </p>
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
        {fleet.isSuccess ? (
          <Disclosure label={t("serve.rules.title")} problems={policyFailed ? 1 : 0}>
            <UnloadRules instance={current !== null && isActive(current) ? current : null} />
          </Disclosure>
        ) : null}
      </Section>
      <Section title={t("serve.models.title")}>{modelList}</Section>
    </div>
  );
}
