import type { DoctorFinding } from "../../api/types.gen";
import { useT } from "../../strings";
import { Status } from "../../ui/Badge";
import { Link } from "../../ui/Link";
import { statusView } from "./report";
import styles from "./Doctor.module.css";

/** Props of the list of findings that need attention. */
export interface AttentionListProps {
  readonly findings: readonly DoctorFinding[];
}

/** The findings that need attention, for Home: each with its status in words and a link to the Doctor page. */
export function AttentionList({ findings }: AttentionListProps) {
  const t = useT();
  return (
    <ul className={styles.attention}>
      {findings.map((finding) => {
        const view = statusView(finding.status);
        return (
          <li key={finding.check} className={styles.attentionItem}>
            <Status tone={view.tone}>{t(view.text)}</Status>
            <Link href="/doctor">{finding.summary}</Link>
          </li>
        );
      })}
    </ul>
  );
}
