import { useLocation } from "wouter";

import { EngineStateFailed, type Engine } from "../../../api/types.gen";
import { useT } from "../../../strings";
import { Disclosure } from "../../../ui/Disclosure";
import { Link } from "../../../ui/Link";
import { Notice } from "../../../ui/Notice";
import { engineLicence } from "../../about/notices";
import { LicenceLine } from "../../engines/LicenceLine";
import { purposeKey } from "../../engines/engineData";
import { ReleaseAction, ReleaseDialogs, useReleaseFlow } from "../../engines/ReleaseAction";
import { hasNoRepository, offersReleases, useEngineRepository, useReleaseChannels } from "../../engines/repoData";
import { messageOf } from "../../serve/Serve";
import { isNotAvailable } from "../../serve/fleet";
import { SETUP_ENGINE } from "../setupData";
import styles from "../Setup.module.css";

/**
 * The engine step: Basalt, and only Basalt. Its install is the one of the
 * Engines tab: the same releases, the same checksum rule, the same
 * repository, and the same dialogs. A broken copy sends the person to Engines.
 */
export function EngineStep({
  basalt,
  installs,
  others,
}: {
  readonly basalt: Engine | undefined;
  readonly installs: boolean;
  /** The engines other than Basalt. Only those whose repository has a channel are named. */
  readonly others: readonly Engine[];
}) {
  const t = useT();
  if (basalt === undefined) {
    return <p className={styles.quiet}>{t("setup.engine.missing")}</p>;
  }
  if (basalt.state === EngineStateFailed) {
    return (
      <>
        <Notice kind="caution" title={t("home.start.engine.broken", { engine: basalt.name })}>
          <Link href="/models/engines">{t("prep.engine.open")}</Link>
        </Notice>
      </>
    );
  }
  if (!installs) {
    return (
      <p className={styles.quiet}>
        {t("setup.engine.noInstall")} <Link href="/models/engines">{t("prep.engine.open")}</Link>
      </p>
    );
  }
  return <BasaltInstall engine={basalt} others={others} />;
}

/** Joins the names of the engines with "or", as the line of the other engines reads. */
const disjunction = new Intl.ListFormat("en", { style: "long", type: "disjunction" });

/**
 * The install of Basalt: the release action and its dialogs, and the other
 * engines behind a closed disclosure. An engine is named only when its
 * repository answers with a channel and no problem.
 */
function BasaltInstall({ engine, others }: { readonly engine: Engine; readonly others: readonly Engine[] }) {
  const t = useT();
  const [, navigate] = useLocation();
  const repo = useEngineRepository(engine.id, true);
  const offered = offersReleases(repo.data);
  const flow = useReleaseFlow(engine, true, offered);
  const licence = engineLicence(engine.id);
  const repoFailed = repo.isError && !hasNoRepository(repo.error) && !isNotAvailable(repo.error);
  const channels = useReleaseChannels(others.map((other) => other.id));
  const named = others.filter((other) => channels.has(other.id)).map((other) => other.name);
  return (
    <>
      <p className={styles.quiet}>{t(purposeKey(engine.id))}</p>
      {engine.id === SETUP_ENGINE && licence !== undefined ? <LicenceLine licence={licence} /> : null}
      {repoFailed ? (
        <Notice kind="failure" title={t("engines.repo.readFailed")}>
          {messageOf(t, repo.error)}
        </Notice>
      ) : null}
      <ReleaseAction flow={flow} primary onAccept={() => navigate("/models/engines")} />
      {offered ? <ReleaseDialogs flow={flow} /> : null}
      <Disclosure label={t("setup.engine.other")}>
        <p className={styles.quiet}>
          <Link href="/models/engines#folders">{t("setup.engine.addFolder")}</Link>
        </p>
        {named.length > 0 ? (
          <p className={styles.quiet}>
            <Link href="/models/engines">{t("setup.engine.installOther", { engines: disjunction.format(named) })}</Link>
          </p>
        ) : null}
      </Disclosure>
    </>
  );
}
