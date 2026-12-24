// The setup page: the first run in six steps. Each step works in place with
// the hooks, routes and components of its own page. The person's choices
// (the skipped steps, a first reply here, and Finish) live on the daemon, so
// a reload, a restart or another device shows the same state. A choice shows
// once the daemon has saved it. A failed save says so and changes no step.

import { useState, type ReactNode } from "react";
import { useLocation } from "wouter";

import { useMeta } from "../../api/provider";
import { DoctorFail, type DoctorReport } from "../../api/types.gen";
import { ENGINE_INSTALL_FEATURE } from "../engines/installData";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { Link } from "../../ui/Link";
import { Markdown } from "../chat/Markdown";
import { splitThinking } from "../chat/chatStream";
import { AttentionList } from "../doctor/Attention";
import { attentionFindings, useDoctorReport } from "../doctor/report";
import { sizeText } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { fitKey } from "../discover/catalogFit";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/messages";
import { ConnectStep } from "./steps/ConnectStep";
import { EngineStep } from "./steps/EngineStep";
import { FolderStep } from "./steps/FolderStep";
import { LoadStep } from "./steps/LoadStep";
import { ModelStep } from "./steps/ModelStep";
import { ReplyStep } from "./steps/ReplyStep";
import { StepFrame, type StepView } from "./steps/StepFrame";
import { SETUP_ENGINE, type SetupFacts, type SetupStep, type SetupView, type StepId } from "./setupData";
import { useSetupReads } from "./setupReads";
import { markFinished, markReplied, skippedOf, useSaveSetupState, useSetupState, withSkipped } from "./setupState";
import styles from "./Setup.module.css";

