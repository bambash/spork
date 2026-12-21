import { useMeta } from "../../api/provider";
import { useT, type StringKey } from "../../strings";
import { Status, type StatusTone } from "../../ui/Badge";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { useEngines } from "../engines/engineData";
import { useIntegrations } from "../integrations/integrationData";
import { useModelFolders } from "../models/library";
import { useFleet, useModels } from "../serve/fleet";
import {
  firstSteps,
  showFirstSteps,
  type FirstStep,
  type FirstStepsView,
  type Read,
  type StepState,
} from "./firstStepsData";
import styles from "./FirstSteps.module.css";

/** Reads what the steps need. A query that has not answered gives `data` undefined. */
function read<T>(query: { readonly data: T | undefined; readonly isError: boolean }): Read<T> {
  return { data: query.data, failed: query.isError };
}

/** The steps of Home, from the reads that the workbench already makes. */
export function useFirstStepsView(): FirstStepsView {
  const meta = useMeta();
  const engines = useEngines();
  const models = useModels();
  const folders = useModelFolders();
  const fleet = useFleet();
  const integrations = useIntegrations();
  return firstSteps({
    meta: read(meta),
    engines: read(engines),
    models: read(models),
    folders: read(folders),
    fleet: read(fleet),
    integrations: read(integrations),
  });
}

const stateKeys: Readonly<Record<StepState, StringKey>> = {
  done: "home.start.state.done",
  next: "home.start.state.next",
  later: "home.start.state.later",
};

const toneOf: Readonly<Record<StepState, StatusTone>> = {
  done: "good",
  next: "info",
  later: "neutral",
};

/** One step. Its state is a word, and it is in the name of the group for a screen reader. */
function StepItem({ step }: { readonly step: FirstStep }) {
  const t = useT();
  const title = t(step.title);
  const stateWord = t(stateKeys[step.state]);
  return (
    <li className={styles.step}>
      <div role="group" aria-label={`${title}: ${stateWord}`} className={styles.body}>
        <div className={styles.head}>
          <span className={styles.title}>{title}</span>
          <Status tone={toneOf[step.state]}>{stateWord}</Status>
        </div>
        <p className={styles.detail}>{t(step.detail.key, step.detail.vars)}</p>
        {step.action ? <Link href={step.action.href}>{t(step.action.key)}</Link> : null}
      </div>
    </li>
  );
}

/**
 * The checklist on Home. It shows while the engine or the model is not
 * there. It shows nothing while a read has not answered, and a failed read
 * says so instead of guessing.
 */
export function FirstSteps({ view }: { readonly view: FirstStepsView }) {
  const t = useT();
  if (view.kind === "failed") {
    return (
      <Section title={t("home.start.title")}>
        <Notice kind="failure" title={t("home.start.failed")} />
      </Section>
    );
  }
  if (view.kind !== "steps" || !showFirstSteps(view.steps)) {
    return null;
  }
  return (
    <Section title={t("home.start.title")}>
      <ol className={styles.list}>
        {view.steps.map((step) => (
          <StepItem key={step.id} step={step} />
        ))}
      </ol>
      <p>
        <Link href="/setup">{t("setup.open")}</Link>
      </p>
    </Section>
  );
}
