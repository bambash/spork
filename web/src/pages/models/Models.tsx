import { useDeferredValue, useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";

import { PrepJobFailed, PrepJobRunning, type Model, type ModelDeleteResult } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount, sizeText } from "../../ui/format";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Select } from "../../ui/Select";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { TextField } from "../../ui/TextField";
import { canLoad, isActive, isNotAvailable, useFleet, useModels } from "../serve/fleet";
import { ModelFactsPanel } from "../serve/ModelFacts";
import { ModelList } from "../serve/ModelList";
import { FILTER_ABOVE } from "../serve/list";
import { useModelRows } from "../serve/openRows";
import { messageOf } from "../serve/Serve";
import { LaunchSettings } from "../serve/SettingsPanel";
import { fieldErrors, type StartOptions } from "../serve/settings";
import { DeleteDialog, NoDeleteHint, RemainingPaths } from "./DeleteModel";
import { Folders } from "./Folders";
import { usePrep, usePrepTopics } from "./prep/prepData";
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

/**
 * The action of a model that Spork can delete: the Delete button. A loaded
 * model keeps its button, disabled, and says why beside it.
 */
function DeleteAction({
  model,
  loaded,
  onOpen,
}: {
  readonly model: Model;
  readonly loaded: boolean;
  readonly onOpen: (model: Model) => void;
}) {
  const t = useT();
  const reasonId = useId();
  return (
    <>
      {loaded ? (
        <span id={reasonId} className={styles.noDelete}>
          {t("models.delete.unloadFirst")}
        </span>
      ) : null}
      <Button
        variant="destructive"
        disabled={loaded}
        aria-describedby={loaded ? reasonId : undefined}
        aria-label={t("models.deleteNamed", { model: model.name })}
        onClick={() => onOpen(model)}
      >
        {t("models.delete")}
      </Button>
    </>
  );
}

/** Scrolls the folders into view. The motion stops when the person asks for less motion. jsdom has no scrollIntoView. */
function scrollToFolders(): void {
  const section = document.getElementById("folders");
  if (section === null || typeof section.scrollIntoView !== "function") {
    return;
  }
  const reduce = typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  section.scrollIntoView({ block: "start", behavior: reduce ? "auto" : "smooth" });
}

