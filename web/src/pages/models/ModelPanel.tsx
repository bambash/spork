import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import { ApiError } from "../../api/errors";
import { InstanceLoading, InstanceQueued, InstanceStarting, type FitAnswer, type Instance, type Model } from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { FailureAdvice } from "../serve/FailureAdvice";
import { FitPanel } from "../serve/FitPanel";
import { ModelFactsPanel } from "../serve/ModelFacts";
import { canLoad, useModelSettings } from "../serve/fleet";
import { messageOf } from "../serve/messages";
import { refusalText, isBusy } from "../serve/refusal";
import { LaunchSettings } from "../serve/SettingsPanel";
import { fieldErrors, type StartOptions } from "../serve/settings";
import { adviceOf } from "../serve/advice";
import { EngineLog } from "./EngineLog";
import { replacedNoteOf, type LoadFailure, type ModelLoad } from "../serve/swap";
import type { PanelView } from "./ModelTable";
import styles from "./ModelPanel.module.css";

/**
 * The view that a panel of a model shows. The failure view shows only while the model has a failed
 * instance to explain; otherwise the settings show. The page uses the same rule, so the reason of a
 * failed load is shown in one place only.
 */
export function shownView(view: PanelView, failed: Instance | null): PanelView {
  return view === "failure" && failed !== null ? "failure" : "settings";
}

// The states of a load that another replacement or a model still holds. A second load waits for them.
const HOLDING_STATES: readonly string[] = [InstanceQueued, InstanceStarting, InstanceLoading];

/**
 * The title and the text of a refused load: the reason of the daemon. A refusal leaves the loaded model as it was.
 * The instances name the other load when the daemon refuses for it.
 */
export function failureText(
  t: Translate,
  failed: LoadFailure,
  instances: readonly Instance[] = [],
): { readonly title: string; readonly body: string } {
  // An older daemon refuses the unknown field "replace" before it reads the rest of the request.
  // It starts nothing, and the page unloads nothing: the person unloads by hand.
  const olderDaemon =
    failed.replaced &&
    failed.error instanceof ApiError &&
    failed.error.status === 400 &&
    failed.error.code === "invalid_json" &&
    failed.error.detail["field"] === "replace";
  if (olderDaemon) {
    return { title: t("serve.failed.load"), body: t("models.load.olderDaemon") };
  }
  if (isBusy(failed.error)) {
    const id = failed.error instanceof ApiError ? failed.error.detail["instance"] : undefined;
    const other = instances.find((instance) => instance.id === id);
    if (other !== undefined && HOLDING_STATES.includes(other.state)) {
      return { title: t("serve.busy.title"), body: t("models.load.busyLoading", { model: other.model_name }) };
    }
  }
  const busy = isBusy(failed.error);
  const reason = busy ? t("serve.oneAtATime") : refusalText(t, failed.error);
  const title = t(busy ? "serve.busy.title" : failed.sentOptions ? "serve.settings.loadFailed" : "serve.failed.load");
  return { title, body: reason };
}

/** Props of the panel of one model. */
export interface ModelPanelProps {
  /** The model of the panel. A panel of another model has a new key, so its unsaved edits go. */
  readonly model: Model;
  /** The view that the panel shows. */
  readonly view: PanelView;
  /** Shows another view of the panel. */
  readonly onView: (view: PanelView) => void;
  /** Closes the panel. The focus goes back to the button that opened it. */
  readonly onClose: () => void;
  /** The newest instance of the model when it failed, or null. */
  readonly failed: Instance | null;
  /** The load of the rows: its pending and failed load. */
  readonly load: ModelLoad;
  /** The instances of the fleet now. A note about the replaced model is read from them. */
  readonly instances: readonly Instance[];
  /** True while a load of another model is queued, starting, loading or stopping. */
  readonly locked: boolean;
  /** Starts the load of this model. options is undefined for a load that names no settings. */
  readonly onLoad: (options: StartOptions | undefined) => void;
  /** The fit verdict of the page for this model, or undefined. */
  readonly fit: FitAnswer | undefined;
  /** True while a newer verdict is on its way. */
  readonly fitBusy: boolean;
  /** True while the verdict on show is for other settings than the form has. */
  readonly fitChecking: boolean;
  /** Reports the values of the form. See LaunchSettings. */
  readonly onDraftChange: (options: StartOptions | null, changed: boolean) => void;
}

/**
 * The panel of one model: its files, its launch settings with the fit, its
 * facts, or the advice of a failed load. It takes the focus on its heading
 * when it opens, and Escape or Close gives the focus back to the row.
 */
