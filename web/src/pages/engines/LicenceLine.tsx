import { useT } from "../../strings";
import { Link } from "../../ui/Link";
import styles from "./Engines.module.css";

/**
 * The licence of an engine, with a link to the sources and licences on the
 * About page. Null is a licence that is not recorded yet.
 */
export function LicenceLine({ licence }: { readonly licence: string | null }) {
  const t = useT();
  return (
    <p className={styles.quiet}>
      {licence === null ? t("engines.licence.notRecorded") : t("engines.licence.line", { licence })}{" "}
      <Link href="/about#engines">{t("engines.licence.sources")}</Link>
    </p>
  );
}
