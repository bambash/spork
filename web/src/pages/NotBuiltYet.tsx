import { useT } from "../strings";
import { EmptyState } from "../ui/EmptyState";
import { Link } from "../ui/Link";
import styles from "./NotBuiltYet.module.css";

/** Props of the "not built yet" page. */
export interface NotBuiltYetProps {
  /** What the page will hold, in one literal sentence. */
  readonly summary: string;
}

/**
 * The shared page for a route that has no page yet. It says so plainly, and
 * says what the page will hold. It shows no pretend content.
 */
export function NotBuiltYet({ summary }: NotBuiltYetProps) {
  const t = useT();
  return (
    <div className={styles.frame}>
      <EmptyState
        voice
        title={t("notbuilt.headline")}
        action={<Link href="/">{t("action.backHome")}</Link>}
      >
        <p>{t("notbuilt.body")}</p>
        <p className={styles.summary}>{summary}</p>
      </EmptyState>
    </div>
  );
}