/** The one line about the machine check, with a link to Doctor. A failed read says so, and reads again. */
function DoctorLine() {
  const t = useT();
  const report = useDoctorReport();
  const link = <Link href="/doctor">{t("action.openDoctor")}</Link>;
  if (report.isError) {
    return isNotAvailable(report.error) ? null : (
      <Notice
        kind="failure"
        live
        title={t("setup.doctor.failed")}
        actions={
          <Button size="small" onClick={() => void report.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, report.error)}
      </Notice>
    );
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
  if (grade === "") {
    return (
      <p className={styles.line}>
        {t("setup.doctor.noGrade")} {link}
      </p>
    );
  }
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

/** The reply of this visit: the model that replied, and its text. Only the fact of a reply is saved. */
interface Reply {
  readonly model: string;
  readonly text: string;
}

/** The page: the Doctor line, then the six steps, then a plain link out. */
export function Setup() {
  const t = useT();
  const [, navigate] = useLocation();
  const meta = useMeta();
  const saved = useSetupState();
  const save = useSaveSetupState();
  const [reply, setReply] = useState<Reply | null>(null);
  const skipped = skippedOf(saved.data);
  const reads = useSetupReads(skipped, saved.data?.replied === true);
  // The saved choices decide the current step, so the steps wait for their
  // read. A failed read shows the steps with no choice made.
  const choicesWaiting = saved.data === undefined && !saved.isError;
  const view: SetupView = choicesWaiting && reads.view.kind === "steps" ? { kind: "loading" } : reads.view;
  const features = meta.data?.features ?? [];
  const installs = features.includes(ENGINE_INSTALL_FEATURE);

  const skip = (id: StepId): void => save.mutate(withSkipped(id, true));
  const doStep = (id: StepId): void => save.mutate(withSkipped(id, false));
  const finish = (): void => save.mutate(markFinished, { onSuccess: () => navigate("/") });
  const replied = (model: string, text: string): void => {
    setReply({ model, text });
    save.mutate(markReplied);
  };

  return (
    <div className={styles.setup}>
      <DoctorLine />
      {saved.isError ? (
        <Notice
          kind="failure"
          live
          title={t("setup.state.failed")}
          actions={
            <Button size="small" onClick={() => void saved.refetch()}>
              {t("action.tryAgain")}
            </Button>
          }
        >
          {messageOf(t, saved.error)}
        </Notice>
      ) : null}
      {save.isError ? (
        <Notice kind="failure" live title={t("setup.save.failed")}>
          {messageOf(t, save.error)}
        </Notice>
      ) : null}
      {view.kind === "loading" ? (
        <p className={styles.quiet}>
          <Spinner size={16} /> {t("setup.reading")}
        </p>
      ) : null}
      {view.kind === "failed" ? (
        <Notice
          kind="failure"
          live
          title={t("setup.failed")}
          actions={
            <Button size="small" onClick={reads.retryPage}>
              {t("action.tryAgain")}
            </Button>
          }
        >
          {messageOf(t, view.error)}
        </Notice>
      ) : null}
      {view.kind === "steps" ? (
        <ol className={styles.steps}>
          {view.steps.map((step, index) => {
            const stepView = viewOf(step, view.current, skipped);
            return (
              <li key={step.id}>
                <StepFrame
                  index={index + 1}
                  id={step.id}
                  view={stepView}
                  doneText={doneText(t, step.id, view.facts, reply)}
                  footer={footerOf(t, step.id, view.current, reply, finish)}
                  failure={step.failure === undefined ? undefined : { error: step.failure.error, retry: reads.retry[step.id] }}
                  onSkip={() => skip(step.id)}
                  onDo={() => doStep(step.id)}
                >
                  {stepView === "current" ? (
                    <CurrentStep
                      id={step.id}
                      facts={view.facts}
                      installs={installs}
                      features={features}
                      onDo={doStep}
                      onReplied={replied}
                    />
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

/** The view of a step: done, not offered by this daemon, current, skipped, or later. */
function viewOf(step: SetupStep, current: StepId | null, skipped: readonly StepId[]): StepView {
  if (step.done) {
    return "done";
  }
  if (!step.offered) {
    return "off";
  }
  if (current === step.id) {
    return "current";
  }
  return skipped.includes(step.id) ? "skipped" : "later";
}

/** The one line of a done step, from the facts that show it. The reply names the model of this visit, so a later unload does not blank it. */
function doneText(t: Translate, id: StepId, facts: SetupFacts, reply: Reply | null): string | undefined {
  switch (id) {
    case "engine": {
      const name = facts.workingEngine?.name ?? "";
      return name === "" ? t("setup.engine.doneUnnamed") : t("home.start.engine.done", { engine: name });
    }
    case "folder": {
      // The folder step is done only with a folder, so the path is never empty.
      const free = facts.freeBytes === null ? null : sizeText(t, facts.freeBytes);
      return free === null
        ? t("setup.folder.done", { path: facts.folder })
        : t("setup.folder.doneFree", { path: facts.folder, free });
    }
    case "model":
      return t("home.start.model.done", { count: facts.served.length });
    case "load": {
      const model = facts.ready?.model_name ?? "";
      return model === "" ? t("setup.load.doneUnnamed") : t("home.start.load.done", { model });
    }
    case "reply": {
      const model = reply?.model ?? facts.ready?.model_name ?? "";
      return model === "" ? t("setup.reply.doneUnnamed") : t("setup.reply.done", { model });
    }
    case "connect": {
      const tool = facts.applied?.title ?? "";
      return tool === "" ? t("setup.connect.doneUnnamed") : t("home.start.connect.done", { tool });
    }
  }
}

/**
 * What a step keeps under its line: the reply of this visit under its done
 * line, and Finish on the connect step. Finish is the one primary button only
 * when no step is current, or when the current step is Connect. Finish
 * saves the choice, then opens Home.
 */
function footerOf(
  t: Translate,
  id: StepId,
  current: StepId | null,
  reply: Reply | null,
  onFinish: () => void,
): ReactNode {
  if (id === "reply" && reply !== null) {
    return <Markdown text={splitThinking(reply.text).reply} />;
  }
  if (id === "connect") {
    const primary = current === null || current === "connect";
    return (
      <div className={styles.actions}>
        <Button variant={primary ? "primary" : "plain"} onClick={onFinish}>
          {t("setup.connect.finish")}
        </Button>
      </div>
    );
  }
  return undefined;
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
  readonly onReplied: (model: string, text: string) => void;
}) {
  switch (id) {
    case "engine":
      return (
        <EngineStep
          basalt={facts.engines.find((engine) => engine.id === SETUP_ENGINE)}
          installs={installs}
          others={facts.engines.filter((engine) => engine.id !== SETUP_ENGINE)}
        />
      );
    case "folder":
      return <FolderStep saved={facts.folders} />;
    case "model":
      return (
        <ModelStep
          engines={facts.engines}
          freeBytes={facts.freeBytes}
          gpuBytes={facts.gpuBytes}
          features={features}
          labelsKey={fitKey(facts.instances, facts.engines)}
        />
      );
    case "load":
      return <LoadStep facts={facts} onDo={onDo} />;
    case "reply":
      return facts.ready === null ? (
        <ReplyNeedsLoad onDo={() => onDo("load")} />
      ) : (
        <ReplyStep instance={facts.ready} onReplied={onReplied} />
      );
    case "connect":
      return <ConnectStep />;
  }
}

/** The reply step when no model is loaded: a button goes back to the load step. */
function ReplyNeedsLoad({ onDo }: { readonly onDo: () => void }) {
  const t = useT();
  return (
    <>
      <p className={styles.quiet}>{t("setup.reply.needsLoad")}</p>
      <div className={styles.actions}>
        <Button onClick={onDo}>{t("setup.do")}</Button>
      </div>
    </>
  );
}
