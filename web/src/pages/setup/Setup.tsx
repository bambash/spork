// The setup page: the first run in six steps. Each step works in place with
// the hooks, routes and components of its own page. The page stores nothing:
// a skip holds for this visit, and a reply counts for this visit.

import { useState, type ReactNode } from "react";
import { useLocation } from "wouter";

import { useMeta } from "../../api/provider";
import { DoctorFail, type DoctorReport } from "../../api/types.gen";
import { ENGINE_INSTALL_FEATURE } from "../engines/installData";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { sizeText } from "../../ui/format";
import { AttentionList } from "../doctor/Attention";
import { attentionFindings, useDoctorReport } from "../doctor/report";
import { isNotAvailable } from "../serve/fleet";
import { ConnectStep } from "./steps/ConnectStep";
import { EngineStep } from "./steps/EngineStep";
import { FolderStep } from "./steps/FolderStep";
import { LoadStep } from "./steps/LoadStep";
import { ModelStep } from "./steps/ModelStep";
import { ReplyStep } from "./steps/ReplyStep";
import { StepFrame, type StepView } from "./steps/StepFrame";
import { SETUP_ENGINE, STEP_IDS, type SetupFacts, type StepId } from "./setupData";
import { useSetupView } from "./setupReads";
import styles from "./Setup.module.css";

/** The one line about the machine check, with a link to Doctor. A failed read says so plainly. */
function DoctorLine() {
  const t = useT();
  const report = useDoctorReport();
  const link = <Link href="/doctor">{t("action.openDoctor")}</Link>;
  if (report.isError) {
    return isNotAvailable(report.error) ? null : <Notice kind="failure" title={t("setup.doctor.failed")} />;
  }
  if (report.data === undefined) {
    return report.isPending ? (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("setup.doctor.reading")}
      </p>
    ) : (
      <p className={styles.line}>
        {t("setup.doctor.none")} {link}
      </p>
    );
  }
  return <DoctorResult report={report.data} link={link} />;
}

/** The result of Doctor: grade A or B is one quiet line, and grade C lists its failed checks. */
function DoctorResult({ report, link }: { readonly report: DoctorReport; readonly link: ReactNode }) {
  const t = useT();
  const grade = report.grade;
  if (grade === "C") {
    const failed = report.groups.flatMap((group) => group.findings).filter((finding) => finding.status === DoctorFail);
    return (
      <Notice kind="caution" title={t("setup.doctor.gradeC", { grade })} actions={link}>
        <AttentionList findings={failed} />
      </Notice>
    );
  }
  const count = attentionFindings(report).length;
  const text =
    count === 0
      ? t("setup.doctor.clean", { grade })
      : count === 1
        ? t("setup.doctor.one", { grade })
        : t("setup.doctor.many", { grade, count });
  return (
    <p className={styles.line}>
      {text} {link}
    </p>
  );
}

/** The page: the Doctor line, then the six steps, then a plain link out. */
export function Setup() {
  const t = useT();
  const [, navigate] = useLocation();
  const meta = useMeta();
  const [skipped, setSkipped] = useState<readonly StepId[]>([]);
  const [replied, setReplied] = useState(false);
  const view = useSetupView(skipped, replied);
  const features = meta.data?.features ?? [];
  const installs = features.includes(ENGINE_INSTALL_FEATURE);

  const skip = (id: StepId): void => setSkipped((current) => (current.includes(id) ? current : [...current, id]));
  const doStep = (id: StepId): void => setSkipped((current) => current.filter((item) => item !== id));

  return (
    <div className={styles.setup}>
      <DoctorLine />
      {view.kind === "loading" ? (
        <p className={styles.quiet}>
          <Spinner size={16} /> {t("setup.reading")}
        </p>
      ) : null}
      {view.kind === "failed" ? <Notice kind="failure" title={t("setup.failed")} /> : null}
      {view.kind === "steps" ? (
          <ol className={styles.steps}>
            {STEP_IDS.map((id, index) => {
              const facts = view.facts;
              const done = view.steps.find((step) => step.id === id)?.done === true;
              const stepView: StepView = done
                ? "done"
                : view.current === id
                  ? "current"
                  : skipped.includes(id)
                    ? "skipped"
                    : "later";
              return (
                <li key={id}>
                  <StepFrame
                    index={index + 1}
                    id={id}
                    view={stepView}
                    doneText={doneText(t, id, facts)}
                    footer={id === "connect" ? <FinishButton onFinish={() => navigate("/")} /> : undefined}
                    onSkip={() => skip(id)}
                    onDo={() => doStep(id)}
                  >
                    {stepView === "current" ? (
                      <CurrentStep id={id} facts={facts} installs={installs} features={features} onDo={doStep} onReplied={() => setReplied(true)} />
                    ) : null}
                  </StepFrame>
                </li>
              );
            })}
          </ol>
      ) : null}
      <p className={styles.quiet}>
        <Link href="/">{t("setup.leave")}</Link>
      </p>
    </div>
  );
}

/** The one line of a done step, from the facts that show it. */
function doneText(t: ReturnType<typeof useT>, id: StepId, facts: SetupFacts | undefined): string | undefined {
  if (facts === undefined) {
    return undefined;
  }
  switch (id) {
    case "engine":
      return t("home.start.engine.done", { engine: facts.workingEngine?.name ?? "" });
    case "folder":
      return facts.freeBytes === null
        ? t("setup.folder.done", { path: facts.folder })
        : t("setup.folder.doneFree", { path: facts.folder, free: sizeOf(t, facts.freeBytes) });
    case "model":
      return t("home.start.model.done", { count: facts.served.length });
    case "load":
      return t("home.start.load.done", { model: facts.ready?.model_name ?? "" });
    case "reply":
      return t("setup.reply.done", { model: facts.ready?.model_name ?? "" });
    case "connect":
      return t("home.start.connect.done", { tool: facts.applied?.title ?? "" });
  }
}

/** The controls of the current step. */
function CurrentStep({
  id,
  facts,
  installs,
  features,
  onDo,
  onReplied,
}: {
  readonly id: StepId;
  readonly facts: SetupFacts;
  readonly installs: boolean;
  readonly features: readonly string[];
  readonly onDo: (id: StepId) => void;
  readonly onReplied: () => void;
}) {
  switch (id) {
    case "engine":
      return <EngineStep basalt={facts.engines.find((engine) => engine.id === SETUP_ENGINE)} installs={installs} />;
    case "folder":
      return <FolderStep saved={facts.folders} />;
    case "model":
      return <ModelStep engines={facts.engines} freeBytes={facts.freeBytes} features={features} />;
    case "load":
      return <LoadStep facts={facts} onDo={onDo} />;
    case "reply":
      return facts.ready === null ? <ReplyNeedsLoad /> : <ReplyStep instance={facts.ready} onReplied={onReplied} />;
    case "connect":
      return <ConnectStep />;
  }
}

/** The reply step when no model is loaded: the load step was skipped. */
function ReplyNeedsLoad() {
  const t = useT();
  return <p className={styles.quiet}>{t("setup.reply.needsLoad")}</p>;
}

/** Finish leaves setup for Home. In this slice nothing is stored. */
function FinishButton({ onFinish }: { readonly onFinish: () => void }) {
  const t = useT();
  return (
    <div className={styles.actions}>
      <Button variant="primary" onClick={onFinish}>
        {t("setup.connect.finish")}
      </Button>
    </div>
  );
}

/** The text of a size, for a free space. */
function sizeOf(t: ReturnType<typeof useT>, bytes: number): string {
  return sizeText(t, bytes) ?? t("reading.none");
}
