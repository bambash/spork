import type { UseQueryResult } from "@tanstack/react-query";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useLocation, useRouter, useSearch } from "wouter";

import { useMeta } from "../../api/provider";
import {
  EngineHealthBroken,
  EngineStateNotFound,
  type Engine,
  type EngineRepository,
} from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge, Status } from "../../ui/Badge";
import { engineLicence } from "../about/notices";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { cx } from "../../ui/cx";
import { Disclosure } from "../../ui/Disclosure";
import { formatAmount } from "../../ui/format";
import { LeaderList, type LeaderItem } from "../../ui/LeaderList";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { isNotAvailable, useModels } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { useHistoryStep } from "../models/historyStep";
import { tabAddress } from "../models/tabs";
import { CopyList } from "./CopyList";
import { engineAddressOf, namesOtherVersion } from "./engineAddress";
import {
  ENGINE_COPIES_FEATURE,
  modelCount,
  purposeKey,
  stateLabel,
  useEngineFolders,
  useEngines,
} from "./engineData";
import {
  ENGINE_INSTALL_FEATURE,
  currentInstall,
  isCancelled,
  isDone,
  lastEnded,
  newestRelease,
  useCancelInstall,
  useEngineInstalls,
  useEngineReadsAnswered,
  useEngineReleases,
} from "./installData";
import { InstallProgress, InstallResult } from "./InstallViews";
import { LicenceLine } from "./LicenceLine";
import { ReleaseAction, ReleaseDialogs, useReleaseFlow, type ReleaseFlow } from "./ReleaseAction";
import { ReleaseDetails } from "./ReleaseDetails";
import styles from "./Engines.module.css";
import { FolderSettings } from "./FolderSettings";
import { RepositoryPanel } from "./RepositoryPanel";
import { hasNoRepository, notInstalledHere, offersReleases, useEngineRepository } from "./repoData";

/** The engine that the page recommends. In demo mode it is the pretend engine, and Basalt otherwise. */
const RECOMMENDED_ENGINE = "basalt";
const DEMO_ENGINE = "fake";
/** The engine whose licence shows in its details. Only Basalt has the line for now. */
const LICENCE_ENGINE = "basalt";

/** Reports whether reading the repository failed for a reason that the page shows: not "no repository" and not "not available". */
function repoFailed(repo: UseQueryResult<EngineRepository>): boolean {
  return repo.isError && !hasNoRepository(repo.error) && !isNotAvailable(repo.error);
}

/** The problems inside the details: a broken copy, a repository problem or a failed read, and a refused install. A repository that waits for an acceptance is not a problem. */
function detailProblems(engine: Engine, repo: UseQueryResult<EngineRepository>, flow: ReleaseFlow | undefined): number {
  const broken = engine.installations.filter((copy) => copy.health === EngineHealthBroken).length;
  const problem = repo.data !== undefined && repo.data.problem !== "" ? 1 : 0;
  return broken + problem + (repoFailed(repo) ? 1 : 0) + (flow?.startRefused === true ? 1 : 0);
}

/**
 * The problems of a closed row: the details, and a failed check or read of the releases.
 * A read counts only when the releases are offered: the Advanced badge reads the same query, and its failure is not a problem.
 * A repository that waits for an acceptance is not a problem, so a row with only that state stays closed and counts nothing.
 */
function rowProblems(engine: Engine, repo: UseQueryResult<EngineRepository>, flow: ReleaseFlow | undefined): number {
  return (
    detailProblems(engine, repo, flow) +
    (flow?.check.isError === true ? 1 : 0) +
    (flow?.offered === true && flow.read.isError ? 1 : 0)
  );
}

/** The repository and the release flow of one engine. The flow runs only while `active` is true, so a closed row that never opened asks for no release. */
interface EngineView {
  readonly repo: UseQueryResult<EngineRepository>;
  readonly offered: boolean;
  readonly flow: ReleaseFlow;
}

