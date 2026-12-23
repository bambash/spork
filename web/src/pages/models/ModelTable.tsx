import { Fragment, useEffect, useRef, type ReactNode } from "react";

import { FailureStopFailed, type HubDownload, type Instance, type Model } from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Badge, Status, type StatusTone } from "../../ui/Badge";
import { Button, IconButton } from "../../ui/Button";
import { cx } from "../../ui/cx";
import { formatAmount, sizeText } from "../../ui/format";
import { IconLoad, IconSliders, IconStar, IconUnload } from "../../ui/icons";
import { Menu, type MenuItem } from "../../ui/Menu";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { labelWord } from "../serve/fit";
import { canLoad, isActive, isDraft, isOther } from "../serve/fleet";
import { stateView } from "../serve/InstanceTicket";
import type { LoadInput, ModelLoad } from "../serve/swap";
import { DownloadRow } from "./DownloadRow";
import { faultWord } from "./engineFault";
import { RowProgress } from "./RowProgress";
import { rowFacts, rowStateOf, stateText, type RowState } from "./rows";
import styles from "./ModelTable.module.css";

/**
 * The time in milliseconds after a Cancel, or after the row changes from Cancel to Unload, in which a press on
 * Unload does nothing. The second press of a double click lands on the button that the first press turned into
 * Unload. A desktop double click is about 500 ms, the same as the Stop of the Chat page. A press after it unloads.
 */
const CANCEL_DOUBLE_PRESS_MS = 500;

/** The panel that a row opens: the launch settings, the files, or the reason of a failed load. */
export type PanelView = "settings" | "files" | "failure";

/** Props of the table of models. It draws the rows and calls back; it holds no query. */
export interface ModelTableProps {
  /** The models in the order of the rows. */
  readonly models: readonly Model[];
  /** The instances of the fleet, newest first. */
  readonly instances: readonly Instance[];
  /** The load of a model: its running load. */
  readonly load: ModelLoad;
  /** The fit label of a model, or null. */
  readonly fitOf: (model: Model) => string | null;
  /** The name of an engine, or its ID when the name is not known. */
  readonly engineName: (id: string) => string;
  /** The ID of the model whose panel is open, or null. */
  readonly openId: string | null;
  /** Whether the row offers Delete in its menu. */
  readonly deletable: (model: Model) => boolean;
  /** Loads the model with the settings that the daemon keeps. */
  readonly onLoad: (model: Model) => void;
  /** Unloads the instance. The page asks first when requests run. */
  readonly onUnload: (instance: Instance) => void;
  /** Opens the panel of a model at one of its views. */
  readonly onPanel: (model: Model, view: PanelView) => void;
  /** Opens the delete of a model. */
  readonly onDelete: (model: Model) => void;
  /** The IDs of the favorite models. */
  readonly favorites: ReadonlySet<string>;
  /** Adds or removes a model from the favorites. */
  readonly onFavorite: (id: string) => void;
  /** The downloads that show as rows, after the models. */
  readonly downloads: readonly HubDownload[];
  /** Asks to cancel a download. The page asks the person first, outside the table. */
  readonly onCancelDownload: (job: HubDownload) => void;
}

// The button of a load is primary, unless the model will not fit. While a model is loaded, the Load of the
// other rows is plain too: the loaded row and its Unload are the one primary-looking place of the page.
function loadVariant(fit: string | null, anotherLoaded: boolean): "primary" | "plain" {
  return fit === "will_not_fit" || anotherLoaded ? "plain" : "primary";
}

// A stuck instance whose load failed keeps the cause: See why reads it. A stop that failed has no cause of the load.
export function hasLoadFailure(instance: Instance | null): boolean {
  return instance !== null && instance.failure !== null && instance.failure.code !== FailureStopFailed;
}

// The tone of the word of a row's state.
function toneOf(state: RowState): StatusTone {
  if (state.kind === "loaded") {
    return faultWord(state.instance) === null ? "good" : "caution";
  }
  if (state.kind === "notConfirmed") {
    return "caution";
  }
  if (state.kind === "failed") {
    return "failure";
  }
  return state.instance === null ? "neutral" : (stateView[state.instance.state]?.tone ?? "neutral");
}

// The line of the requests that a loaded model answers now.
function answeringText(t: Translate, count: number): string {
  return count === 1 ? t("instance.answering.one") : t("instance.answering.other", { count: formatAmount(count) });
}

