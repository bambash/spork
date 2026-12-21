import { useT } from "../../strings";
import { Badge } from "../../ui/Badge";
import { formatDate } from "../../ui/format";
import { Link } from "../../ui/Link";
import { ModelCard } from "../discover/ModelCard";
import { InstallButton, TrustBadge, type ReleaseFlow } from "./ReleaseAction";
import { releaseInstallable } from "./installData";
import { sourceNameKey, unavailableKey } from "./repoData";
import styles from "./Engines.module.css";

/**
 * The part of the releases that sits in the closed details: the build and
 * its date, the licence line, the signed-mirror line, the notes of the newest
 * release, and the other releases with their install buttons.
 */
export function ReleaseDetails({ flow }: { readonly flow: ReleaseFlow }) {
  const t = useT();
  const { engine, data, newest, others } = flow;
  if (data === undefined) {
    return null;
  }
  const sourceKey = sourceNameKey(data.channel);
  const checkedAt = data.checked_at ? formatDate(new Date(data.checked_at)) : null;
  // A mirror of signed releases needs the acceptance, but the install checks the signature.
  const signedMirror = data.releases.some((release) => release.signed && !release.verified);

  return (
    <div className={styles.release}>
      {sourceKey !== undefined ? (
        <p className={styles.quiet}>{t("engines.release.source", { source: t(sourceKey) })}</p>
      ) : null}
      <p className={styles.quiet}>
        {checkedAt === null ? t("engines.release.neverChecked") : t("engines.release.checkedAt", { time: checkedAt })}
      </p>
      {data.libraries_licence !== undefined && data.libraries_licence !== "" ? (
        <p className={styles.quiet}>
          {/* Basalt downloads its libraries from NVIDIA when no copy has them. The upstream llama.cpp release carries them. */}
          {t(engine.id === "basalt" ? "engines.release.librariesNotice" : "engines.release.librariesIncluded", {
            engine: engine.name,
          })}{" "}
          <Link href={data.libraries_licence} external>
            {t("engines.release.librariesLicence")}
          </Link>
        </p>
      ) : null}
      {signedMirror ? <p className={styles.quiet}>{t("engines.release.signedMirror")}</p> : null}
      {newest !== null && newest.notes !== "" ? (
        <details>
          <summary>{t("engines.release.notes")}</summary>
          <ModelCard text={newest.notes} />
          {newest.notes_cut ? <p className={styles.quiet}>{t("engines.release.notesCut")}</p> : null}
        </details>
      ) : null}

      {others.length > 0 ? (
        <div className={styles.release}>
          <p className={styles.quiet}>{t("engines.release.others")}</p>
          <ul className={styles.copyList} aria-label={t("engines.release.others")}>
            {others.map((release) => (
              <li key={release.tag} className={styles.aside}>
                <InstallButton flow={flow} release={release} isNewest={false} />
                {release.prerelease ? <Badge>{t("engines.release.prerelease")}</Badge> : null}
                <TrustBadge release={release} />
                {releaseInstallable(release) ? null : <span className={styles.quiet}>{t(unavailableKey(release))}</span>}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </div>
  );
}