function useEngineView(engine: Engine, installs: boolean, active: boolean): EngineView {
  const repo = useEngineRepository(engine.id, installs);
  const offered = installs && offersReleases(repo.data);
  const flow = useReleaseFlow(engine, installs && active, offered);
  return { repo, offered, flow };
}

/** A failed read of the repository, with Try again. It shows outside the details. */
function RepoFailure({ repo }: { readonly repo: UseQueryResult<EngineRepository> }) {
  const t = useT();
  if (!repoFailed(repo)) {
    return null;
  }
  return (
    <Notice
      kind="failure"
      title={t("engines.repo.readFailed")}
      actions={
        <Button size="small" onClick={() => void repo.refetch()}>
          {t("action.tryAgain")}
        </Button>
      }
    >
      {messageOf(t, repo.error)}
    </Notice>
  );
}

/** The Advanced badge of an engine whose install facts say it suits users who know it. The facts come with the releases, so the badge waits for the part that holds them. */
function AdvancedBadge({ engineId }: { readonly engineId: string }) {
  const t = useT();
  const releases = useEngineReleases(engineId);
  return releases.data?.install.advanced === true ? <Badge className={styles.advanced}>{t("engines.advanced")}</Badge> : null;
}

/**
 * The parts of one engine: what it is for, the action area, a caution for a
 * repository problem, and the details that stay closed until a person asks
 * for them. A problem in the details opens them.
 */
