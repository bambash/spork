// The Prep section of the Models page: what Spork can convert, the plan of a
// conversion, the start and the cancel of a job, the job that runs or ended
// last, and the history of the jobs.

import { useEffect, useRef, useState, type ReactNode } from "react";

import {
  CodePrepConverterMissing,
  PrepConverterDownload,
  PrepConverterNotSupported,
  PrepConverterReady,
  PrepJobDone,
  PrepNoticeNoDrafter,
  PrepWarningSlowerPack,
  type PrepJob,
  type PrepOverview,
  type PrepPlan,
} from "../../../api/types.gen";
import { useT } from "../../../strings";
import { Button } from "../../../ui/Button";
import { Command } from "../../../ui/Command";
import { Dialog } from "../../../ui/Dialog";
import { EmptyState } from "../../../ui/EmptyState";
import { formatDate, sizeText } from "../../../ui/format";
import { LeaderList, type LeaderItem } from "../../../ui/LeaderList";
import { Link } from "../../../ui/Link";
import { Notice } from "../../../ui/Notice";
import { Select } from "../../../ui/Select";
import { Spinner } from "../../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../../ui/Table";
import { messageOf } from "../../serve/Serve";
import {
  blockerText,
  commandText,
  durationText,
  endedAfter,
  isPrepMissing,
  jobSizeText,
  lastEndedJob,
  noticeKey,
  recipeKey,
  recipeLabel,
  recipeVersions,
  refusalText,
  runningJob,
  sourcesWithRecipes,
  stateKey,
  useCancelPrep,
  usePrep,
  usePrepPlan,
  usePrepTopics,
  useStartPrep,
  versionWithoutRecipe,
} from "./prepData";
import { FinishedJob, RunningJob } from "./PrepJobView";
import styles from "./Prep.module.css";

/** The Basalt copy that prep uses, and the state of its converter. */
function EngineLine({ overview }: { readonly overview: PrepOverview }) {
  const t = useT();
  const { version, converter } = overview.engine;
  if (version === "") {
    return (
      <p className={styles.quiet}>
        {t("prep.engine.none")} <Link href="/models/engines">{t("prep.engine.open")}</Link>
      </p>
    );
  }
  // The body shows the reason when no recipe supports this version, so this line is left out.
  if (versionWithoutRecipe(overview)) {
    return null;
  }
  let note: string | null = null;
  if (converter === PrepConverterReady) {
    note = t("prep.converter.ready");
  } else if (converter === PrepConverterDownload) {
    note = t("prep.converter.download", { version });
  } else if (converter === PrepConverterNotSupported) {
    note = t("prep.converter.notSupported", { version });
  }
  return (
    <div className={styles.engine}>
      <p>{t("prep.engine.version", { version })}</p>
      {note !== null ? <p className={styles.quiet}>{note}</p> : null}
    </div>
  );
}