export function ModelPanel({
  model,
  view,
  onView,
  onClose,
  failed,
  load,
  instances,
  locked,
  onLoad,
  fit,
  fitBusy,
  fitChecking,
  onDraftChange,
}: ModelPanelProps) {
  const t = useT();
  const headingId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const section = useRef<HTMLElement>(null);
  // The button that opened the panel holds the focus until the panel takes it.
  const [opener] = useState<HTMLElement | null>(() =>
    document.activeElement instanceof HTMLElement ? document.activeElement : null,
  );
  const settings = useModelSettings(canLoad(model) ? model.id : null);
  const loading = load.pending?.model === model.id;
  const failedHere = load.failed !== null && load.failed.model === model.id;
  const failure = failedHere && load.failed !== null ? failureText(t, load.failed, instances) : null;
  const loadText = failure?.body ?? null;
  const loadTitle = failure?.title;

  // The heading takes the focus when the panel opens and when its view changes, because the control that
  // changed the view may leave the panel: Open launch settings in a failure view. The panel scrolls to its
  // top, so the heading and as much of the panel as fits show. The scroll is instant.
  useEffect(() => {
    const element = heading.current;
    if (element === null) {
      return;
    }
    element.focus({ preventScroll: true });
    const panel = section.current;
    if (panel !== null && typeof panel.scrollIntoView === "function") {
      panel.scrollIntoView({ block: "start", behavior: "auto" });
    }
  }, [view]);

  const close = (): void => {
    onClose();
    if (opener?.isConnected) {
      opener.focus();
    }
  };

  // Escape closes the panel from its heading or from Close, never from a field.
  const onKeyDown = (event: KeyboardEvent<HTMLElement>): void => {
    if (event.key !== "Escape" || event.defaultPrevented) {
      return;
    }
    const target = event.target as Element;
    if (target === heading.current || target.matches("[data-panel-close]")) {
      event.preventDefault();
      close();
    }
  };

  const files = (
    <>
      <p className={styles.where}>
        <span>{t("models.path.label")}</span>
        <span className={styles.path}>{model.path !== "" ? model.path : t("models.path.none")}</span>
      </p>
      {model.general_type !== undefined && model.general_type !== "" ? (
        <p className={styles.where}>
          <span>{t("models.other.type")}</span>
          <span className={styles.path}>{model.general_type}</span>
        </p>
      ) : null}
    </>
  );

  let body: ReactNode;
  if (!canLoad(model)) {
    body = files;
  } else if (failed !== null && shownView(view, failed) === "failure") {
    body = (
      <>
        {files}
        {failed.replaces && replacedNoteOf(t, failed.replaces, instances) !== null ? (
          <p>{replacedNoteOf(t, failed.replaces, instances)}</p>
        ) : null}
        <FailureAdvice
          instance={failed}
          live={false}
          primary
          loadPending={load.pending !== null}
          onLoadAgain={() => onLoad(undefined)}
          onOpenSettings={() => onView("settings")}
          onModelsPage
          log={
            <EngineLog
              lines={failed.failure?.log_tail ?? []}
              reading={false}
              failed={false}
              harmless={adviceOf(failed)?.harmless_lines ?? []}
            />
          }
        />
      </>
    );
  } else {
    body = (
      <>
        {files}
        <LaunchSettings
          settings={settings.data}
          readError={settings.isError ? messageOf(t, settings.error) : null}
          busy={loading}
          locked={locked}
          lockedText={t("models.load.locked")}
          problems={failedHere ? fieldErrors(load.failed?.error) : {}}
          loadMessage={loadText}
          loadTitle={loadTitle}
          describeError={(error) => messageOf(t, error)}
          onLoad={(options, changed) => onLoad(changed ? options : undefined)}
          onDraftChange={onDraftChange}
          fit={<FitPanel model={model.id} answer={fit} busy={fitBusy} checking={fitChecking} />}
        />
        <div className={styles.factsPart}>
          <ModelFactsPanel model={model.id} describeError={(error) => messageOf(t, error)} />
        </div>
      </>
    );
  }

  return (
    <section
      ref={section}
      data-model-panel={model.id}
      className={styles.panel}
      aria-labelledby={headingId}
      onKeyDown={onKeyDown}
    >
      <div className={styles.head}>
        <h2 id={headingId} ref={heading} tabIndex={-1} className={styles.title}>
          {view === "failure" && failed !== null ? t("models.panel.failure", { model: model.name }) : model.name}
        </h2>
        <Button size="small" variant="quiet" data-panel-close="" onClick={close}>
          {t("action.close")}
        </Button>
      </div>
      {body}
    </section>
  );
}