function EngineBody({
  engine,
  view,
  models,
  copyActions,
  installs,
  primary,
  askedVersion,
  onUseCopy,
  metaRead,
}: {
  readonly engine: Engine;
  readonly view: EngineView;
  readonly models: number | null;
  readonly copyActions: boolean;
  readonly installs: boolean;
  /** The recommended engine holds the one primary button of the page. */
  readonly primary: boolean;
  /** The version that the address names for this engine, or "". */
  readonly askedVersion: string;
  readonly onUseCopy: () => void;
  /** The features are known, so the page knows whether an engine can be installed here. */
  readonly metaRead: boolean;
}) {
  const t = useT();
  const { repo, offered, flow } = view;
  const problems = detailProblems(engine, repo, flow);
  // The releases are read only for an address that names a version, so a plain address reads nothing new.
  const releases = useEngineReleases(engine.id, installs && askedVersion !== "");
  const newest = releases.data === undefined ? null : newestRelease(releases.data);
  const otherVersion = newest !== null && namesOtherVersion(askedVersion, engine, releases.data?.releases ?? [], newest);
  // The details start open when a problem is there at mount, and open once when a problem arrives.
  const [details, setDetails] = useState(() => problems > 0);
  const acceptRef = useRef<HTMLButtonElement>(null);
  const focusAccept = useRef(false);
  // The accept step is one the details hold: they open, and the focus moves to its button once it is shown.
  useEffect(() => {
    if (details && focusAccept.current) {
      focusAccept.current = false;
      acceptRef.current?.focus();
    }
  }, [details]);
  const openAccept = (): void => {
    if (details) {
      acceptRef.current?.focus();
      return;
    }
    focusAccept.current = true;
    setDetails(true);
  };

  const found = engine.state !== EngineStateNotFound;
  // Until the repository answers, the page does not say what Spork offers. A failed read has its own notice.
  const checking = !metaRead || (installs && repo.data === undefined && !repo.isError);
  const notFoundKey = checking
    ? "engines.installCheck"
    : installs && repoFailed(repo)
      ? null
      : offered
        ? "engines.notFound.hint"
        : "engines.notFound.copyOnly";
  const licence = engineLicence(engine.id);
  const repoText = repo.data?.problem ?? "";
  const facts: LeaderItem[] = [
    { label: t("engines.fact.formats"), value: engine.formats.map((format) => format.toUpperCase()).join(", ") },
  ];
  if (found) {
    facts.push(
      { label: t("engines.fact.folder"), value: <span className={styles.path}>{engine.folder}</span> },
      {
        label: t("engines.fact.program"),
        value: engine.program === "" ? null : <span className={styles.path}>{engine.program}</span>,
      },
    );
  }

  return (
    <div className={styles.body}>
      <p className={styles.text}>{t(purposeKey(engine.id))}</p>
      {installs ? <AdvancedBadge engineId={engine.id} /> : null}
      {found ? (
        <LeaderList
          items={[{ label: t("engines.fact.version"), value: engine.version === "" ? null : engine.version }]}
          unknownText={t("engines.unknown")}
        />
      ) : null}
      {engine.problem !== "" && engine.installations.length === 0 ? <p className={styles.text}>{engine.problem}</p> : null}
      {found ? null : (
        <>
          {notFoundKey === null ? null : <p className={styles.quiet}>{t(notFoundKey, { engine: engine.name })}</p>}
          <Link
            href="/models/engines#folders"
            onClick={(event) => {
              event.preventDefault();
              onUseCopy();
            }}
          >
            {t("engines.useCopy")}
          </Link>
        </>
      )}
      {otherVersion && newest !== null ? (
        <p className={styles.quiet}>{t("engines.address.otherVersion", { engine: engine.name, version: newest.version })}</p>
      ) : null}
      {installs ? (
        <ReleaseAction flow={flow} primary={primary} onAccept={openAccept} />
      ) : null}
      {repoText === "" ? null : (
        <Notice kind="caution" title={t("engines.repo.problem.title")}>
          {repoText}
        </Notice>
      )}

      <Disclosure
        label={t("engines.details")}
        description={t("engines.details.summary")}
        problems={problems}
        open={details}
        onOpenChange={setDetails}
      >
        <div className={styles.body}>
          <LeaderList items={facts} unknownText={t("engines.unknown")} />
          {engine.id === LICENCE_ENGINE && licence !== undefined ? <LicenceLine licence={licence} /> : null}
          <CopyList engine={engine} actions={copyActions} />
          {installs ? <RepositoryPanel engine={engine} acceptRef={acceptRef} /> : null}
          {offered ? <ReleaseDetails flow={flow} /> : null}
        </div>
      </Disclosure>
      {offered ? <ReleaseDialogs flow={flow} /> : null}

      {models === null ? null : (
        <p className={styles.quiet}>
          {t("engines.models", { count: formatAmount(models) })} <Link href="/models">{t("engines.openModelsTab")}</Link>
        </p>
      )}
    </div>
  );
}

/** The recommended engine: a card with its state, its failed read, and the parts of the engine inside it. */
function RecommendedCard({
  engine,
  models,
  copyActions,
  installs,
  askedVersion,
  onUseCopy,
  metaRead,
}: {
  readonly engine: Engine;
  readonly models: number | null;
  readonly copyActions: boolean;
  readonly installs: boolean;
  readonly askedVersion: string;
  readonly onUseCopy: () => void;
  readonly metaRead: boolean;
}) {
  const t = useT();
  const state = stateLabel(engine.state);
  const view = useEngineView(engine, installs, true);
  return (
    <Card title={engine.name} aside={<Status tone={state.tone}>{t(state.key)}</Status>}>
      <RepoFailure repo={view.repo} />
      <EngineBody
        engine={engine}
        view={view}
        models={models}
        copyActions={copyActions}
        installs={installs}
        primary
        askedVersion={askedVersion}
        onUseCopy={onUseCopy}
        metaRead={metaRead}
      />
    </Card>
  );
}

/** The props of one other engine. The outer part and the open part share them. */
interface EngineRowProps {
  readonly engine: Engine;
  readonly models: number | null;
  readonly copyActions: boolean;
  readonly installs: boolean;
  /** The address names this engine: its row opens. */
  readonly asked: boolean;
  /** The version that the address names for this engine, or "". */
  readonly askedVersion: string;
  /** Closing the row of the address takes the engine out of the address. */
  readonly onCloseAsked: () => void;
  readonly onUseCopy: () => void;
  /** The features are known, so the page knows whether an engine can be installed here. */
  readonly metaRead: boolean;
}

