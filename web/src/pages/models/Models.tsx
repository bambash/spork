import { useDeferredValue, useMemo, useState, type ReactNode } from "react";

import { ApiError } from "../../api/errors";
import { CodeBusy, type Model } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount, sizeText } from "../../ui/format";
import { IconLoad } from "../../ui/icons";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Select } from "../../ui/Select";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { TextField } from "../../ui/TextField";
import { isActive, isNotAvailable, useFleet, useLoadModel, useModelSettings, useModels } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { SettingsPanel } from "../serve/SettingsPanel";
import { fieldErrors, type StartOptions } from "../serve/settings";
import { DeleteDialog, NoDeleteHint, RemainingPaths } from "./DeleteModel";
import { Folders } from "./Folders";
import { PrepSection } from "./prep/PrepSection";
import { StorageView } from "./StorageView";
import {
  ALL,
  NO_FILTER,
  deleteRefusalKey,
  distinct,
  filterModels,
  formatLabel,
  inManagedFolder,
  isIncompleteDelete,
  isLoaded,
  noDeleteReason,
  storageByFormat,
  useDeleteModel,
  useModelFolders,
  type ModelFilter,
} from "./library";
import styles from "./Models.module.css";

// A load that the daemon refused because another instance runs.
function isBusy(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeBusy;
}

/** The number of models and their size on the disk, for each format. */
function StorageTable({ models }: { readonly models: readonly Model[] }) {
  const t = useT();
  const summary = storageByFormat(models);
  return (
    <Table caption={t("models.storage.caption")}>
      <THead>
        <TR>
          <TH>{t("models.col.format")}</TH>
          <TH numeric>{t("models.storage.count")}</TH>
          <TH numeric>{t("models.col.size")}</TH>
        </TR>
      </THead>
      <TBody>
        {summary.rows.map((row) => (
          <TR key={row.format}>
            <TD>{formatLabel(row.format)}</TD>
            <TD numeric>{formatAmount(row.count)}</TD>
            <TD numeric>{sizeText(t, row.bytes) ?? t("reading.none")}</TD>
          </TR>
        ))}
        <TR>
          <TH scope="row">{t("models.storage.total")}</TH>
          <TD numeric>{formatAmount(summary.count)}</TD>
          <TD numeric>{sizeText(t, summary.bytes) ?? t("reading.none")}</TD>
        </TR>
      </TBody>
    </Table>
  );
}