/** The plan of a conversion: its facts, its command, its notices and its blockers, and the button that starts it. */
function PlanView({
  plan,
  canStart,
  onStart,
}: {
  readonly plan: PrepPlan;
  readonly canStart: boolean;
  readonly onStart: () => void;
}) {
  const t = useT();
  const items: LeaderItem[] = [
    { label: t("prep.plan.output"), value: plan.output_name },
    { label: t("prep.plan.size"), value: sizeText(t, plan.estimate_bytes) },
    { label: t("prep.plan.space"), value: sizeText(t, plan.need_free_bytes) },
    { label: t("prep.plan.free"), value: sizeText(t, plan.free_bytes) },
    { label: t("prep.plan.time"), value: durationText(t, plan.estimate_seconds) ?? t("prep.plan.time.unknown") },
    // Zero is the need of a system where it is not measured (Linux). It shows as not known.
    { label: t("prep.plan.ram"), value: plan.need_ram_bytes > 0 ? sizeText(t, plan.need_ram_bytes) : null },
    { label: t("prep.plan.ramNow"), value: sizeText(t, plan.available_ram_bytes) },
  ];
  return (
    <div className={styles.plan}>
      <h3 className={styles.subhead}>{t("prep.plan.title")}</h3>
      <LeaderList items={items} unknownText={t("prep.plan.unknown")} />
      {plan.output_path !== "" ? <p className={styles.path}>{plan.output_path}</p> : null}
      <Command command={commandText(plan.command)} label={t("prep.plan.command")} />
      <Notice kind="caution" title={t("prep.notice.noDrafter")} actions={<Link href="/models/discover">{t("prep.notice.discover")}</Link>} />
      <Notice kind="caution" title={t("prep.notice.long")}>
        <p>{t("prep.notice.power")}</p>
        <p>{t("prep.notice.source")}</p>
      </Notice>
      {plan.notices
        .filter((code) => code !== PrepNoticeNoDrafter)
        .map((code) => {
          const key = noticeKey(code);
          return key === null ? null : <Notice key={code} kind="caution" title={t(key)} />;
        })}
      {plan.blockers.map((blocker, index) => (
        <Notice key={`${blocker.code}-${index}`} kind="failure" title={blockerText(t, blocker, plan.recipe_id)} />
      ))}
      <div className={styles.actions}>
        <Button variant="primary" disabled={!canStart} onClick={onStart}>
          {t("prep.start")}
        </Button>
      </div>
    </div>
  );
}

/** The history of the jobs, newest first, and the drafter notice of a done pack that the daemon marks as slower. */
function History({ overview }: { readonly overview: PrepOverview }) {
  const t = useT();
  if (overview.jobs.length === 0) {
    return <p className={styles.quiet}>{t("prep.history.empty")}</p>;
  }
  const slower = overview.jobs.some(
    (job) => job.state === PrepJobDone && job.warnings.includes(PrepWarningSlowerPack),
  );
  return (
    <>
      <Table caption={t("prep.history.title")}>
        <THead>
          <TR>
            <TH>{t("prep.history.recipe")}</TH>
            <TH>{t("prep.history.model")}</TH>
            <TH>{t("prep.history.state")}</TH>
            <TH numeric>{t("prep.history.size")}</TH>
            <TH>{t("prep.history.date")}</TH>
          </TR>
        </THead>
        <TBody>
          {overview.jobs.map((job) => (
            <TR key={job.id}>
              <TD>{t(recipeKey(job.recipe_id), { id: job.recipe_id })}</TD>
              <TD>{job.source_title}</TD>
              <TD>{t(stateKey(job.state))}</TD>
              <TD numeric>{jobSizeText(t, job) ?? t("reading.none")}</TD>
              <TD>{formatDate(new Date(job.started_at)) ?? t("reading.none")}</TD>
            </TR>
          ))}
        </TBody>
      </Table>
      {slower ? <Notice kind="caution" title={t("prep.notice.noDrafter")} /> : null}
    </>
  );
}

/**
 * The part of the section that needs the overview: the form, the plan, the
 * jobs and the history. `openedAt` is when the page opened: a job that ended
 * before it is shown without an announcement.
 */