/**
 * One other engine: a row with its name and state. Its parts open in place,
 * and a problem opens it once. A failed read, and a running or failed
 * install, show above the row, outside its closed part. An engine that Spork
 * does not install on this system, and that has no copy, shows one line
 * instead of a row: a row would open to nothing. Until the repository of an
 * engine that Spork may not find here answers, the same line says that Spork
 * checks, so the list keeps its height.
 */
function EngineRow(props: EngineRowProps) {
  const t = useT();
  const { engine, installs, asked, metaRead } = props;
  const repo = useEngineRepository(engine.id, installs);
  const missing = engine.state === EngineStateNotFound;
  // A failed read counts as answered, and a new read of an answered repository keeps the row.
  const known = metaRead && (!installs || repo.isFetched);
  // A row that the address asked for stays a row while its answer is out, also after the person closes it.
  const [wasAsked, setWasAsked] = useState(asked);
  if (asked && !wasAsked) {
    setWasAsked(true);
  }
  if (missing && installs && notInstalledHere(repo.data)) {
    return (
      <p id={`engine-${engine.id}`} tabIndex={-1} className={cx(styles.quiet, styles.line)}>
        {t("engines.notHere", { engine: engine.name })}
      </p>
    );
  }
  if (missing && !known && !wasAsked && !asked) {
    return (
      <p id={`engine-${engine.id}`} tabIndex={-1} className={cx(styles.quiet, styles.line)}>
        {t("engines.installCheck", { engine: engine.name })}
      </p>
    );
  }
  return <EngineRowOpen {...props} />;
}

/** The open part of one other engine: its row, its state, its parts and its install. */
function EngineRowOpen({
  engine,
  models,
  copyActions,
  installs,
  asked,
  askedVersion,
  onCloseAsked,
  onUseCopy,
  metaRead,
}: EngineRowProps) {
  const t = useT();
  const state = stateLabel(engine.state);
  // A closed row reads the repository and the releases from the daemon's cache, which asks no publisher. The note and the count need them.
  const readAtMount = useEngineRepository(engine.id, installs);
  // A row that starts open on a problem of its repository counts as visited, so its install control shows once the problem is gone.
  // The check, the install and the details read their releases only once a person has opened the row.
  const [visited, setVisited] = useState(
    () => asked || repoFailed(readAtMount) || (readAtMount.data !== undefined && readAtMount.data.problem !== ""),
  );
  const releasesAtMount = useEngineReleases(engine.id, installs && offersReleases(readAtMount.data));
  const [open, setOpen] = useState(
    () =>
      asked ||
      rowProblems(engine, readAtMount, undefined) + (offersReleases(readAtMount.data) && releasesAtMount.isError ? 1 : 0) > 0,
  );
  // The change of the address is seen during the render: an address that names the row opens it. A change to no name closes nothing.
  const [askedSeen, setAskedSeen] = useState(asked);
  if (asked !== askedSeen) {
    setAskedSeen(asked);
    if (asked) {
      setVisited(true);
      setOpen(true);
    }
  }
  const view = useEngineView(engine, installs, visited);
  const problems = rowProblems(engine, view.repo, view.flow);
  const newest = releasesAtMount.data === undefined ? null : newestRelease(releasesAtMount.data);
  const updateAvailable = newest !== null && newest.newer && !newest.installed;
  const onOpenChange = (next: boolean): void => {
    if (next) {
      setVisited(true);
    } else if (asked) {
      onCloseAsked();
    }
    setOpen(next);
  };

  return (
    <>
      <RepoFailure repo={view.repo} />
      <RunningInstall engine={engine} enabled={installs && !open} />
      <Disclosure
        id={`engine-${engine.id}`}
        label={engine.name}
        status={t(state.key)}
        problems={problems}
        open={open}
        onOpenChange={onOpenChange}
        aside={!open && updateAvailable ? <Badge>{t("engines.row.updateAvailable")}</Badge> : undefined}
        lazy
      >
        <EngineBody
          engine={engine}
          view={view}
          models={models}
          copyActions={copyActions}
          installs={installs}
          primary={false}
          askedVersion={askedVersion}
          onUseCopy={onUseCopy}
          metaRead={metaRead}
        />
      </Disclosure>
    </>
  );
}

