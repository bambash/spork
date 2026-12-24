import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useLocation } from "wouter";

import {
  CodeInstanceNotFound,
  EngineStateWorking,
  FailureLeftRunning,
  InstanceFailed,
  InstanceLoading,
  InstanceQueued,
  InstanceReady,
  InstanceStarting,
  MachineFolderModels,
  PrepJobFailed,
  PrepJobRunning,
  type HubDownload,
  type Instance,
  type Model,
  type ModelDeleteResult,
} from "../../api/types.gen";
import { useMeta } from "../../api/provider";
import { ApiError } from "../../api/errors";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount, sizeText } from "../../ui/format";
import { Link } from "../../ui/Link";
import { IconUnload } from "../../ui/icons";
import { Notice } from "../../ui/Notice";
import { PAGE_TITLE_ID } from "../../shell/Page";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { TextField } from "../../ui/TextField";
import { useVitals } from "../../vitals/vitalsData";
import { CancelDownload } from "../discover/CancelDownload";
import { DOWNLOADS_FEATURE, nameOf, useDownloadAction, useHubDownloads } from "../discover/downloadData";
import { useEngines } from "../engines/engineData";
import { FIT_DEBOUNCE_MS, labelsOf, optionsKeyOf, useDebounced, useEngineChecks, useFitList, useModelFit } from "../serve/fit";
import {
  canLoad,
  canUnload,
  currentInstance,
  isActive,
  isDraft,
  isNotAvailable,
  leftRunning,
  readyInstance,
  lastAutoUnload,
  lastComeback,
  unconfirmedOf,
  useFleet,
  useFleetPolicy,
  useModelSettings,
  useModels,
  useUnloadInstance,
  withoutDrafts,
} from "../serve/fleet";
import { adviceOf } from "../serve/advice";
import { messageOf } from "../serve/messages";
import { FailureAdvice } from "../serve/FailureAdvice";
import { UnconfirmedNotice } from "../serve/UnconfirmedNotice";
import { failureText, holderOf, refusalOver } from "../serve/refusal";
import type { StartOptions } from "../serve/settings";
import { UnloadRules } from "../serve/UnloadRules";
import { cancelNoteOf, useModelLoad } from "../serve/swap";
import { DeleteDialog, RemainingPaths } from "./DeleteModel";
import { EngineFaultNotice } from "./EngineFaultNotice";
import { EngineLog } from "./EngineLog";
import { Folders } from "./Folders";
import { LibraryNotes } from "./LibraryNotes";
import { ModelPanel, shownView } from "./ModelPanel";
import { ModelTable, hasLoadFailure, type PanelView } from "./ModelTable";
import { RunningSection, comebackText, unloadedText } from "./RunningModel";
import { PinnedDialog } from "./PinnedDialog";
import { UnloadDialog } from "./UnloadDialog";
import { usePrep, usePrepTopics } from "./prep/prepData";
import { PrepSection } from "./prep/PrepSection";
import { StorageView } from "./StorageView";
import {
  deleteRefusalKey,
  filterModels,
  formatLabel,
  isIncompleteDelete,
  isLoaded,
  noDeleteReason,
  storageByFormat,
  useDeleteModel,
  useModelFolders,

} from "./library";
import { useFavorites } from "./favorites";
import { activeDownloads, orderRows, rowStateOf, withoutDownloading } from "./rows";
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

/** Scrolls the folders into view. The motion stops when the person asks for less motion. jsdom has no scrollIntoView. */
function scrollToFolders(): void {
  const section = document.getElementById("folders");
  if (section === null || typeof section.scrollIntoView !== "function") {
    return;
  }
  const reduce = typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  section.scrollIntoView({ block: "start", behavior: reduce ? "auto" : "smooth" });
}

/**
 * True when the person has started something else: a field has the focus, or a dialog is open. The move
 * to Prep then does not take the focus or scroll the page. The page title and the header are not
 * counted: a notification that is closed by its link returns the focus to the bell.
 */
function personHasFocus(): boolean {
  const focused = document.activeElement;
  if (!(focused instanceof HTMLElement)) {
    return false;
  }
  if (focused.isContentEditable || focused.matches("input, textarea, select")) {
    return true;
  }
  return focused.closest('[role="dialog"], [role="alertdialog"]') !== null;
}

/** Scrolls Prep into view and moves the focus to its button. jsdom has no scrollIntoView. */
function goToPrep(): void {
  const section = document.getElementById("prep");
  if (section === null) {
    return;
  }
  if (typeof section.scrollIntoView === "function") {
    const reduce = typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    section.scrollIntoView({ block: "start", behavior: reduce ? "auto" : "smooth" });
  }
  section.querySelector("button")?.focus({ preventScroll: true });
}

/** The panel of a model, when it is on the page. */
function panelElement(id: string): HTMLElement | null {
  const panels = Array.from(document.querySelectorAll<HTMLElement>("[data-model-panel]"));
  return panels.find((element) => element.dataset["modelPanel"] === id) ?? null;
}