function PrepBody({ overview, openedAt }: { readonly overview: PrepOverview; readonly openedAt: number }) {
  const t = useT();
  const sources = sourcesWithRecipes(overview);
  const running = runningJob(overview.jobs);
  const ended = lastEndedJob(overview.jobs);
  const [sourceId, setSourceId] = useState("");
  const [recipeId, setRecipeId] = useState("");
  /** The plan whose confirm dialog is open. The dialog starts exactly this plan. */
  const [confirmFor, setConfirmFor] = useState<PrepPlan | null>(null);
  const [cancelling, setCancelling] = useState<PrepJob | null>(null);
  const plan = usePrepPlan();
  const start = useStartPrep();
  const cancel = useCancelPrep();
  // A request in flight is never sent twice, even when two clicks land before the page re-renders.
  const startInFlight = useRef(false);
  const cancelInFlight = useRef(false);
  // The notice takes the focus only after a Check of this page that meets a version with no recipe.
  const noticeRef = useRef<HTMLDivElement>(null);
  const focusNotice = useRef(false);

  const source = sources.find((entry) => entry.model_id === sourceId) ?? sources[0] ?? null;
  const recipes = source?.recipes ?? [];
  const recipe = recipes.includes(recipeId) ? recipeId : (recipes[0] ?? "");
  // The version of the default copy has no recipe, so no model can be chosen.
  const noRecipe = versionWithoutRecipe(overview);
  const planned = plan.data;
  // The plan on screen counts only while it is for the choice on screen. A
  // refetch that removes the chosen model makes it stale.
  const checked: PrepPlan | undefined =
    planned !== undefined && source !== null && planned.model_id === source.model_id && planned.recipe_id === recipe
      ? planned
      : undefined;
  const stale = !noRecipe && planned !== undefined && checked === undefined;

  // The Check button leaves the page with the notice, so the focus moves to the notice.
  useEffect(() => {
    if (noRecipe && focusNotice.current) {
      focusNotice.current = false;
      noticeRef.current?.focus();
    }
  }, [noRecipe]);
  const confirmed = confirmFor !== null && checked === confirmFor ? confirmFor : null;
  const confirmedTitle =
    confirmed === null ? "" : (overview.sources.find((entry) => entry.model_id === confirmed.model_id)?.title ?? confirmed.model_id);

  // A new choice makes the plan and the last start stale.
  const choose = (model: string, recipeChoice: string) => {
    setSourceId(model);
    setRecipeId(recipeChoice);
    setConfirmFor(null);
    plan.reset();
    start.reset();
  };

  const onStart = () => {
    if (checked === undefined || startInFlight.current) {
      return;
    }
    start.reset();
    setConfirmFor(checked);
  };

  const confirmStart = () => {
    if (confirmed === null || startInFlight.current) {
      return;
    }
    startInFlight.current = true;
    start.mutate(
      { model_id: confirmed.model_id, recipe_id: confirmed.recipe_id },
      {
        onSuccess: () => {
          setConfirmFor(null);
          plan.reset();
        },
        onSettled: () => {
          startInFlight.current = false;
        },
      },
    );
  };

  const confirmCancel = () => {
    if (cancelling === null || cancelInFlight.current) {
      return;
    }
    cancelInFlight.current = true;
    cancel.mutate(cancelling.id, {
      onSuccess: () => setCancelling(null),
      onSettled: () => {
        cancelInFlight.current = false;
      },
    });
  };

  const canStart = checked !== undefined && checked.blockers.length === 0 && running === null;

  return (
    <>
      {noRecipe ? (
        <div ref={noticeRef} tabIndex={-1}>
          <Notice
            kind="caution"
            live={planned !== undefined}
            title={t("prep.version.noRecipe", {
              version: overview.engine.version,
              versions: recipeVersions(overview).join(", "),
            })}
            actions={<Link href="/models/engines">{t("prep.engine.open")}</Link>}
          />
        </div>
      ) : sources.length === 0 ? (
        <EmptyState title={t("prep.empty")}>{t("prep.emptyHint")}</EmptyState>
      ) : (
        <div className={styles.form}>
          <Select
            label={t("prep.source")}
            hint={t("prep.source.hint")}
            value={source?.model_id ?? ""}
            options={sources.map((entry) => ({ value: entry.model_id, label: entry.title }))}
            onChange={(event) => {
              const next = sources.find((entry) => entry.model_id === event.target.value) ?? null;
              choose(event.target.value, next?.recipes[0] ?? "");
            }}
          />
          <Select
            label={t("prep.recipe")}
            value={recipe}
            options={recipes.map((id) => ({ value: id, label: recipeLabel(t, id, overview.recipes) }))}
            onChange={(event) => choose(source?.model_id ?? "", event.target.value)}
          />
          <Button
            disabled={source === null || recipe === ""}
            busy={plan.isPending}
            onClick={() => {
              if (source !== null) {
                focusNotice.current = true;
                plan.mutate(
                  { model_id: source.model_id, recipe_id: recipe },
                  {
                    onSuccess: (result) => {
                      focusNotice.current = result.blockers.some((blocker) => blocker.code === CodePrepConverterMissing);
                    },
                    onError: () => {
                      focusNotice.current = false;
                    },
                  },
                );
              }
            }}
          >
            {t("prep.check")}
          </Button>
        </div>
      )}
      {plan.isError ? (
        <Notice kind="failure" live title={t("prep.plan.failed")}>
          {refusalText(t, plan.error, plan.variables?.recipe_id)}
        </Notice>
      ) : null}
      {stale ? <Notice kind="caution" live title={t("prep.plan.stale")} /> : null}
      {checked !== undefined ? <PlanView plan={checked} canStart={canStart} onStart={onStart} /> : null}
      {confirmed !== null ? (
        <Dialog
          open
          onClose={() => {
            if (!start.isPending) {
              setConfirmFor(null);
            }
          }}
          kind="confirm"
          title={t("prep.confirm.title")}
          actions={
            <>
              <Button disabled={start.isPending} onClick={() => setConfirmFor(null)}>
                {t("prep.confirm.cancel")}
              </Button>
              <Button variant="primary" busy={start.isPending} onClick={confirmStart}>
                {t("prep.confirm.start")}
              </Button>
            </>
          }
        >
          <p>{t("prep.confirm.body", { source: confirmedTitle, output: confirmed.output_name })}</p>
          <p>{t("prep.notice.power")}</p>
          {start.isError ? (
            <Notice kind="failure" live title={t("prep.startFailed")}>
              {refusalText(t, start.error, start.variables?.recipe_id)}
            </Notice>
          ) : null}
        </Dialog>
      ) : null}
      {running !== null ? (
        <RunningJob
          job={running}
          onCancel={() => {
            cancel.reset();
            setCancelling(running);
          }}
        />
      ) : ended !== null ? (
        <FinishedJob job={ended} live={endedAfter(ended, openedAt)} />
      ) : null}
      {cancelling !== null ? (
        <Dialog
          open
          onClose={() => {
            if (!cancel.isPending) {
              setCancelling(null);
            }
          }}
          kind="confirm"
          title={t("prep.job.cancelConfirm.title")}
          actions={
            <>
              <Button disabled={cancel.isPending} onClick={() => setCancelling(null)}>
                {t("prep.job.cancelConfirm.no")}
              </Button>
              <Button variant="destructive" busy={cancel.isPending} onClick={confirmCancel}>
                {t("prep.job.cancelConfirm.yes")}
              </Button>
            </>
          }
        >
          <p>{t("prep.job.cancelConfirm.body")}</p>
          {cancel.isError ? (
            <Notice kind="failure" live title={t("prep.job.cancelFailed")}>
              {refusalText(t, cancel.error)}
            </Notice>
          ) : null}
        </Dialog>
      ) : null}
      <h3 className={styles.subhead}>{t("prep.history.title")}</h3>
      <History overview={overview} />
    </>
  );
}

/** The Prep section: it reads the overview, and it says when the daemon has no prep service. */
export function PrepSection() {
  const t = useT();
  const prep = usePrep();
  usePrepTopics();
  // The moment the page opened. It tells a result that ended before from one that ended while the page was open.
  const [openedAt] = useState(() => Date.now());
  let body: ReactNode;
  if (prep.isError && isPrepMissing(prep.error)) {
    body = (
      <Notice kind="info" title={t("prep.notAvailable.title")}>
        {t("prep.notAvailable.body")}
      </Notice>
    );
  } else if (prep.isPending) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("prep.reading")}
      </p>
    );
  } else if (prep.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("prep.failed")}
        actions={
          <Button size="small" onClick={() => void prep.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, prep.error)}
      </Notice>
    );
  } else {
    body = (
      <>
        <EngineLine overview={prep.data} />
        <PrepBody overview={prep.data} openedAt={openedAt} />
      </>
    );
  }
  return (
    <div className={styles.section}>
      <p className={styles.quiet}>{t("prep.caption")}</p>
      {body}
    </div>
  );
}
