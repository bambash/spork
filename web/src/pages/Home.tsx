import { useMeta, useStreamStatus } from "../api/provider";
import type { StreamStatus } from "../api/events";
import { InstanceReady, type Vitals } from "../api/types.gen";
import { SporkUpdateLink } from "../notify/SporkUpdateLink";
import { useT, type StringKey } from "../strings";
import { Status, type StatusTone } from "../ui/Badge";
import { EmptyState } from "../ui/EmptyState";
import { GradeCard } from "../ui/GradeCard";
import { LeaderList } from "../ui/LeaderList";
import { Link } from "../ui/Link";
import { Meter } from "../ui/Meter";
import { Notice } from "../ui/Notice";
import { Plate, PlateBar } from "../ui/Plate";
import { Disclosure } from "../ui/Disclosure";
import { Section } from "../ui/Section";
import { AttentionList } from "./doctor/Attention";
import { attentionFindings, gradeOf, useDoctorReport } from "./doctor/report";
import { commitCharge, gpuMemory, useVitals, windowsRam, type UsedOfTotal } from "../vitals/vitalsData";
import { FirstSteps, useFirstStepsView } from "./home/FirstSteps";
import { SetupInvite } from "./setup/SetupInvite";
import { checklistShows, servable } from "./home/firstStepsData";
import { VitalsReadings } from "./home/VitalsReadings";
import { InstanceTicket } from "./serve/InstanceTicket";
import { currentInstance, useFleet } from "./serve/fleet";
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
    </Disclosure>
  );
}

/**
 * What the fleet serves: the instance that Serve shows, with links to Serve
 * and to Chat. The empty state shows only when there is no such instance.
 */
function NowServing({ serveReady, checklistShows }: { readonly serveReady: boolean; readonly checklistShows: boolean }) {
  const t = useT();
  const fleet = useFleet();
  const instance = currentInstance(fleet.data?.instances ?? []);
  return (
    <Section title={t("home.serving.title")}>
      {instance ? (
        <InstanceTicket instance={instance}>
          <Link href="/serve">{t("action.openServe")}</Link>
          <Link href="/chat">{t("action.openChat")}</Link>
          {instance.state === InstanceReady ? <Link href="/integrations">{t("action.connectClient")}</Link> : null}
        </InstanceTicket>
      ) : (
        <EmptyState
          title={t("home.serving.empty")}
          action={
            checklistShows ? undefined : serveReady ? (
              <Link href="/serve">{t("action.openServe")}</Link>
            ) : (
              <Link href="/models">{t("action.openModels")}</Link>
            )
          }
        >
          {t("home.serving.hint")}
        </EmptyState>
      )}
    </Section>
  );
}

/**
 * The memory, from the last vitals sample: one bar for the GPU memory and one
 * for Windows RAM, each with what is in use, and the commit charge against
 * the commit limit. A bar without a reading says so and never shows zero.
 */
function MemoryPlate({ sample }: { readonly sample: Vitals | null }) {
  const t = useT();
  const inUse = t("home.plate.inUse");
  const bar = (reading: UsedOfTotal | null) =>
    reading === null
      ? { limit: null }
      : { limit: reading.total, segments: [{ id: "used", label: inUse, bytes: reading.used }] };
  const commit = commitCharge(sample);
  return (
    <Section title={t("home.plate.title")}>
      <Plate label={t("home.plate.title")}>
        <PlateBar label={t("home.plate.gpu")} {...bar(gpuMemory(sample))} />
        <PlateBar label={t("home.plate.ram")} {...bar(windowsRam(sample))} />
      </Plate>
      <Meter label={t("home.plate.commit")} value={commit?.used ?? null} max={commit?.total ?? 0} />
      <p className={styles.hint}>{t("home.plate.hint")}</p>
    </Section>
  );
}

/**
 * Home: the invite to setup on a first run, what is served, the memory,
 * what needs attention, the grade, the vitals, and what this Spork is. The
 * vitals and the plate follow the
 * sampler while the page is shown. The grade and the findings that need
 * attention come from the last report of the doctor; the daemon runs the
 * checks once when it has no report yet. A section whose service does not
 * exist yet keeps its empty state and invents no number.
 */
export function Home() {
  const t = useT();
  const samples = useVitals();
  const latest = samples[samples.length - 1] ?? null;
  const report = useDoctorReport().data;
  const findings = attentionFindings(report);
  const view = useFirstStepsView();
  return (
    <div className={styles.home}>
      <div className={styles.column}>
        <SetupInvite view={view} />
        <FirstSteps view={view} />

        <NowServing serveReady={servable(view)} checklistShows={checklistShows(view)} />

        <MemoryPlate sample={latest} />

        <Section title={t("home.attention.title")}>
          {findings.length > 0 ? (
            <AttentionList findings={findings} />
          ) : (
            <EmptyState title={t("home.attention.empty")}>{t("home.attention.hint")}</EmptyState>
          )}
        </Section>
      </div>

      <div className={styles.column}>
        {/* The grade card names itself, so it needs no section heading. Its
            own heading takes the level of one. */}
        <div className={styles.grade}>
          <GradeCard
            grade={report ? gradeOf(report.grade) : null}
            {...(report ? { date: new Date(report.ran_at) } : {})}
            level={2}
          >
            <Link href="/doctor">{t("action.openDoctor")}</Link>
          </GradeCard>
          <p className={styles.hint}>{t("home.grade.hint")}</p>
        </div>

        <Section title={t("home.vitals.title")}>
          <VitalsReadings samples={samples} />
        </Section>

        <AboutSpork />
      </div>
    </div>
  );
}
