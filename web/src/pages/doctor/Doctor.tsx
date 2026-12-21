import { useCallback, useEffect, useRef, useState } from "react";

import { DoctorFail, DoctorWarn, type DoctorFinding } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { COPIED_MS } from "../../ui/Command";
import { EmptyState } from "../../ui/EmptyState";
import { GradeCard } from "../../ui/GradeCard";
import { IconCheck, IconCopy } from "../../ui/icons";
import { LeaderList } from "../../ui/LeaderList";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { Finding } from "./Finding";
import type { FixOutcome } from "./FixFlow";
import { countByStatus, gradeOf, reportText, STATUS_ORDER, statusView, useDoctorReport, useRunDoctor } from "./report";
import styles from "./Doctor.module.css";

type CopyState = "idle" | "copied" | "byHand";

/** The place of the findings that need attention. A group has its own id. */
const ATTENTION_PLACE = "#attention";

/** What the page keeps for a fix that the person used: where its finding sits, and the result of the last step. */
interface FixHold {
  readonly place: string;
  readonly outcome: FixOutcome | null;
}

/** The order of the findings that need attention: a failure before a warning. */
function attentionRank(finding: DoctorFinding): number {
  return finding.status === DoctorFail ? 0 : finding.status === DoctorWarn ? 1 : 2;
}

/** A finding needs attention when its status is warn or fail. */
function needsAttention(finding: DoctorFinding): boolean {
  return finding.status === DoctorWarn || finding.status === DoctorFail;
}

/**
 * The button that copies the report as plain text. Where the browser does
 * not let the page write to the clipboard, the report shows below, selected,
 * so the user can copy it by hand.
 */
function CopyReport({ text }: { readonly text: string }) {
  const t = useT();
  const textRef = useRef<HTMLPreElement>(null);
  const [state, setState] = useState<CopyState>("idle");

  useEffect(() => {
    if (state !== "copied") {
      return;
    }
    const timer = setTimeout(() => setState("idle"), COPIED_MS);
    return () => clearTimeout(timer);
  }, [state]);

  useEffect(() => {
    if (state !== "byHand") {
      return;
    }
    const node = textRef.current;
    const selection = window.getSelection();
    if (node && selection) {
      const range = document.createRange();
      range.selectNodeContents(node);
      selection.removeAllRanges();
      selection.addRange(range);
    }
  }, [state]);

  const copy = (): void => {
    const clipboard = navigator.clipboard as Clipboard | undefined;
    if (!clipboard) {
      setState("byHand");
      return;
    }
    clipboard.writeText(text).then(
      () => setState("copied"),
      () => setState("byHand"),
    );
  };

  return (
    <>
      <Button icon={state === "copied" ? <IconCheck size={16} /> : <IconCopy size={16} />} onClick={copy}>
        {state === "copied" ? t("command.copied") : t("action.copyReport")}
      </Button>
      {/* Read out after a click, so the user hears what happened. */}
      <p className="visually-hidden" role="status">
        {state === "copied" ? t("command.copied") : state === "byHand" ? t("command.copyByHand") : null}
      </p>
      {state === "byHand" ? (
        <pre ref={textRef} className={styles.reportText}>
          {text}
        </pre>
      ) : null}
    </>
  );
}

/**
 * The Doctor page: the grade card with the reason and the count of findings
 * by status, a fresh run, the report as text, and the findings in their
 * groups with their fixes. The page holds up without the doctor service.
 */