interface ModelRowProps {
  readonly model: Model;
  readonly instances: readonly Instance[];
  readonly pending: LoadInput | null;
  readonly fit: string | null;
  readonly engine: string;
  readonly open: boolean;
  readonly deletable: (model: Model) => boolean;
  readonly onLoad: (model: Model) => void;
  readonly onUnload: (instance: Instance) => void;
  readonly onPanel: (model: Model, view: PanelView) => void;
  readonly onDelete: (model: Model) => void;
  /** Cancels the queued load with this instance ID. */
  readonly onCancel: (id: string) => void;
  readonly favorite: boolean;
  /** Toggles the favorite. focused says whether the star had the focus when it was pressed. */
  readonly onFavorite: (id: string, focused: boolean) => void;
}

// One model: its star, its name and facts, its state, fit, size, engine and actions.
function ModelRow({
  model,
  instances,
  pending,
  fit,
  engine,
  open,
  deletable,
  onLoad,
  onUnload,
  onPanel,
  onDelete,
  onCancel,
  favorite,
  onFavorite,
}: ModelRowProps) {
  const t = useT();
  const state = rowStateOf(model, instances, pending);
  // When the last Cancel was pressed, or the row changed from Cancel to Unload, from Date.now(), or null.
  const cancelMoment = useRef<number | null>(null);
  const shownAction = useRef(state.action);
  useEffect(() => {
    if (shownAction.current === "cancel" && state.action === "unload") {
      cancelMoment.current = Date.now();
    }
    shownAction.current = state.action;
  }, [state.action]);
  const instance = state.instance;
  const draft = isDraft(model);
  const other = isOther(model);
  const loadable = canLoad(model);
  const facts = rowFacts(t, model, instance);

  let main: ReactNode = null;
  if (state.action === "load") {
    main = (
      <Button
        variant={loadVariant(fit, instances.some(isActive))}
        icon={<IconLoad />}
        busy={state.busy}
        disabled={state.locked}
        aria-label={t("models.row.load", { model: model.name })}
        onClick={() => onLoad(model)}
      >
        {t("action.load")}
      </Button>
    );
  } else if (state.action === "unload" && instance !== null) {
    main = (
      <Button
        icon={<IconUnload />}
        busy={state.busy}
        aria-label={t("models.row.unload", { model: model.name })}
        onKeyDown={(event) => {
          // A held key sends a repeat, and a repeat never unloads.
          if (event.repeat) {
            event.preventDefault();
          }
        }}
        onClick={() => {
          // A press that belongs to the same double press as a Cancel never unloads.
          const recent = cancelMoment.current !== null && Date.now() - cancelMoment.current < CANCEL_DOUBLE_PRESS_MS;
          if (!recent) {
            onUnload(instance);
          }
        }}
      >
        {t("action.unload")}
      </Button>
    );
  } else if (state.action === "wait") {
    // The same button as the load, busy and not off: it keeps the focus while the unload runs.
    main = (
      <Button
        variant={loadVariant(fit, instances.some(isActive))}
        icon={<IconLoad />}
        busy
        aria-disabled="true"
        aria-label={t("models.row.load", { model: model.name })}
      >
        {t("action.load")}
      </Button>
    );
  } else if (state.action === "cancel") {
    main = (
      <Button
        aria-label={t("models.row.cancel", { model: model.name })}
        onClick={() => {
          cancelMoment.current = Date.now();
          if (instance !== null) {
            onCancel(instance.id);
          }
        }}
      >
        {t("action.cancel")}
      </Button>
    );
  }

  const items: MenuItem[] = deletable(model)
    ? [{ id: "delete", label: t("models.delete"), onSelect: () => onDelete(model) }]
    : [];

  return (
    <TR data-model={model.id} className={cx(styles.row, state.kind === "loaded" && styles.loaded)}>
      <TD className={styles.favorite}>
        <IconButton
          label={t("models.favorite.named", { model: model.name })}
          variant="quiet"
          size="small"
          aria-pressed={favorite}
          data-favorite={model.id}
          className={cx(styles.star, favorite && styles.starOn)}
          onClick={(event) => onFavorite(model.id, document.activeElement === event.currentTarget)}
        >
          <IconStar size={18} />
        </IconButton>
      </TD>
      <TH scope="row" className={styles.name}>
        <span className={styles.nameText}>{model.name}</span>
        <span className={styles.facts}>
          {facts.map((part, index) => (
            <Fragment key={index}>
              {index > 0 ? (
                <span className={styles.separator} aria-hidden="true">
                  ·
                </span>
              ) : null}
              <span>{part}</span>
            </Fragment>
          ))}
          {instance !== null && (state.kind === "loaded" || state.kind === "progress") && state.replies > 0 ? (
            <span className={styles.answering}>{answeringText(t, state.replies)}</span>
          ) : null}
          {/* The badges share the line of the facts, and wrap with them only when the row is narrow. */}
          {model.demo ? <Badge>{t("serve.demo")}</Badge> : null}
          {draft ? <Badge>{t("models.draft.badge")}</Badge> : null}
          {other ? <Badge>{t("models.other.badge")}</Badge> : null}
        </span>
        {draft ? <span className={styles.note}>{t("models.draft.note")}</span> : null}
        {other ? <span className={styles.note}>{t("models.other.note")}</span> : null}
      </TH>
      <TD className={styles.state}>
        <span className={styles.stateRow}>
          <Status tone={toneOf(state)}>{stateText(t, state)}</Status>
          {state.kind === "failed" || (state.kind === "notConfirmed" && hasLoadFailure(instance)) ? (
            <Button
              size="small"
              variant="quiet"
              aria-label={t("models.row.why.named", { model: model.name })}
              onClick={() => onPanel(model, "failure")}
            >
              {t("models.row.why")}
            </Button>
          ) : null}
        </span>
        {instance !== null && stateView[instance.state]?.loads === true ? (
          <RowProgress label={t("ticket.progress")} value={instance.progress} />
        ) : null}
      </TD>
      <TD className={styles.fit}>{fit === null ? "" : labelWord(t, fit)}</TD>
      <TD numeric>
        {sizeText(t, model.size_bytes) ?? t("reading.none")}
      </TD>
      <TD className={styles.engine}>{engine}</TD>
      <TD className={styles.actions}>
        <div className={styles.actionRow}>
          {main}
          {loadable ? (
            <IconButton
              label={t("models.row.settings", { model: model.name })}
              variant="quiet"
              size="small"
              aria-expanded={open}
              onClick={() => onPanel(model, "settings")}
            >
              <IconSliders size={18} />
            </IconButton>
          ) : (
            <Button
              size="small"
              variant="quiet"
              aria-label={t("models.row.files", { model: model.name })}
              aria-expanded={open}
              onClick={() => onPanel(model, "files")}
            >
              {t("models.path.label")}
            </Button>
          )}
          {items.length > 0 ? <Menu label={t("models.row.actions", { model: model.name })} items={items} /> : null}
        </div>
      </TD>
    </TR>
  );
}