/** The Models page: the library first, then the disk space, Prep and the folders, each one step away. */
export function Models() {
  const t = useT();
  const models = useModels();
  const fleet = useFleet();
  // The folders open for a link to #folders, and for a folder setting that
  // needs the person. The Main folder field takes the focus once it is there.
  const [foldersOpen, setFoldersOpen] = useState(() => window.location.hash === "#folders");
  const [pendingFocus, setPendingFocus] = useState(() => window.location.hash === "#folders");
  const mainRef = useRef<HTMLInputElement>(null);
  const [prepOpen, setPrepOpen] = useState(false);
  const prep = usePrep();
  // The Prep overview follows the job events on this page too, so a job that
  // starts while Prep is closed opens it. PrepSection calls the same subscription
  // when it is open: both only write the overview, so the two do not conflict.
  usePrepTopics();
  const prepRunning = prep.data?.jobs.some((job) => job.state === PrepJobRunning) ?? false;
  // The newest job lists first. A failed newest job counts on the button of Prep.
  const prepFailed = prep.data?.jobs[0]?.state === PrepJobFailed;

  const [filter, setFilter] = useState<ModelFilter>(NO_FILTER);
  const search = useDeferredValue(filter.search);
  const list = models.data?.models;
  const rows = useModelRows(list);
  const { load, openId, loadingModel, failedModel, loadText, loadTitle, modelSettings } = rows;
  /** The model that a Load of this page started: its notice points to Serve. */
  const [started, setStarted] = useState<Model | null>(null);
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

  const all = useMemo(() => list ?? [], [list]);
  const { format, engine } = filter;
  const shown = useMemo(() => filterModels(all, { search, format, engine }), [all, search, format, engine]);
  const formats = useMemo(() => distinct(all, "format"), [all]);
  const engines = useMemo(() => distinct(all, "engine"), [all]);
  const anyActive = fleet.data?.instances.some(isActive) ?? false;
  const off = models.isError && isNotAvailable(models.error);
  const noMainFolder = folders.data !== undefined && folders.data.dir.trim() === "";
  const foldersUnread = folders.isError && !isNotAvailable(folders.error);
  /** The folder problems that the button of the folders counts. */
  const folderProblems = (noMainFolder ? 1 : 0) + (foldersUnread ? 1 : 0);

  // A folder problem opens the folders once, when it arrives. A person can
  // close them. The change is seen during the render, not in an effect.
  const folderProblem = noMainFolder || foldersUnread;
  // A failed read drops the pending focus: a retry that works later does not take the focus.
  if (foldersUnread && pendingFocus) {
    setPendingFocus(false);
  }
  const [folderProblemSeen, setFolderProblemSeen] = useState(false);
  if (folderProblem !== folderProblemSeen) {
    setFolderProblemSeen(folderProblem);
    if (folderProblem) {
      setFoldersOpen(true);
    }
  }

  // A prep job that starts opens Prep once. A person can close it while it runs.
  const [prepSeen, setPrepSeen] = useState(false);
  if (prepRunning !== prepSeen) {
    setPrepSeen(prepRunning);
    if (prepRunning) {
      setPrepOpen(true);
    }
  }

  // The hash can change while the page is mounted: a link to #folders opens the folders again.
  useEffect(() => {
    const onHash = (): void => {
      if (window.location.hash === "#folders") {
        setFoldersOpen(true);
        setPendingFocus(true);
      }
    };
    window.addEventListener("hashchange", onHash);
    window.addEventListener("popstate", onHash);
    return () => {
      window.removeEventListener("hashchange", onHash);
      window.removeEventListener("popstate", onHash);
    };
  }, []);

  // The hand-off to the folders: they are open, so the Main folder field takes the focus.
  useEffect(() => {
    if (!pendingFocus || !foldersOpen || mainRef.current === null) {
      return;
    }
    scrollToFolders();
    mainRef.current.focus({ preventScroll: true });
    setPendingFocus(false);
  }, [pendingFocus, foldersOpen, folders.data]);

  /** Opens the folders and moves the focus to the Main folder field. */
  const chooseFolder = (): void => {
    setFoldersOpen(true);
    setPendingFocus(true);
  };

  const onLoad = (model: Model, options: StartOptions | undefined): void => {
    if (load.isPending) {
      return;
    }
    setStarted(null);
    rows.onLoad(model, options, () => setStarted(model));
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
        // A delete that removed every path closes the dialog of its model, and
        // the row of the model. The dialog of another model stays open.
        onSuccess: () => {
          setDeleting((open) => (open !== null && open.id === model.id ? null : open));
          rows.closeIf(model.id);
        },
      },
    );
  };

  // The page shows the result of the last delete, except while the dialog of
  // that model is open: the dialog shows a failure itself.
  const resultModel = target !== null && deleting?.id !== target.id ? target : null;
  const resultRef = useRef<HTMLDivElement>(null);
  // The result whose focus has moved. Each delete result moves the focus once.
  const focusedResult = useRef<ModelDeleteResult | null>(null);
  // A delete that removes the open row takes its focus with it. The focus goes
  // to the result, which also announces the delete. The list is a dependency
  // because the row goes away when the list is read again.
  useEffect(() => {
    const result = remove.data ?? null;
    if (result === null || deleting !== null || resultModel === null || focusedResult.current === result) {
      return;
    }
    const active = document.activeElement;
    if (active === null || active === document.body || !active.isConnected) {
      focusedResult.current = result;
      resultRef.current?.focus();
    }
  }, [remove.data, deleting, resultModel, all]);

  // The open row stays in the list while the filters do not match it, so
  // typing in a filter never drops the edits of the row.
  const shownIds = useMemo(() => new Set(shown.map((model) => model.id)), [shown]);
  const listed = useMemo(
    () => all.filter((model) => model.id === openId || shownIds.has(model.id)),
    [all, openId, shownIds],
  );
  const deleteActions = (model: Model): ReactNode => {
    const reason = folders.data === undefined ? null : noDeleteReason(model, managedDir);
    if (!inManagedFolder(model, managedDir)) {
      return reason === null ? null : <NoDeleteHint reason={reason} />;
    }
    return <DeleteAction model={model} loaded={isLoaded(instances, model.id)} onOpen={onOpenDelete} />;
  };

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
    body = (
      <EmptyState
        title={t("models.empty")}
        action={
          noMainFolder ? (
            <div className={styles.actions}>
              <Button variant="primary" onClick={chooseFolder}>
                {t("action.chooseModelsFolder")}
              </Button>
              <Link href="/discover">{t("action.findModel")}</Link>
            </div>
          ) : (
            <div className={styles.actions}>
              <Link href="/discover">{t("action.findModel")}</Link>
              <Button size="small" onClick={() => setFoldersOpen(true)}>
                {t("action.addFolder")}
              </Button>
            </div>
          )
        }
      >
        {noMainFolder ? t("models.empty.noFolder") : t("models.emptyHint")}
      </EmptyState>
    );
  } else {
    // A filter shows when a short list would not need it: Search above 8
    // models, Format and Engine when the list has more than one value.
    const showSearch = all.length > FILTER_ABOVE || filter.search !== "";
    const showFormat = formats.length > 1 || filter.format !== ALL;
    const showEngine = engines.length > 1 || filter.engine !== ALL;
    body = (
      <>
        {showSearch || showFormat || showEngine ? (
          <div className={styles.filters}>
            {showSearch ? (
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
            ) : null}
            {showFormat ? (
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
            ) : null}
            {showEngine ? (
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
            ) : null}
          </div>
        ) : null}
        <p className={styles.quiet} aria-live="polite">
          {t("models.count", { shown: formatAmount(listed.length), total: formatAmount(all.length) })}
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
        {load.isError && failedModel !== openId ? (
          <Notice
            kind="failure"
            live
            onDismiss={() => load.reset()}
            title={loadTitle}
          >
            {loadText}
          </Notice>
        ) : null}
        {listed.length === 0 ? (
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
          <ModelList
            label={t("models.list.caption")}
            filter={false}
            models={listed}
            instances={instances}
            openId={openId}
            onToggle={rows.onToggle}
            onClose={rows.close}
            renderBody={(model) => {
              if (!canLoad(model)) {
                // A draft and a file of an unknown type do not load alone: their row has its files and Delete, and no settings, Load or facts.
                const actions = deleteActions(model);
                return (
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
                    {actions === null ? null : (
                      <div className={styles.actions} data-row-actions="true">
                        {actions}
                      </div>
                    )}
                  </>
                );
              }
              return (
                <>
                  <p className={styles.where}>
                    <span>{t("models.path.label")}</span>
                    <span className={styles.path}>{model.path !== "" ? model.path : t("models.path.none")}</span>
                  </p>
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
                    endActions={deleteActions(model)}
                  />
                  <div className={styles.factsPart}>
                    <ModelFactsPanel model={model.id} describeError={(error) => messageOf(t, error)} />
                  </div>
                </>
              );
            }}
          />
        )}
      </>
    );
  }

  return (
    <div className={styles.models}>
      <Section title={t("models.list.title")}>
        <div ref={resultRef} tabIndex={-1} className={styles.result}>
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
        </div>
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
      {list !== undefined && list.length > 0 ? (
        <Disclosure variant="section" label={t("models.storage.title")} description={t("models.storage.description")} lazy>
          <StorageTable models={all} />
          <StorageView
            instances={instances}
            noMainFolder={noMainFolder}
            onDelete={onOpenDelete}
          />
        </Disclosure>
      ) : null}
      <Disclosure
        variant="section"
        label={t("prep.title")}
        description={t("prep.caption")}
        problems={prepFailed ? 1 : 0}
        open={prepOpen}
        onOpenChange={setPrepOpen}
        lazy
      >
        <PrepSection />
      </Disclosure>
      <div id="folders">
        <Disclosure
          variant="section"
          label={t("models.folders.title")}
          description={t("models.folders.summary")}
          problems={folderProblems}
          open={foldersOpen}
          onOpenChange={setFoldersOpen}
        >
          <Folders mainRef={mainRef} />
        </Disclosure>
      </div>
    </div>
  );
}
