import { useId, useState, type ReactNode } from "react";

import type { DoctorFinding } from "../../api/types.gen";
import { useT } from "../../strings";
import { Status } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { LeaderList } from "../../ui/LeaderList";
import { statusView } from "./report";
import { FixFlow, type FixOutcome } from "./FixFlow";
import styles from "./Doctor.module.css";

const noop = (): void => undefined;

/** Props of a finding. */
export interface FindingProps {
  readonly finding: DoctorFinding;
  /**
   * Compact: the title and the status are a button that opens the rest in
   * place. Use it for a passing finding. A finding that needs attention is
   * never compact.
   */
  readonly compact?: boolean | undefined;
  /** The result of the fix of this finding, kept by the page. */
  readonly fixOutcome?: FixOutcome | null | undefined;
  /** Called when the person starts the fix. */
  readonly onFixUse?: (() => void) | undefined;
  /** Called with the result of each step of the fix. */
  readonly onFixOutcome?: ((outcome: FixOutcome | null) => void) | undefined;
}

/**
 * One finding of the doctor, as an item of its group: the title, the status
 * as an icon and a word, the summary, the explanation, the field note, the
 * evidence on request, and the fix when the check has one. The field note is
 * text, because the workbench has no viewer for the field notes.
 */
export function Finding({ finding, compact = false, fixOutcome = null, onFixUse, onFixOutcome }: FindingProps) {
  const t = useT();
  const titleId = useId();
  const evidenceId = useId();
  const [showEvidence, setShowEvidence] = useState(false);
  const view = statusView(finding.status);

  const details: ReactNode = (
    <>
      <p>{finding.summary}</p>
      {finding.explanation ? <p className={styles.explanation}>{finding.explanation}</p> : null}
      {finding.field_note ? (
        <p className={styles.note}>{t("doctor.finding.fieldNote", { note: finding.field_note })}</p>
      ) : null}
      {finding.evidence.length > 0 ? (
        <div className={styles.evidence}>
          <Button
            size="small"
            variant="quiet"
            aria-expanded={showEvidence}
            aria-controls={evidenceId}
            onClick={() => setShowEvidence((shown) => !shown)}
          >
            {showEvidence ? t("action.hideEvidence") : t("action.showEvidence")}
          </Button>
          <div id={evidenceId} hidden={!showEvidence}>
            {showEvidence ? (
              <LeaderList
                unknownText={t("reading.none")}
                items={finding.evidence.map((item) => ({ label: item.label, value: item.value }))}
              />
            ) : null}
          </div>
        </div>
      ) : null}
      {finding.fix ? (
        <FixFlow
          fix={finding.fix}
          outcome={fixOutcome}
          onUse={onFixUse ?? noop}
          onOutcome={onFixOutcome ?? noop}
        />
      ) : null}
    </>
  );

  if (compact) {
    return (
      <li className={styles.finding}>
        <Disclosure label={finding.title} status={<Status tone={view.tone}>{t(view.text)}</Status>} lazy>
          {details}
        </Disclosure>
      </li>
    );
  }

  return (
    <li className={styles.finding} aria-labelledby={titleId}>
      <div className={styles.head}>
        <h3 id={titleId} className={styles.title}>
          {finding.title}
        </h3>
        <Status tone={view.tone}>{t(view.text)}</Status>
      </div>
      {details}
    </li>
  );
}
