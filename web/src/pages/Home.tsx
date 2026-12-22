import { useMeta, useStreamStatus } from "../api/provider";
import type { StreamStatus } from "../api/events";
import type { DoctorReport } from "../api/types.gen";
import { SporkUpdateLink } from "../notify/SporkUpdateLink";
import { useT, type StringKey } from "../strings";
import { Status, type StatusTone } from "../ui/Badge";
import { formatAmount } from "../ui/format";
import { GradeCard } from "../ui/GradeCard";
import { LeaderList } from "../ui/LeaderList";
import { Link } from "../ui/Link";
import { Notice } from "../ui/Notice";
import { Disclosure } from "../ui/Disclosure";
import { attentionFindings, gradeOf, useDoctorReport } from "./doctor/report";
import { gpuMemory, useCurrentSample, useVitalsHistory } from "../vitals/vitalsData";
import { FirstSteps, useFirstStepsView } from "./home/FirstSteps";
import { ConnectTool } from "./home/ConnectTool";
import { LoadedModelCard } from "./home/LoadedModelCard";
import { MachineReadings } from "./home/MachineReadings";
import { SetupInvite } from "./setup/SetupInvite";
import { checklistShows, showFirstSteps } from "./home/firstStepsData";
import { inviteShows, useSetupState } from "./setup/setupState";
import { TodayNumbers } from "./usage/TodayNumbers";
import { UsageHistory } from "./usage/UsageHistory";
import { useUsageToday } from "./usage/usageDays";
import styles from "./Home.module.css";

const liveText: Readonly<Record<Exclude<StreamStatus, "off">, { tone: StatusTone; text: StringKey }>> = {
  connecting: { tone: "waiting", text: "live.connecting" },
  open: { tone: "good", text: "live.open" },
  down: { tone: "waiting", text: "live.down" },
};

/**
 * What this daemon is, from its meta route, and the state of the event
 * stream. A value that has not arrived shows as a dash, never as a guess.
 */
function AboutSpork() {
  const t = useT();
  const meta = useMeta();
  const stream = useStreamStatus();
  const data = meta.data;
  const live = stream === "off" ? null : liveText[stream];
  return (
    <Disclosure variant="section" label={t("home.about.title")} problems={meta.isError ? 1 : 0}>
      {meta.isError ? <Notice kind="failure" title={t("home.about.failed")} /> : null}
      <LeaderList
        unknownText={t("reading.none")}
        items={[
          {
            label: t("home.about.version"),
            value: data ? (
              data.spork_update ? (
                <>
                  {data.version} <SporkUpdateLink update={data.spork_update} />
                </>
              ) : (
                data.version
              )
            ) : null,
          },
          {
            label: t("home.about.controlPort"),
            value: data ? String(data.control_port) : null,
          },
          {
            label: t("home.about.gatewayPort"),
            value: data ? String(data.gateway_port) : null,
          },
          { label: t("home.about.home"), value: data ? <span className={styles.path}>{data.home}</span> : null },
          { label: t("home.about.live"), value: live ? <Status tone={live.tone}>{t(live.text)}</Status> : null },
        ]}
      />
      <p className={styles.hint}>
        <Link href="/about">{t("home.about.credits")}</Link>
      </p>
      <p className={styles.hint}>
        <Link href="/usage">{t("home.usage.log")}</Link>
      </p>
    </Disclosure>
  );
}

/**
 * The grade of the last doctor run, with the number of findings that need a
 * look and a link to Doctor. With no report yet, the card has no count.
 */
function DoctorGrade({ report }: { readonly report: DoctorReport | undefined }) {
  const t = useT();
  const count = attentionFindings(report).length;
  const countText =
    count === 0
      ? t("home.doctor.none")
      : count === 1
        ? t("home.doctor.one")
        : t("home.doctor.other", { count: formatAmount(count) });
  return (
    <div className={styles.grade}>
      {/* The grade card names itself, so it needs no section heading. Its own heading takes the level of two. */}
      <GradeCard
        grade={report ? gradeOf(report.grade) : null}
        {...(report ? { date: new Date(report.ran_at) } : {})}
        level={2}
      >
        {report ? <p className={styles.hint}>{countText}</p> : null}
        <Link href="/doctor">{t("action.openDoctor")}</Link>
      </GradeCard>
    </div>
  );
}

/**
 * Home: the invite to setup on a first run, the checklist, the loaded model,
 * the numbers of today, the usage by day and by model, the address for a tool,
 * the grade, the machine readings (closed) and what this Spork is. A new
 * machine shows the invite, the checklist and the empty card, and no number.
 * Each part reads its own service, and a part whose service does not exist
 * keeps its empty state and invents no number.
 */
export function Home() {
  const vitals = useVitalsHistory();
  const latest = vitals.samples[vitals.samples.length - 1] ?? null;
  const current = useCurrentSample(latest, vitals.updatedAt);
  const report = useDoctorReport().data;
  const view = useFirstStepsView();
  const invite = inviteShows(view, useSetupState().data);
  const today = useUsageToday();
  // A new machine has no number to show, and its checklist is the one path.
  const newMachine = view.kind === "steps" && showFirstSteps(view.steps);

  return (
    <div className={styles.home}>
      <SetupInvite view={view} />
      <FirstSteps view={view} />
      <LoadedModelCard memory={gpuMemory(current)} checklist={checklistShows(view)} primary={!invite} />
      {newMachine ? null : <TodayNumbers today={today} />}
      <div className={styles.columns}>
        <div className={styles.column}>{newMachine ? null : <UsageHistory today={today} />}</div>
        <div className={styles.column}>
          {newMachine ? null : <ConnectTool />}
          <DoctorGrade report={report} />
        </div>
      </div>
      <MachineReadings samples={vitals.samples} />
      <AboutSpork />
    </div>
  );
}