/** Moves the focus to the title of the page. A notice that leaves would drop it. */
function focusTitle(): void {
  document.getElementById(PAGE_TITLE_ID)?.focus({ preventScroll: true });
}

/** Moves the focus to the heading of the panel of a model. */
function focusPanel(id: string): void {
  panelElement(id)?.querySelector<HTMLElement>("h2")?.focus();
}

/** The button of the actions of a row: its main button, else its settings button. Focus goes there. */
function focusRow(id: string): void {
  const rows = Array.from(document.querySelectorAll<HTMLTableRowElement>("tr[data-model]"));
  const row = rows.find((element) => element.dataset["model"] === id);
  row?.querySelector<HTMLButtonElement>(":scope > td:last-child button")?.focus();
}

/** The menu button of a download row, or null when the row is not on the page. */
function downloadMenuOf(id: string): HTMLButtonElement | null {
  return document.querySelector<HTMLButtonElement>(`tr[data-download="${id}"] button[aria-haspopup="menu"]`);
}

/** Reports whether a download matches the search: its repository, its choice, or the name that its row shows, without regard to case. */
function matchesJob(t: Translate, job: HubDownload, search: string): boolean {
  const text = `${job.repo} ${job.label} ${nameOf(t, job)}`.toLowerCase();
  return text.includes(search.trim().toLowerCase());
}

/** The settings whose fit the page asks for: the model, and the options as text (see optionsKeyOf). */
interface FitDraft {
  readonly id: string;
  readonly key: string;
}

/** The open panel: its model and its view. */
interface Panel {
  readonly id: string;
  readonly view: PanelView;
}

/** The Models page: the library first, then the disk space, Prep and the folders, each one step away. */
/**
 * The refusals (their error objects) whose holder this app saw hold the engine. A refusal lives in the
 * mutation cache, so it outlives the page: the set is kept outside the component, and it holds no data.
 */
const heldRefusals = new WeakSet<object>();