/**
 * The table of models: one row for each model, with its state and its one
 * main button. Each row has a settings button that opens the panel below the table.
 */
export function ModelTable({
  models,
  instances,
  load,
  fitOf,
  engineName,
  openId,
  deletable,
  onLoad,
  onUnload,
  onPanel,
  onDelete,
  favorites,
  onFavorite,
  downloads,
  onCancelDownload,
}: ModelTableProps) {
  const t = useT();
  // A star that the person pressed keeps the focus. The row moves with its favorite, so the focus
  // goes back to the star of that model once the list is drawn in its new place.
  const starFocus = useRef<string | null>(null);
  useEffect(() => {
    const id = starFocus.current;
    if (id === null) {
      return;
    }
    starFocus.current = null;
    const stars = Array.from(document.querySelectorAll<HTMLButtonElement>("button[data-favorite]"));
    stars.find((star) => star.dataset["favorite"] === id)?.focus();
  });
  const onStar = (id: string, focused: boolean): void => {
    starFocus.current = focused ? id : null;
    onFavorite(id);
  };
  return (
    <Table caption={t("models.list.caption")} stack className={styles.table}>
      <THead>
        <TR>
          <TH>{t("models.col.favorite")}</TH>
          <TH>{t("models.col.name")}</TH>
          <TH>{t("models.col.state")}</TH>
          <TH>{t("models.col.fit")}</TH>
          <TH numeric>{t("models.col.size")}</TH>
          <TH>{t("models.col.engine")}</TH>
          <TH>{t("models.col.action")}</TH>
        </TR>
      </THead>
      <TBody>
        {models.map((model) => (
          <ModelRow
            key={model.id}
            model={model}
            instances={instances}
            pending={load.pending}
            fit={fitOf(model)}
            engine={engineName(model.engine)}
            open={model.id === openId}
            deletable={deletable}
            onLoad={onLoad}
            onUnload={onUnload}
            onPanel={onPanel}
            onDelete={onDelete}
            onCancel={load.cancel}
            favorite={favorites.has(model.id)}
            onFavorite={onStar}
          />
        ))}
        {downloads.map((job) => (
          <DownloadRow key={job.id} job={job} onCancel={onCancelDownload} />
        ))}
      </TBody>
    </Table>
  );
}
