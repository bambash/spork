import { useId, useState } from "react";

import type { DoctorFinding } from "../../api/types.gen";
import { useT } from "../../strings";
import { Status } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { LeaderList } from "../../ui/LeaderList";
import { statusView } from "./report";
import { FixFlow } from "./FixFlow";
import styles from "./Doctor.module.css";

/** Props of a finding. */
export interface FindingProps {
  readonly finding: DoctorFinding;
}

/**
 * One finding of the doctor, as an item of its group: the title, the status
 * as an icon and a word, the summary, the explanation, the field note, the
 * evidence on request, and the fix when the check has one. The field note is
 * text, because the workbench has no viewer for the field notes.
 */
export function Finding({ finding }: FindingProps) {
  const t = useT();
  const titleId = useId();
  const evidenceId = useId();
  const [showEvidence, setShowEvidence] = useState(false);
  const view = statusView(finding.status);
  return (
    <li className={styles.finding} aria-labelledby={titleId}>
      <div className={styles.head}>
        <h3 id={titleId} className={styles.title}>
          {finding.title}
        </h3>
        <Status tone={view.tone}>{t(view.text)}</Status>
      </div>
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
      {finding.fix ? <FixFlow fix={finding.fix} /> : null}
    </li>
  );
}