/**
 * A running install of an engine whose row is closed, and a failed install
 * that the row has not shown yet. The row holds both when it is open, so this
 * notice shows only while it is closed: a closed row never hides them.
 */
function RunningInstall({ engine, enabled }: { readonly engine: Engine; readonly enabled: boolean }) {
  const t = useT();
  const installs = useEngineInstalls(engine.id, enabled);
  const releases = useEngineReleases(engine.id, enabled);
  const cancel = useCancelInstall(engine.id);
  const jobs = installs.data?.installs ?? [];
  const running = currentInstall(jobs);
  const ended = running === null ? lastEnded(jobs) : null;
  const failed = ended !== null && !isDone(ended) && !isCancelled(ended) ? ended : null;
  if (!enabled) {
    return null;
  }
  if (running === null && failed !== null) {
    return <InstallResult engine={engine} job={failed} />;
  }
  if (running === null) {
    return null;
  }
  return (
    <Notice kind="info" live title={t("engines.install.title", { engine: engine.name, version: running.version })}>
      <InstallProgress
        engine={engine}
        job={running}
        compact
        canCancel={releases.data?.can_install ?? false}
        cancelling={cancel.isPending}
        onCancel={() => cancel.mutate(running.id)}
      />
    </Notice>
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

/** Calls act once, at the next input of the person. Returns how to stop waiting. */
function onFirstInput(act: () => void): () => void {
  const inputs = ["wheel", "touchmove", "keydown", "pointerdown"] as const;
  const first = (): void => {
    remove();
    act();
  };
  const remove = (): void => {
    for (const name of inputs) {
      window.removeEventListener(name, first, true);
    }
  };
  for (const name of inputs) {
    window.addEventListener(name, first, { capture: true, passive: true });
  }
  return remove;
}

/**
 * Moves the view to an engine that an address names, and gives it the focus.
 * A row scrolls to its top; the recommended card scrolls only into view, so
 * the title and the tabs stay in sight. The motion stops when the person asks
 * for less motion. jsdom has no scrollIntoView. The second move of an address
 * takes the focus only when nothing holds it, so a person who has moved on is
 * not pulled back.
 */
function goToEngine(id: string, focus = true): void {
  const button = document.getElementById(`engine-${id}-button`);
  const target = button ?? document.getElementById(`engine-${id}`);
  if (target === null) {
    return;
  }
  const reduce = typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (typeof target.scrollIntoView === "function") {
    target.scrollIntoView({ block: button === null ? "nearest" : "start", behavior: reduce ? "auto" : "smooth" });
  }
  if (focus) {
    // The browser shows no ring for a focus that a script moves after a click. The mark asks for it until the focus leaves.
    target.dataset.arrived = "";
    target.addEventListener(
      "blur",
      () => {
        delete target.dataset.arrived;
      },
      { once: true },
    );
    target.focus({ preventScroll: true });
  }
}

/**
 * Returns the address of the link that a click follows in this window, or null
 * when the click follows none: another button, a modifier key, a link that
 * opens elsewhere, or a click that something else has handled.
 */
function followedLink(event: MouseEvent): URL | null {
  if (event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) {
    return null;
  }
  const anchor = event.target instanceof Element ? event.target.closest("a[href]") : null;
  if (!(anchor instanceof HTMLAnchorElement) || anchor.hasAttribute("download")) {
    return null;
  }
  if (anchor.target !== "" && anchor.target !== "_self") {
    return null;
  }
  const address = new URL(anchor.href, window.location.href);
  return address.origin === window.location.origin ? address : null;
}

/** Reports whether two queries hold the same names and values in the same order. */
function sameQuery(a: string, b: string): boolean {
  return new URLSearchParams(a).toString() === new URLSearchParams(b).toString();
}

/**
 * The Engines tab: the recommended engine first, with its one primary
 * action, then the other engines as rows, then the engine folders, closed
 * until a person opens them. An address that names an engine opens its row
 * or card and moves the focus to it. Back and Forward open the row and move
 * nothing.
 */
export function Engines() {
  const t = useT();
  const engines = useEngines();
  const models = useModels();
  const meta = useMeta();
  const metaRead = meta.isFetched;
  const folders = useEngineFolders();
  const [path, navigate] = useLocation();
  const { base } = useRouter();
  const search = useSearch();
  const asked = engineAddressOf(search);
  const copyActions = meta.data?.features.includes(ENGINE_COPIES_FEATURE) ?? false;
  const installs = meta.data?.features.includes(ENGINE_INSTALL_FEATURE) ?? false;
  const list = models.data?.models;
  // The engine of the address is one the list holds, or none. An unknown name shows one line and no row.
  const loaded = engines.data !== undefined;
  const askedEngine = asked === null ? undefined : engines.data?.engines.find((engine) => engine.id === asked.engine);
  const askedId = askedEngine?.id ?? null;
  const unknownAsked = loaded && asked !== null && askedId === null;
  // Every engine on the tab can change its height as its reads come: the card grows, a row opens on a problem, and an install shows above its row. The page then scrolls to the row once more, when all reads have answered.
  const readsAnswered = useEngineReadsAnswered((engines.data?.engines ?? []).map((engine) => engine.id));
  // The features say whether an engine reads at all, so nothing is settled before they are known. A failed read counts: nothing more comes from it.
  const answered = (read: { readonly isSuccess: boolean; readonly isError: boolean }): boolean => read.isSuccess || read.isError;
  const settled = loaded && answered(meta) && answered(models) && (!installs || readsAnswered);
  // One render later: a row that opens on a problem opens in an effect after its read.
  const [drawn, setDrawn] = useState(settled);
  const drawnRef = useRef(drawn);
  useEffect(() => {
    // The microtask runs after the effects of the rows, so a row that opens on a problem renders in the same pass.
    let live = true;
    queueMicrotask(() => {
      if (live) {
        setDrawn(settled);
      }
    });
    return () => {
      live = false;
    };
  }, [settled]);
  const historyStep = useHistoryStep();
  // A press, a key, a wheel or a touch after the first move means the person is in control: the page does not scroll again.
  const interacted = useRef(false);
  const waitingSettle = useRef(false);
  const stopWatching = useRef<() => void>(() => undefined);
  // The links that a person followed to the engine that the address already names. Such a link changes no engine, so the count starts the move.
  const [followed, setFollowed] = useState(0);
  // True from such a link until its move: the move is the person's own, also at an address that Back or Forward reached.
  const followedNow = useRef(false);
  // The address that the page shows, for the listener of the links. The listener stays in place while the address changes.
  const shown = useRef({ base, path, search });

  // The folders open for a link to #folders, and for a link on a card of an engine that is not found.
  const hashOpens = (): boolean => window.location.hash === "#folders";
  const [foldersOpen, setFoldersOpen] = useState(hashOpens);
  const [pendingFocus, setPendingFocus] = useState(hashOpens);
  const addRef = useRef<HTMLInputElement>(null);
  // The folders wait for the reads to settle, and stop waiting at the first input of the person.
  const foldersWaiting = useRef(false);
  const stopFolders = useRef<() => void>(() => undefined);
  const foldersUnread = folders.isError && !isNotAvailable(folders.error);
  const folderProblems = foldersUnread ? 1 : 0;
  // A failed read drops the pending focus: a retry that works later does not take the focus, as on the Models page.
  if (foldersUnread && pendingFocus) {
    setPendingFocus(false);
  }

  // Closing the row that the address names takes the engine out of the address. The history keeps its one entry.
  const closeAsked = (): void => {
    navigate(tabAddress("engines", search, { engine: null, version: null }), { replace: true });
  };

  useEffect(() => {
    drawnRef.current = drawn;
    shown.current = { base, path, search };
  });

  // The page listens for the person's own input after the first move of an address. The listeners go when the address changes, or after the second move.
  useEffect(() => {
    if (askedId === null) {
      return;
    }
    interacted.current = false;
    const remove = onFirstInput(() => {
      interacted.current = true;
    });
    stopWatching.current = remove;
    return remove;
  }, [askedId, followed]);

  // A link to the engine that the address already names. The router would add a second history entry for the address of now and
  // move nothing, so the page stops that step and moves the view itself (D1479). A link that changes the version keeps its step.
  // The browser renders the new address between the two listeners of one click, so the effect must not run again for an address
  // that keeps the engine: new listeners would not know the click that the old ones hold.
  useEffect(() => {
    if (askedId === null) {
      return;
    }
    let held: Event | null = null;
    // The capture phase runs before the router sees the click, so the router leaves a stopped click alone.
    const onCapture = (event: MouseEvent): void => {
      const address = followedLink(event);
      const now = shown.current;
      if (address === null || address.hash !== "" || address.pathname !== now.base + now.path) {
        return;
      }
      if (engineAddressOf(address.search)?.engine !== askedId) {
        return;
      }
      held = event;
      // With a part of the page in the address, the link still leads to another address.
      if (window.location.hash === "" && sameQuery(address.search, now.search)) {
        event.preventDefault();
      }
    };
    // The move waits for the handlers of the link, such as the one that closes the notifications and gives the focus back.
    const onBubble = (event: MouseEvent): void => {
      if (held !== event) {
        return;
      }
      held = null;
      followedNow.current = true;
      setFollowed((count) => count + 1);
    };
    window.addEventListener("click", onCapture, true);
    window.addEventListener("click", onBubble);
    return () => {
      window.removeEventListener("click", onCapture, true);
      window.removeEventListener("click", onBubble);
    };
  }, [askedId]);

  // The app moves the focus to the title in an effect that runs after this one. The microtask runs after both.
  useEffect(() => {
    if (askedId === null || window.location.hash === "#folders") {
      followedNow.current = false;
      return;
    }
    waitingSettle.current = false;
    let live = true;
    queueMicrotask(() => {
      if (live) {
        // Back and Forward keep the scroll of the browser, and the focus stays where it is (D1429). A link that the person followed moves.
        const own = followedNow.current;
        followedNow.current = false;
        if (historyStep.current && !own) {
          stopWatching.current();
          return;
        }
        interacted.current = false;
        goToEngine(askedId);
        // A move made while an engine still reads is repeated once the reads have settled. Otherwise nothing waits, and the listeners go.
        waitingSettle.current = !drawnRef.current;
        if (!waitingSettle.current) {
          stopWatching.current();
        }
      }
    });
    return () => {
      live = false;
    };
  }, [askedId, loaded, historyStep, followed]);

  // The second move: the reads of every engine have settled, and the person has not taken over the page.
  useEffect(() => {
    if (askedId === null || !drawn || !waitingSettle.current) {
      return;
    }
    waitingSettle.current = false;
    if (!interacted.current) {
      // A row that became a line took the focus with it: nothing holds it now, and the line takes it.
      goToEngine(askedId, document.activeElement === document.body);
    }
    stopWatching.current();
  }, [askedId, drawn]);

  // The hash can change while the page is mounted: a link to #folders opens the folders again.
  useEffect(() => {
    const onHash = (): void => {
      if (hashOpens()) {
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

  // The hand-off to the folders: they are open, so the Add field takes the focus.
  useEffect(() => {
    if (!pendingFocus || !foldersOpen || addRef.current === null) {
      return;
    }
    scrollToFolders();
    addRef.current.focus({ preventScroll: true });
    // The cards above can still grow. The folders come into view once more when the reads have settled.
    stopFolders.current();
    foldersWaiting.current = !drawnRef.current;
    if (foldersWaiting.current) {
      stopFolders.current = onFirstInput(() => {
        foldersWaiting.current = false;
      });
    }
    setPendingFocus(false);
  }, [pendingFocus, foldersOpen, folders.data]);

  // Return no cleanup from the hand-off above: it runs again when the pending focus turns false, and a cleanup would end the wait at once.
  useEffect(() => {
    if (!drawn || !foldersWaiting.current) {
      return;
    }
    foldersWaiting.current = false;
    stopFolders.current();
    scrollToFolders();
  }, [drawn]);
  useEffect(() => () => stopFolders.current(), []);

  const openFolders = (): void => {
    setFoldersOpen(true);
    setPendingFocus(true);
  };

  let body: ReactNode;
  if (engines.isError && isNotAvailable(engines.error)) {
    body = (
      <Notice kind="info" title={t("engines.notAvailable.title")}>
        {t("engines.notAvailable.body")}
      </Notice>
    );
  } else if (engines.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("engines.failed")}
        actions={
          <Button size="small" onClick={() => void engines.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, engines.error)}
      </Notice>
    );
  } else if (engines.data === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("engines.reading")}
      </p>
    );
  } else {
    const all = engines.data.engines;
    const recommended = all.find((engine) => engine.id === DEMO_ENGINE) ?? all.find((engine) => engine.id === RECOMMENDED_ENGINE);
    const others = all.filter((engine) => engine !== recommended);
    const modelsOf = (engine: Engine): number | null => (list === undefined ? null : modelCount(list, engine.id));
    const askedVersionOf = (engine: Engine): string => (asked !== null && asked.engine === engine.id ? asked.version : "");
    body = (
      <>
        {unknownAsked ? <p className={styles.quiet}>{t("engines.address.unknown")}</p> : null}
        {recommended === undefined ? null : (
          <Section title={t("engines.section.recommended")}>
            <div id={`engine-${recommended.id}`} tabIndex={-1}>
              <RecommendedCard
                engine={recommended}
                models={modelsOf(recommended)}
                copyActions={copyActions}
                installs={installs}
                askedVersion={askedVersionOf(recommended)}
                onUseCopy={openFolders}
                metaRead={metaRead}
              />
            </div>
          </Section>
        )}
        {others.length === 0 ? null : (
          <Section title={t("engines.list.title")}>
            <div className={styles.rows}>
              {others.map((engine) => (
                <EngineRow
                  key={engine.id}
                  engine={engine}
                  models={modelsOf(engine)}
                  copyActions={copyActions}
                  installs={installs}
                  asked={askedId === engine.id}
                  askedVersion={askedVersionOf(engine)}
                  onCloseAsked={closeAsked}
                  onUseCopy={openFolders}
                  metaRead={metaRead}
                />
              ))}
            </div>
          </Section>
        )}
      </>
    );
  }

  return (
    <div className={styles.engines}>
      {body}
      <div id="folders">
        <Disclosure
          variant="section"
          label={t("engines.folders.title")}
          description={t("engines.folders.summary")}
          problems={folderProblems}
          open={foldersOpen}
          onOpenChange={setFoldersOpen}
        >
          <FolderSettings addRef={addRef} />
        </Disclosure>
      </div>
    </div>
  );
}
