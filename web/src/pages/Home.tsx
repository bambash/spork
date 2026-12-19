import { useT } from "../strings";
import { EmptyState } from "../ui/EmptyState";
import { GradeCard } from "../ui/GradeCard";
import { Link } from "../ui/Link";
import { Plate, PlateBar } from "../ui/Plate";
import { Section } from "../ui/Section";
import styles from "./Home.module.css";

/**
 * Home, in its first form: the sections it will hold, each in its empty
 * state. It shows no number, because nothing has been read from the machine
 * yet. The sections fill in when the workbench gets its data.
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
      </div>
    </div>
  );
}