export function Models() {
  const t = useT();
  const models = useModels();
  const fleet = useFleet();
  const engines = useEngines();
  // The folders open for a link to #folders, and for a folder setting that
  // needs the person. The Main folder field takes the focus once it is there.
  const [foldersOpen, setFoldersOpen] = useState(() => window.location.hash === "#folders");
  const [pendingFocus, setPendingFocus] = useState(() => window.location.hash === "#folders");
  const mainRef = useRef<HTMLInputElement>(null);
  // A link to #prep opens Prep. Each request has a number, so the same link works a second time.
  const [prepOpen, setPrepOpen] = useState(() => window.location.hash === "#prep");
  const [prepAsked, setPrepAsked] = useState(() => (window.location.hash === "#prep" ? 1 : 0));
  const prepShown = useRef(0);
  const prep = usePrep();
  // The Prep overview follows the job events on this page too, so a job that
  // starts while Prep is closed opens it. PrepSection calls the same subscription
  // when it is open: both only write the overview, so the two do not conflict.
  usePrepTopics();
  const prepRunning = prep.data?.jobs.some((job) => job.state === PrepJobRunning) ?? false;
  // The newest job lists first. A failed newest job counts on the button of Prep.
  const prepFailed = prep.data?.jobs[0]?.state === PrepJobFailed;

  const [searchText, setSearchText] = useState("");
  const search = useDeferredValue(searchText);
  const list = models.data?.models;
  const load = useModelLoad();
  const unload = useUnloadInstance();
  /** The panel that is open, or null. */
  const [panel, setPanel] = useState<Panel | null>(null);
  /** The instance whose unload waits for the answer of the question. */
  const [asking, setAsking] = useState<Instance | null>(null);
  /** The load that this page started: its model and its instance. Its state is announced.
   * seen: the list has held the instance. */
  const [started, setStarted] = useState<{ readonly name: string; readonly id: string; readonly seen: boolean } | null>(null);
  /** What the form of the open panel holds: the options it would send, and whether a field changed. */
  const [form, setForm] = useState<{ readonly id: string; readonly options: StartOptions | null; readonly changed: boolean } | null>(null);
  /** The panel whose field with an error takes the focus. Each press makes a new object. */
  const [toField, setToField] = useState<{ readonly id: string } | null>(null);
  // The error is drawn after the submit, so the focus moves in an effect, not in the press.
  useEffect(() => {
    if (toField === null) {
      return;
    }
    const field = panelElement(toField.id)?.querySelector<HTMLElement>('[aria-invalid="true"]');
    field?.focus({ preventScroll: true });
    if (!field || document.activeElement !== field) {
      // The person closed the section of the field.
      focusPanel(toField.id);
      return;
    }
    if (typeof field.scrollIntoView === "function") {
      // The centre of the window leaves room for the words of the error below the field.
      field.scrollIntoView({ block: "center", behavior: "auto" });
    }
  }, [toField]);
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
  const engineNames = useMemo(() => new Map((engines.data?.engines ?? []).map((entry) => [entry.id, entry.name])), [engines.data]);
  const engineName = useCallback((id: string): string => engineNames.get(id) ?? id, [engineNames]);

  const all = useMemo(() => list ?? [], [list]);
  const servable = useMemo(() => (list === undefined ? undefined : withoutDrafts(list)), [list]);
  // The downloads that show as rows. The query is the one of Discover, so both pages read the same list.
  const meta = useMeta();
  const downloadsOn = meta.data?.features.includes(DOWNLOADS_FEATURE) ?? false;
  const hub = useHubDownloads(downloadsOn);
  const jobs = useMemo(() => activeDownloads(hub.data?.downloads ?? []), [hub.data]);
  // The cancel of a download: the question is outside the table. A kept download gives the focus back to its menu.
  // A cancelled download leaves the list, and the focus then goes to the search field.
  const cancelAction = useDownloadAction();
  const [cancelling, setCancelling] = useState<HubDownload | null>(null);
  const keptRow = useRef<string | null>(null);
  const leaving = useRef<string | null>(null);
  useEffect(() => {
    if (cancelling !== null || keptRow.current === null) {
      return;
    }
    const id = keptRow.current;
    keptRow.current = null;
    downloadMenuOf(id)?.focus();
  }, [cancelling]);
  useEffect(() => {
    const id = leaving.current;
    if (id === null || hub.data === undefined || jobs.some((job) => job.id === id)) {
      return;
    }
    leaving.current = null;
    document.getElementById("models-search")?.focus();
  }, [hub.data, jobs]);
  // A model in the folder of a download that shows as a row is left out: the row is the one place for it.
  const rowModels = useMemo(() => withoutDownloading(all, jobs), [all, jobs]);
  // The favorites are read against the models of the library: an ID that no longer exists is dropped on the next write.
  const knownIds = useMemo(() => (list === undefined ? undefined : list.map((model) => model.id)), [list]);
  const favorites = useFavorites(knownIds);
  const shown = useMemo(() => filterModels(rowModels, search, engineName), [rowModels, search, engineName]);
  const searching = search.trim() !== "";
  const shownJobs = useMemo(
    () => (searching ? jobs.filter((job) => matchesJob(t, job, search)) : jobs),
    [jobs, search, searching, t],
  );
  const [, navigate] = useLocation();
  // The disk line: the size of the models, and the free space of the disk of the models folder from the newest sample.
  const vitals = useVitals();
  const newestVitals = vitals.length > 0 ? vitals[vitals.length - 1] : undefined;
  const modelsDisk = newestVitals?.disks.find((disk) => disk.role === MachineFolderModels);
  const freeBytes = modelsDisk?.free_bytes ?? null;
  const usedText = sizeText(t, storageByFormat(all).bytes) ?? t("reading.none");
  const diskText =
    freeBytes === null
      ? t("models.disk.used", { size: usedText })
      : t("models.disk.usedFree", { size: usedText, free: sizeText(t, freeBytes) ?? t("reading.none") });
  // A panel of a model that leaves the list closes with it: it shows only while its model is listed.
  const shownPanel = panel !== null && all.some((model) => model.id === panel.id) ? panel : null;
  const anyActive = fleet.data?.instances.some(isActive) ?? false;
  // The running instance, the automatic unloads and reloads, and the rules that Spork unloads by.
  // A queued load is the newest instance, so the model that runs is read first: it stays on show during a wait.
  const current = fleet.data ? (readyInstance(fleet.data.instances) ?? currentInstance(fleet.data.instances)) : null;
  const unloaded = fleet.data ? lastAutoUnload(fleet.data.instances) : null;
  const comeback = fleet.data ? lastComeback(fleet.data.instances) : null;
  const policy = useFleetPolicy();
  const policyFailed = policy.isError && !isNotAvailable(policy.error);
  // The closed section Running model reads the engine log only while it is open.
  const [runningOpen, setRunningOpen] = useState(false);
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

  // A link of a notification can come while the page is mounted. The router then sends pushState on the window.
  useEffect(() => {
    const onAddress = (): void => {
      if (window.location.hash === "#prep") {
        setPrepOpen(true);
        setPrepAsked((count) => count + 1);
      }
    };
    const events = ["hashchange", "popstate", "pushState"] as const;
    for (const name of events) {
      window.addEventListener(name, onAddress);
    }
    return () => {
      for (const name of events) {
        window.removeEventListener(name, onAddress);
      }
    };
  }, []);

  // The list above Prep and the content of Prep change the height of the page, so the move waits for both reads.
  const prepReady = models.isFetched && prep.isFetched;
  useEffect(() => {
    if (!prepReady || !prepOpen || prepShown.current === prepAsked) {
      return;
    }
    // The focus hook of the shell runs after this effect, in the same commit: it scrolls to the top and
    // focuses the title. The timer runs after that hook, so the move to Prep comes last.
    const timer = window.setTimeout(() => {
      prepShown.current = prepAsked;
      if (personHasFocus()) {
        return;
      }
      goToPrep();
    }, 0);
    return () => window.clearTimeout(timer);
  }, [prepReady, prepOpen, prepAsked]);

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

  // The fit of the models: the labels of the list, and the verdict of the open panel. The panel
  // reports its settings; the verdict asks for them after the pause that FIT_DEBOUNCE_MS sets.
  const openId = shownPanel?.id ?? null;
  const openModel = openId === null ? undefined : all.find((model) => model.id === openId);
  const openSettings = useModelSettings(openModel !== undefined && !canLoad(openModel) ? null : openId);
  const [fitDraft, setFitDraft] = useState<FitDraft | null>(null);
  const fitRequest = useMemo(() => (fitDraft !== null && fitDraft.id === openId ? fitDraft : null), [fitDraft, openId]);
  const shownRequest = useDebounced(fitRequest, FIT_DEBOUNCE_MS);
  // The fleet is part of the key of the list, so the read waits for it: an answer for the wrong state would be asked for twice.
  const fitList = useFitList(
    // Only the first answer counts: a retry of a failed read is pending again, and that would empty the list.
    fleet.isFetched ? servable?.map((model) => model.id) : undefined,
    anyActive,
  );
  useEngineChecks(servable, fitList.data);
  const fitModel = useModelFit(shownRequest?.id ?? null, shownRequest?.key ?? null, openSettings.data !== undefined);
  const fitLabels = useMemo(() => labelsOf(fitList.data), [fitList.data]);
  // The row of the open panel shows the verdict of its settings once they have loaded. While an answer for
  // other settings is on show (placeholder data), the row shows no label: that answer is not for the form.
  const openLabel =
    fitModel.data !== undefined && fitModel.data.model === openId ? (fitModel.data.verdict?.label ?? null) : null;
  // The verdict on show is for the settings of the form only once the debounce has passed the form's
  // settings on, and the answer for them has arrived. Until then the page shows no label: not an old one.
  const checking =
    fitRequest !== null &&
    (shownRequest === null || shownRequest.id !== fitRequest.id || shownRequest.key !== fitRequest.key || fitModel.isPlaceholderData);
  const fitOf = (model: Model): string | null => {
    if (model.id !== openId) {
      return fitLabels.get(model.id) ?? null;
    }
    // The list label is the verdict of the saved settings: it stands only while the form holds them.
    if (checking || (form !== null && form.id === openId && form.options === null)) {
      return null;
    }
    if (fitRequest !== null) {
      return openLabel;
    }
    return openLabel ?? fitLabels.get(model.id) ?? null;
  };
  const reportFit = (id: string, options: StartOptions | null, changed: boolean): void => {
    const key = optionsKeyOf(options, changed);
    setFitDraft(key === null ? null : { id, key });
  };

  // A load with a recipe names the recipe and no settings. The recipe replaces the ready instance of the same model.
  const startLoad = (model: Model, options: StartOptions | undefined, recipe?: string): void => {
    if (load.pending !== null) {
      return;
    }
    // The daemon refuses a load that cannot go on before it unloads anything. So the page sends the request as it is.
    unload.reset();
    setStarted(null);
    // The panel of the model closes once the daemon has accepted the load: a refusal keeps the edits.
    // Only the panel that was open at the press closes. A panel that opened during the wait stays with its
    // edits, this model's or another's.
    const wasOpen = openId === model.id;
    load.start(
      model,
      options,
      instances,
      (instance) => {
        setStarted({ name: model.name, id: instance.id, seen: false });
        if (!wasOpen) {
          return;
        }
        const element = panelElement(model.id);
        const hadFocus = element !== null && element.contains(document.activeElement);
        if (hadFocus) {
          focusRow(model.id);
        }
        setPanel((current) => (current !== null && current.id === model.id ? null : current));
        setForm((current) => (current !== null && current.id === model.id ? null : current));
      },
      recipe,
    );
  };

  /** The Load of a row. With the panel of the model open and changed, it sends the same options as the panel. */
  const onRowLoad = (model: Model): void => {
    // The edits count only while the settings of this model are on screen.
    const onScreen = shownPanel !== null && shownPanel.id === model.id && shownView(shownPanel.view, failedOf(model)) === "settings";
    const changes = form !== null && form.id === model.id && onScreen ? form : null;
    if (changes === null || !changes.changed) {
      startLoad(model, undefined);
      return;
    }
    if (changes.options === null) {
      // A field holds text that is no number: the panel submits its own form, so the field shows its error,
      // and nothing is sent. The focus goes to that field.
      panelElement(model.id)?.querySelector("form")?.requestSubmit();
      setToField({ id: model.id });
      return;
    }
    startLoad(model, changes.options);
  };

  const doUnload = (instance: Instance): void => {
    if (unload.isPending) {
      return;
    }
    unload.reset();
    unload.mutate(instance.id);
  };

  const onUnload = (instance: Instance): void => {
    // A reply in flight would be cut: the question comes first. Otherwise the unload runs at once.
    if (instance.in_flight > 0) {
      setAsking(instance);
      return;
    }
    doUnload(instance);
  };

  const onPanel = (model: Model, view: PanelView): void => {
    setForm(null);
    // The panel can show the settings for another view: the failure of an instance that is gone.
    const same = shownPanel !== null && (shownPanel.view === view || shownView(shownPanel.view, failedOf(model)) === view);
    if (openId === model.id && same) {
      setPanel(null);
      return;
    }
    setPanel({ id: model.id, view });
  };

  /** The model is locked: another model is queued, starting, loading or stopping, or a load is pending. */
  const lockedOf = (model: Model): boolean => rowStateOf(model, instances, load.pending).locked;
  const lockedAny = all.some(lockedOf);

  /** The instance that failed last for the model, or null. */
  // A stuck instance whose load failed keeps the cause, so See why still reads it.
  const failedOf = (model: Model): Instance | null => {
    const newest = instances.find((instance) => instance.model === model.id) ?? null;
    if (newest !== null && newest.state === InstanceFailed) {
      return newest;
    }
    const stuckHere = instances.find((instance) => instance.model === model.id && instance.stop_unconfirmed !== undefined) ?? null;
    return stuckHere !== null && hasLoadFailure(stuckHere) ? stuckHere : null;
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
        onSuccess: () => {
          setDeleting((open) => (open !== null && open.id === model.id ? null : open));
        },
      },
    );
  };

  /** Why a model cannot be deleted now, for its dialog: loaded, or outside the main folder. Null when it can. */
  const blockedOf = (model: Model): string | null => {
    // A model that a load is about to load has no instance yet: deleting it would make the load fail.
    if (load.pending?.model === model.id) {
      return t("models.delete.loading");
    }
    // A queued load of this model has no process yet: deleting the model would make the load fail.
    if (instances.some((instance) => instance.model === model.id && instance.state === InstanceQueued)) {
      return t("models.delete.loading");
    }
    if (isLoaded(instances, model.id)) {
      return t("models.delete.unloadFirst");
    }
    const reason = noDeleteReason(model, managedDir);
    if (reason === null) {
      return null;
    }
    return t(reason === "noMainFolder" ? "models.delete.noMainFolder" : "models.delete.onlyMain");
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

  // The open row stays in the list while the search does not match it, so
  // typing in the search never drops the open panel.
  const listed = useMemo(
    () => rowModels.filter((model) => model.id === openId || shown.includes(model)),
    [rowModels, openId, shown],
  );
  const rows = useMemo(() => orderRows(listed, favorites.ids), [listed, favorites.ids]);
  const deletable = (model: Model): boolean => folders.data !== undefined && !model.demo && model.path !== "";

  // The failure of the last load, when the panel of its model does not show it.
  // One line, from the state of the load: it changes only when the state changes, so it is read once.
  const startedInstance = started === null ? undefined : instances.find((instance) => instance.id === started.id);
  // An instance that was listed and is gone has ended, so its load is not announced again.
  if (started !== null && startedInstance !== undefined && !started.seen) {
    setStarted({ ...started, seen: true });
  }
  let announcement = "";
  if (started !== null) {
    if (
      (startedInstance === undefined && !started.seen) ||
      startedInstance?.state === InstanceStarting ||
      startedInstance?.state === InstanceQueued ||
      startedInstance?.state === InstanceLoading
    ) {
      announcement = t("models.loadStarted", { model: started.name });
    } else if (startedInstance?.state === InstanceReady) {
      announcement = t("models.load.done", { model: started.name });
    } else if (startedInstance?.state === InstanceFailed && startedInstance.ready_at === null) {
      // Only a load that never became ready failed. An unload after a load says nothing here.
      announcement = t("notify.loadFailed.title", { model_name: started.name });
    }
  }
  // The note of the last cancel is read from the list as it is now: it goes when the list no longer supports it.
  const cancelNote = load.cancelled === null ? null : cancelNoteOf(t, load.cancelled, instances);
  // One place shows the reason of a failed load: the panel of its model, else this notice.
  const failureInPanel =
    load.failed !== null &&
    shownPanel !== null &&
    shownPanel.id === load.failed.model &&
    openModel !== undefined &&
    canLoad(openModel);

  // A refusal that names an instance goes when that instance ends. The page dismisses it only when it saw the
  // instance hold the engine for this refusal: a refusal whose instance had ended before the answer stays.
  const loadFailed = load.failed;
  const dismissLoad = load.dismiss;
  const fleetData = fleet.data;
  useEffect(() => {
    if (loadFailed === null || typeof loadFailed.error !== "object" || loadFailed.error === null) {
      return;
    }
    const instances = fleetData?.instances ?? [];
    if (holderOf(loadFailed, instances) !== null) {
      heldRefusals.add(loadFailed.error);
      return;
    }
    if (heldRefusals.has(loadFailed.error) && refusalOver(loadFailed, instances)) {
      heldRefusals.delete(loadFailed.error);
      dismissLoad();
    }
  }, [loadFailed, dismissLoad, fleetData]);

  // No engine works: the first step is an engine, so the empty library names it.
  const noEngine = engines.data !== undefined && !engines.data.engines.some((entry) => entry.state === EngineStateWorking);
  // The empty library: no model and no download. Its actions are the way to a first model.
  const emptyLibrary = (
    <EmptyState
      title={t("models.empty")}
      action={
        noMainFolder ? (
          <div className={styles.actions}>
            {noEngine ? <Link href="/models/engines">{t("action.openEngines")}</Link> : null}
            <Button variant="primary" onClick={chooseFolder}>
              {t("action.chooseModelsFolder")}
            </Button>
            <Link href="/models/discover">{t("action.findModel")}</Link>
          </div>
        ) : (
          <div className={styles.actions}>
            {noEngine ? <Link href="/models/engines">{t("action.openEngines")}</Link> : null}
            <Link href="/models/discover">{t("action.findModel")}</Link>
            <Button size="small" onClick={() => setFoldersOpen(true)}>
              {t("action.addFolder")}
            </Button>
          </div>
        )
      }
    >
      {noEngine ? t("serve.models.noEngine") : noMainFolder ? t("models.empty.noFolder") : t("models.emptyHint")}
    </EmptyState>
  );

  // The notices of the running model: the ready notice of a load of this page, and the problems of the instance.
  const listedCurrent = current !== null && all.some((model) => model.id === current.model && canLoad(model));
  const readyHere = current !== null && started !== null && current.id === started.id && current.state === InstanceReady;
  // The unload of the running model when no row of the table shows it: the row is missing, hidden by the search,
  // or the list cannot be read. Such a model still has an Unload here, with the question of a running request.
  const unloadable = current !== null && canUnload(current);
  const rowShowsCurrent = current !== null && listed.some((model) => model.id === current.model);
  // An instance whose unload is not confirmed has its own notice, with its own Unload. No other notice repeats it.
  const stuck = fleet.data ? unconfirmedOf(fleet.data.instances) : null;
  // The stop of a stuck instance confirmed while the page is open: its notice goes with the button that had the
  // focus. The focus then goes to the row action of the model, and a status line says that the model is unloaded.
  // The focus stays where the person put it: only a focus in the notice, or one that fell to the page, moves.
  // The effect does not run after the page is left, so a page that is closed says nothing.
  // The line is true only until the model loads again: a new load of the model takes the line away for good.
  const [unloadedNote, setUnloadedNote] = useState<{ readonly model: string; readonly name: string } | null>(null);
  const noticeFocus = useRef(false);
  const lastStuck = useRef<{ readonly model: string; readonly name: string } | null>(null);
  useEffect(() => {
    if (stuck !== null) {
      lastStuck.current = { model: stuck.model, name: stuck.model_name };
      return;
    }
    const was = lastStuck.current;
    if (was === null) {
      return;
    }
    lastStuck.current = null;
    const active = document.activeElement;
    if (noticeFocus.current || active === null || active === document.body) {
      focusRow(was.model);
    }
    setUnloadedNote(was);
    noticeFocus.current = false;
  }, [stuck]);
  const unloadedModel = unloadedNote?.model;
  const loadsAgain = unloadedModel !== undefined && instances.some((instance) => instance.model === unloadedModel && isActive(instance));
  if (loadsAgain) {
    setUnloadedNote(null);
  }
  const failedId = load.failed?.model;
  const failedTarget = failedId === undefined ? undefined : all.find((model) => model.id === failedId)?.name;
  const instanceNotices = (
    <>
      {stuck === null && unloadedNote !== null && !loadsAgain ? (
        <p role="status" className={styles.wrapText}>
          {t("models.unloaded.status", { model: unloadedNote.name })}
        </p>
      ) : null}
      {stuck !== null ? (
        <div
          onFocus={() => {
            noticeFocus.current = true;
          }}
          onBlur={(event) => {
            if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
              noticeFocus.current = false;
            }
          }}
        >
          <UnconfirmedNotice
            key={stuck.id}
            instance={stuck}
            pending={unload.isPending && unload.variables === stuck.id}
            onRetry={doUnload}
          />
        </div>
      ) : null}
      {current !== null && current.state === "ready" && current.engine_fault !== undefined ? <EngineFaultNotice instance={current} /> : null}
      {fleet.isError && !isNotAvailable(fleet.error) ? (
        <Notice
          kind="failure"
          live
          title={t("serve.fleet.failed")}
          actions={
            <Button size="small" onClick={() => void fleet.refetch()}>
              {t("action.tryAgain")}
            </Button>
          }
        >
          {messageOf(t, fleet.error)}
        </Notice>
      ) : null}
      {current !== null && unloadable && !rowShowsCurrent && current.stop_unconfirmed === undefined ? (
        <Notice
          kind="info"
          live
          title={t("serve.instance.title")}
          actions={
            <Button
              icon={<IconUnload />}
              busy={current.state === "stopping" || (unload.isPending && unload.variables === current.id)}
              onClick={() => onUnload(current)}
            >
              {t("action.unload")}
            </Button>
          }
        >
          {t("models.running.unlisted", { model: current.model_name })}
        </Notice>
      ) : null}
      {readyHere ? (
        <Notice kind="success" live title={t("serve.ready.title")}>
          {t("serve.ready.body")}
        </Notice>
      ) : null}
      {current !== null &&
      current.state === InstanceFailed &&
      !listedCurrent &&
      // The notice of the unload already says what a failure of the stop says.
      (current.stop_unconfirmed === undefined || hasLoadFailure(current)) ? (
        <FailureAdvice
          instance={current}
          live={started?.id === current.id}
          primary={false}
          loadPending={load.pending !== null}
          onModelsPage
          log={
            <EngineLog
              lines={current.failure?.log_tail ?? []}
              reading={false}
              failed={false}
              harmless={adviceOf(current)?.harmless_lines ?? []}
            />
          }
        />
      ) : null}
      {/* One notice for each process that Spork left running. It is not live: the list is read again on every change. */}
      {leftRunning(fleet.data?.instances ?? []).map((instance) => {
        // The daemon's message names every left process and the step to end it. It is shown as text.
        // The process ID of the record is only the first process, so it is a fallback for an empty message.
        const message = instance.failure?.message.trim() ?? "";
        return (
          <div key={instance.id} role="group" aria-label={t("serve.leftRunning.label", { model: instance.model_name })}>
            <Notice kind="caution" title={t("serve.leftRunning.title")}>
              <p>{t("serve.leftRunning.body")}</p>
              <p className={styles.wrapText}>
                {t("serve.leftRunning.facts", { model: instance.model_name, engine: instance.engine_name, port: instance.port })}
              </p>
              {message === "" ? (
                <p className={styles.wrapText}>{t("serve.leftRunning.pid", { pid: instance.pid })}</p>
              ) : (
                <p className={styles.wrapText}>{message}</p>
              )}
              <p>{t("serve.leftRunning.step")}</p>
            </Notice>
          </div>
        );
      })}
      {current !== null && current.state === "stopped" && current.failure !== null && current.failure.code !== FailureLeftRunning && current.stop_unconfirmed === undefined ? (
        <Notice kind="caution" live title={t("serve.endedAway.title")}>
          {current.failure.message}
        </Notice>
      ) : null}
    </>
  );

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
  } else if (all.length === 0 && jobs.length === 0) {
    // After a download ends, the list is read again. The empty state waits for that answer.
    body = models.isFetching ? (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("models.reading")}
      </p>
    ) : (
      emptyLibrary
    );
  } else {
    // A start that the daemon refused left no instance, so this notice is the one place with its reason.
    const failedNotice =
      load.failed !== null && !failureInPanel ? (
        <Notice
          kind="failure"
          live
          onDismiss={() => {
            load.dismiss();
            focusTitle();
          }}
          title={failureText(t, load.failed, instances, failedTarget).title}
        >
          {failureText(t, load.failed, instances, failedTarget).body}
        </Notice>
      ) : null;
    body = (
      <>
        {all.length === 0 ? emptyLibrary : null}
        <div className={styles.filters}>
          <TextField
            id="models-search"
            type="search"
            label={t("models.search")}
            hint={t("models.search.hint")}
            className={styles.search}
            value={searchText}
            onChange={(event) => setSearchText(event.target.value)}
            autoComplete="off"
            spellCheck={false}
          />
          {all.length > 0 ? <p className={styles.disk}>{diskText}</p> : null}
        </div>
        {searching ? (
          <p className={styles.quiet} aria-live="polite">
            {t("models.count", { shown: formatAmount(listed.length + shownJobs.length), total: formatAmount(rowModels.length + jobs.length) })}
          </p>
        ) : null}
        {lockedAny ? <p className={styles.quiet}>{t("models.load.locked")}</p> : null}
        {servable !== undefined && servable.length === 0 && all.some(isDraft) ? (
          <p className={styles.quiet}>{t("serve.models.onlyDrafts")}</p>
        ) : null}
        <p className="visually-hidden" aria-live="polite">
          {announcement}
        </p>
        {cancelNote !== null ? (
          <Notice
            kind="caution"
            live
            title={cancelNote}
            onDismiss={() => {
              load.dismissCancel();
              focusTitle();
            }}
          />
        ) : null}
        {load.cancelFailed !== null && !isGone(load.cancelFailed) ? (
          <Notice
            kind="failure"
            live
            title={t("models.load.cancelFailed")}
            onDismiss={() => {
              load.dismissCancel();
              focusTitle();
            }}
          >
            {messageOf(t, load.cancelFailed)}
          </Notice>
        ) : null}
        {failedNotice}
        {cancelAction.isError ? (
          <Notice
            kind="failure"
            live
            title={t("downloads.actionFailed")}
            onDismiss={() => {
              cancelAction.reset();
              focusTitle();
            }}
          >
            {messageOf(t, cancelAction.error)}
          </Notice>
        ) : null}
        {unload.isError && !isGone(unload.error) ? (
          <Notice
            kind="failure"
            live
            title={t("serve.unloadFailed.title")}
            onDismiss={() => {
              unload.reset();
              focusTitle();
            }}
          >
            {messageOf(t, unload.error)}
          </Notice>
        ) : null}
        {listed.length === 0 && shownJobs.length === 0 ? (
          <EmptyState
            title={t("models.noMatch")}
            action={
              <Button
                size="small"
                onClick={() => {
                  setSearchText("");
                  // The button goes away with the empty result: the focus goes to the field, not to the page.
                  document.getElementById("models-search")?.focus();
                }}
              >
                {t("action.clearFilters")}
              </Button>
            }
          >
            {t("models.noMatchHint")}
          </EmptyState>
        ) : (
          <ModelTable
            models={rows}
            instances={instances}
            load={load}
            fitOf={fitOf}
            engineName={engineName}
            openId={openId}
            deletable={deletable}
            onLoad={onRowLoad}
            onUnload={onUnload}
            onPanel={onPanel}
            onDelete={onOpenDelete}
            favorites={favorites.ids}
            onFavorite={favorites.toggle}
            downloads={shownJobs}
            onCancelDownload={setCancelling}
          />
        )}
        {openModel !== undefined && shownPanel !== null ? (
          <ModelPanel
            key={openModel.id}
            model={openModel}
            instances={instances}
            view={shownPanel.view}
            onView={(view) => {
              setForm(null);
              setPanel({ id: openModel.id, view });
            }}
            onClose={() => {
              setForm(null);
              setPanel(null);
            }}
            failed={failedOf(openModel)}
            load={load}
            locked={lockedOf(openModel)}
            onLoad={(options) => startLoad(openModel, options)}
            onLoadRecipe={(recipe) => startLoad(openModel, undefined, recipe)}
            fit={fitModel.data}
            fitBusy={checking || fitModel.isFetching}
            fitChecking={checking}
            onDraftChange={(options, changed) => {
              setForm({ id: openModel.id, options, changed });
              reportFit(openModel.id, options, changed);
            }}
          />
        ) : null}
      </>
    );
  }

  return (
    <div className={styles.models}>
      {/* Plain, not primary: a Load or an Unload of a row is the action of the page. The header does not compete with it. */}
      {/* In the heading row of Library, the first line of the tab: the page head keeps the same height on every tab. */}
      <Section
        title={t("models.list.title")}
        aside={
          all.length > 0 || jobs.length > 0 ? (
            <Button onClick={() => navigate("/models/discover")}>{t("action.addModel")}</Button>
          ) : undefined
        }
      >
        <div ref={resultRef} tabIndex={-1} className={styles.result}>
          {resultModel !== null && remove.data !== undefined ? (
            <Notice
              kind="success"
              live
              title={t("models.delete.done", { model: resultModel.name })}
              onDismiss={() => {
                remove.reset();
                focusTitle();
              }}
            >
              {t("models.delete.done.body", { size: sizeText(t, remove.data.freed_bytes) ?? t("reading.none") })}
            </Notice>
          ) : null}
          {resultModel !== null && remove.isError ? (
            <Notice
              kind="failure"
              live
              title={t(deleteRefusalKey(remove.error))}
              onDismiss={() => {
                remove.reset();
                focusTitle();
              }}
            >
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
        {instanceNotices}
        {body}
        <LibraryNotes />
        {anyActive ? <p className={styles.quiet}>{t("models.load.one")}</p> : null}
        {comeback !== null ? <p className={styles.quiet}>{comebackText(t, comeback)}</p> : null}
        {unloaded !== null ? <p className={styles.quiet}>{unloadedText(t, unloaded)}</p> : null}
      </Section>
      {deleting !== null ? (
        <DeleteDialog
          model={deleting}
          busy={remove.isPending}
          failed={remove.isError && target?.id === deleting.id}
          error={remove.error}
          known={all.some((entry) => entry.id === deleting.id)}
          blocked={blockedOf(deleting)}
          onDelete={(token) => onDelete(deleting, token)}
          onReset={() => remove.reset()}
          onClose={() => setDeleting(null)}
        />
      ) : null}
      {cancelling !== null ? (
        <CancelDownload
          job={cancelling}
          onClose={() => {
            keptRow.current = cancelling.id;
            setCancelling(null);
          }}
          onCancel={(job, removeFiles) => {
            cancelAction.mutate({ id: job.id, action: "cancel", removeFiles });
            leaving.current = job.id;
            setCancelling(null);
          }}
        />
      ) : null}
      {load.pinned !== null ? (
        <PinnedDialog name={load.pinned.replaces?.name ?? ""} onReplace={() => load.confirmPinned()} onClose={() => load.dismiss()} />
      ) : null}
      {asking !== null ? (
        <UnloadDialog
          instance={asking}
          loadsNext={instances.find((instance) => instance.state === InstanceQueued && instance.replaces?.instance === asking.id)?.model_name ?? null}
          onUnload={() => {
            const instance = asking;
            setAsking(null);
            doUnload(instance);
          }}
          onClose={() => setAsking(null)}
        />
      ) : null}
      <Disclosure variant="section" label={t("serve.instance.title")} open={runningOpen} onOpenChange={setRunningOpen} lazy>
        {runningOpen ? <RunningSection fleet={fleet} current={current} /> : null}
      </Disclosure>
      {fleet.isSuccess ? (
        <Disclosure
          variant="section"
          label={t("serve.rules.title")}
          problems={policyFailed ? 1 : 0}
          lazy
        >
          <UnloadRules instance={current !== null && isActive(current) ? current : null} />
        </Disclosure>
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
      <div id="prep">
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
      </div>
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

/** Reports whether an unload failed because the instance was already gone. Its state is read again anyway. */
function isGone(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeInstanceNotFound;
}