export function Doctor() {
  const t = useT();
  const report = useDoctorReport();
  const run = useRunDoctor();
  // A finding whose fix the person used stays where it is, with its result, for as long as the page is open.
  const [holds, setHolds] = useState<Readonly<Record<string, FixHold>>>({});
  const holdFix = useCallback(
    (check: string, place: string) =>
      setHolds((previous) => (previous[check] ? previous : { ...previous, [check]: { place, outcome: null } })),
    [],
  );
  const setFixOutcome = useCallback(
    (check: string, outcome: FixOutcome | null) =>
      setHolds((previous) => ({
        ...previous,
        [check]: { place: previous[check]?.place ?? ATTENTION_PLACE, outcome },
      })),
    [],
  );

  if (report.isError && isNotAvailable(report.error)) {
    return (
      <div className={styles.doctor}>
        <Notice kind="info" title={t("doctor.notAvailable.title")}>
          {t("doctor.notAvailable.body")}
        </Notice>
      </div>
    );
  }
  if (report.isError) {
    return (
      <div className={styles.doctor}>
        <Notice
          kind="failure"
          title={t("doctor.readFailed")}
          actions={
            <Button size="small" onClick={() => void report.refetch()}>
              {t("action.tryAgain")}
            </Button>
          }
        >
          {messageOf(t, report.error)}
        </Notice>
      </div>
    );
  }
  const data = report.data;
  if (data === undefined) {
    return (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("doctor.reading")}
      </p>
    );
  }

  const counts = countByStatus(data);
  // Each finding sits in the place it was used in, or else where its status puts it.
  const placeOf = (finding: DoctorFinding, groupId: string): string =>
    holds[finding.check]?.place ?? (needsAttention(finding) ? ATTENTION_PLACE : groupId);
  const fixProps = (finding: DoctorFinding, place: string) => ({
    fixOutcome: holds[finding.check]?.outcome ?? null,
    onFixUse: () => holdFix(finding.check, place),
    onFixOutcome: (outcome: FixOutcome | null) => setFixOutcome(finding.check, outcome),
  });
  const placed = data.groups.flatMap((group) =>
    group.findings.map((finding) => ({ finding, group: group.id, place: placeOf(finding, group.id) })),
  );
  const attention = placed
    .filter((item) => item.place === ATTENTION_PLACE)
    .sort((a, b) => attentionRank(a.finding) - attentionRank(b.finding));
  // A group shows its findings that do not need attention. Those are compact.
  const others = data.groups
    .map((group) => ({ ...group, items: placed.filter((item) => item.place === group.id) }))
    .filter((group) => group.items.length > 0);
  return (
    <div className={styles.doctor}>
      <div className={styles.summary}>
        <GradeCard grade={gradeOf(data.grade)} date={new Date(data.ran_at)} level={2} />
        <div className={styles.facts}>
          <p className={styles.reason}>{data.grade_reason}</p>
          <div role="group" aria-label={t("doctor.counts")}>
            <LeaderList
              unknownText={t("reading.none")}
              items={STATUS_ORDER.map((status) => ({
                label: t(statusView(status).text),
                value: String(counts[status] ?? 0),
              }))}
            />
          </div>
          <div className={styles.actions}>
            <Button busy={run.isPending} onClick={() => run.mutate()}>
              {t("action.runAgain")}
            </Button>
            <CopyReport text={reportText(data, t)} />
          </div>
          {run.isError ? (
            <Notice kind="failure" live title={t("doctor.runFailed")}>
              {messageOf(t, run.error)}
            </Notice>
          ) : null}
        </div>
      </div>
      {data.groups.length === 0 ? <EmptyState title={t("doctor.empty")} /> : null}
      <Section title={t("doctor.attention.title")}>
        {attention.length > 0 ? (
          <ul className={styles.findings}>
            {attention.map(({ finding }) => (
              <Finding key={finding.check} finding={finding} {...fixProps(finding, ATTENTION_PLACE)} />
            ))}
          </ul>
        ) : (
          <p className={styles.quiet}>{t("doctor.attention.none")}</p>
        )}
      </Section>
      {others.map((group) => (
        <Section key={group.id} title={group.title}>
          <ul className={styles.findings}>
            {group.items.map(({ finding }) => (
              <Finding key={finding.check} finding={finding} compact {...fixProps(finding, group.id)} />
            ))}
          </ul>
        </Section>
      ))}
    </div>
  );
}
