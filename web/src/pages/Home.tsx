import { useMeta, useStreamStatus } from "../api/provider";
import type { StreamStatus } from "../api/events";
import { useT, type StringKey } from "../strings";
import { Status, type StatusTone } from "../ui/Badge";
import { EmptyState } from "../ui/EmptyState";
import { GradeCard } from "../ui/GradeCard";
import { LeaderList } from "../ui/LeaderList";
import { Link } from "../ui/Link";
import { Notice } from "../ui/Notice";
import { Plate, PlateBar } from "../ui/Plate";
import { Section } from "../ui/Section";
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
    <Section title={t("home.about.title")}>
      {meta.isError ? <Notice kind="failure" title={t("home.about.failed")} /> : null}
      <LeaderList
        unknownText={t("reading.none")}
        items={[
          { label: t("home.about.version"), value: data ? data.version : null },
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
    </Section>
  );
}

/**
 * Home: what is served, the memory, what needs attention, the grade, the
 * vitals, and what this Spork is. A section whose service does not exist yet
 * keeps its empty state and invents no number.
 */
export function Home() {
  const t = useT();
  return (
    <div className={styles.home}>
      <div className={styles.column}>
        <Section title={t("home.serving.title")}>
          <EmptyState
            title={t("home.serving.empty")}
            action={<Link href="/models">{t("action.openModels")}</Link>}
          >
            {t("home.serving.hint")}
          </EmptyState>
        </Section>

        <Section title={t("home.plate.title")}>
          <Plate label={t("home.plate.title")}>
            <PlateBar label={t("home.plate.gpu")} limit={null} />
            <PlateBar label={t("home.plate.ram")} limit={null} />
          </Plate>
          <p className={styles.hint}>{t("home.plate.hint")}</p>
        </Section>

        <Section title={t("home.attention.title")}>
          <EmptyState title={t("home.attention.empty")}>{t("home.attention.hint")}</EmptyState>
        </Section>
      </div>

      <div className={styles.column}>
        {/* The grade card names itself, so it needs no section heading. Its
            own heading takes the level of one. */}
        <div className={styles.grade}>
          <GradeCard grade={null} level={2}>
            <Link href="/doctor">{t("action.openDoctor")}</Link>
          </GradeCard>
          <p className={styles.hint}>{t("home.grade.hint")}</p>
        </div>

        <Section title={t("home.vitals.title")}>
          <EmptyState title={t("home.vitals.empty")}>{t("home.vitals.hint")}</EmptyState>
        </Section>

        <AboutSpork />
      </div>
    </div>
  );
}