/** The Models page: every model that Spork found, its storage, and the folders that it scans. */
export function Models() {
  const t = useT();
  const models = useModels();
  const fleet = useFleet();
  const load = useLoadModel();
  const [filter, setFilter] = useState<ModelFilter>(NO_FILTER);
  const search = useDeferredValue(filter.search);
  /** The model whose Load runs now. */
  const [loadingModel, setLoadingModel] = useState<string | null>(null);
  /** The model that a Load of this page started: its notice points to Serve. */
  const [started, setStarted] = useState<Model | null>(null);
  /** The model whose settings panel is open. */
  const [settingsFor, setSettingsFor] = useState<Model | null>(null);
  const modelSettings = useModelSettings(settingsFor?.id ?? null);
  /** The model whose delete dialog is open. */
  const [deleting, setDeleting] = useState<Model | null>(null);
  // The page runs the delete, not the dialog: a dialog that closes while the
  // delete runs would lose its result. The result lives as long as the page.
  const remove = useDeleteModel();
  /** The model of the last delete that this page started. Its result notice names it. */
  const [target, setTarget] = useState<Model | null>(null);
  const folders = useModelFolders();
  const managedDir = folders.data?.dir ?? "";
  const instances = fleet.data?.instances ?? [];

  const list = models.data?.models;
  const all = useMemo(() => list ?? [], [list]);
  const { format, engine } = filter;
  const shown = useMemo(() => filterModels(all, { search, format, engine }), [all, search, format, engine]);
  const formats = useMemo(() => distinct(all, "format"), [all]);
  const engines = useMemo(() => distinct(all, "engine"), [all]);
  const anyActive = fleet.data?.instances.some(isActive) ?? false;
  const off = models.isError && isNotAvailable(models.error);

  const onLoad = (model: Model, options?: StartOptions): void => {
    if (load.isPending) {
      return;
    }
    load.reset();
    setStarted(null);
    setLoadingModel(model.id);
    load.mutate(options === undefined ? { model: model.id } : { model: model.id, options }, {
      onSuccess: () => {
        setStarted(model);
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

  const onOpenDelete = (model: Model): void => {
    // A new dialog for the model of the last delete starts without its result.
    // A dialog for another model keeps that result on the page. A delete that
    // runs keeps its result: the page shows it when the delete ends.
    if (!remove.isPending && target?.id === model.id) {
      remove.reset();
    }
    setDeleting(model);
  };

  const onDelete = (model: Model, token: string): void => {
    if (remove.isPending) {
      return;
    }
    setTarget(model);
    remove.mutate(
      { id: model.id, token },
      {
        // A delete that removed every path closes the dialog of its model.
        // The dialog of another model stays open.
        onSuccess: () => setDeleting((open) => (open !== null && open.id === model.id ? null : open)),
      },
    );
  };

  // The page shows the result of the last delete, except while the dialog of
  // that model is open: the dialog shows a failure itself.
  const resultModel = target !== null && deleting?.id !== target.id ? target : null;

  let body: ReactNode;
  if (off) {
    body = (
      <Notice kind="info" title={t("serve.notAvailable.title")}>
        {t("serve.notAvailable.body")}
      </Notice>
    );
  } else if (models.isPending) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("models.reading")}
      </p>
    );
  } else if (models.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("models.failed")}
        actions={
          <Button size="small" onClick={() => void models.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, models.error)}
      </Notice>
    );
  } else if (all.length === 0) {
    body = <EmptyState title={t("models.empty")}>{t("models.emptyHint")}</EmptyState>;
  } else {
    body = (
      <>
        <div className={styles.filters}>
          <TextField
            type="search"
            label={t("models.search")}
            hint={t("models.search.hint")}
            className={styles.search}
            value={filter.search}
            onChange={(event) => {
              const value = event.target.value;
              setFilter((old) => ({ ...old, search: value }));
            }}
            autoComplete="off"
            spellCheck={false}
          />
          <Select
            label={t("models.filter.format")}
            value={filter.format}
            options={[
              { value: ALL, label: t("models.filter.allFormats") },
              ...formats.map((value) => ({ value, label: formatLabel(value) })),
            ]}
            onChange={(event) => {
              const value = event.target.value;
              setFilter((old) => ({ ...old, format: value }));
            }}
          />
          <Select
            label={t("models.filter.engine")}
            value={filter.engine}
            options={[
              { value: ALL, label: t("models.filter.allEngines") },
              ...engines.map((value) => ({ value, label: value })),
            ]}
            onChange={(event) => {
              const value = event.target.value;
              setFilter((old) => ({ ...old, engine: value }));
            }}
          />
        </div>
        <p className={styles.quiet} aria-live="polite">
          {t("models.count", { shown: formatAmount(shown.length), total: formatAmount(all.length) })}
        </p>
        {anyActive ? <p className={styles.quiet}>{t("serve.oneAtATime")}</p> : null}
        {started !== null ? (
          <Notice
            kind="success"
            live
            title={t("models.loadStarted", { model: started.name })}
            actions={<Link href="/serve">{t("action.openServe")}</Link>}
            onDismiss={() => setStarted(null)}
          >
            {t("models.loadStarted.body")}
          </Notice>
        ) : null}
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
        {shown.length === 0 ? (
          <EmptyState
            title={t("models.noMatch")}
            action={
              <Button size="small" onClick={() => setFilter(NO_FILTER)}>
                {t("action.clearFilters")}
              </Button>
            }
          >
            {t("models.noMatchHint")}
          </EmptyState>
        ) : (
          <Table caption={t("models.list.caption")}>
            <THead>
              <TR>
                <TH>{t("models.col.name")}</TH>
                <TH>{t("models.col.format")}</TH>
                <TH>{t("models.col.engine")}</TH>
                <TH numeric>{t("models.col.size")}</TH>
                <TH numeric>{t("models.col.context")}</TH>
                <TH>
                  <span className="visually-hidden">{t("models.col.action")}</span>
                </TH>
              </TR>
            </THead>
            <TBody>
              {shown.map((model) => (
                <TR key={model.id}>
                  <TD>
                    {model.name}
                    {model.demo ? (
                      <>
                        {" "}
                        <Badge>{t("serve.demo")}</Badge>
                      </>
                    ) : null}
                    <span className={styles.where}>{model.path !== "" ? model.path : t("models.path.none")}</span>
                  </TD>
                  <TD>{formatLabel(model.format)}</TD>
                  <TD>{model.engine}</TD>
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
                      {inManagedFolder(model, managedDir) ? (
                        <Button
                          size="small"
                          variant="quiet"
                          disabled={isLoaded(instances, model.id)}
                          aria-label={t("models.deleteNamed", { model: model.name })}
                          onClick={() => onOpenDelete(model)}
                        >
                          {t("models.delete")}
                        </Button>
                      ) : null}
                      {inManagedFolder(model, managedDir) && isLoaded(instances, model.id) ? (
                        <span className={styles.quiet}>{t("models.delete.unloadFirst")}</span>
                      ) : null}
                      <NoDeleteHint reason={folders.data === undefined ? null : noDeleteReason(model, managedDir)} />
                    </span>
                  </TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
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
    <div className={styles.models}>
      {list !== undefined && list.length > 0 ? (
        <Section title={t("models.storage.title")}>
          <StorageTable models={all} />
          <StorageView
            instances={instances}
            noMainFolder={folders.data !== undefined && folders.data.dir.trim() === ""}
            onDelete={onOpenDelete}
          />
        </Section>
      ) : null}
      <Section title={t("models.list.title")}>
        {resultModel !== null && remove.data !== undefined ? (
          <Notice
            kind="success"
            live
            title={t("models.delete.done", { model: resultModel.name })}
            onDismiss={() => remove.reset()}
          >
            {t("models.delete.done.body", { size: sizeText(t, remove.data.freed_bytes) ?? t("reading.none") })}
          </Notice>
        ) : null}
        {resultModel !== null && remove.isError ? (
          <Notice kind="failure" live title={t(deleteRefusalKey(remove.error))} onDismiss={() => remove.reset()}>
            <p>
              {t(isIncompleteDelete(remove.error) ? "models.delete.partlyDeleted" : "models.delete.notDeleted", {
                model: resultModel.name,
              })}
            </p>
            <p>{messageOf(t, remove.error)}</p>
            <RemainingPaths error={remove.error} />
          </Notice>
        ) : null}
        {body}
      </Section>
      {deleting !== null ? (
        <DeleteDialog
          model={deleting}
          busy={remove.isPending}
          failed={remove.isError && target?.id === deleting.id}
          error={remove.error}
          known={all.some((entry) => entry.id === deleting.id)}
          onDelete={(token) => onDelete(deleting, token)}
          onReset={() => remove.reset()}
          onClose={() => setDeleting(null)}
        />
      ) : null}
      <Section title={t("prep.title")}>
        <PrepSection />
      </Section>
      <Section title={t("models.folders.title")}>
        <Folders />
      </Section>
    </div>
  );
}
