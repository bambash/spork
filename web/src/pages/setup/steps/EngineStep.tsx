import { useCallback, useEffect, useState } from "react";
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
import { hasNoRepository, offersReleases, useEngineRepository } from "../../engines/repoData";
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
 * Reads the repository of one other engine and reports whether it has a channel. It renders nothing.
 * A read that has not answered, or has failed, reports false: the engine is not named.
 */
function ChannelReport({
  engineId,
  onAnswer,
}: {
  readonly engineId: string;
  readonly onAnswer: (engineId: string, channel: boolean) => void;
}) {
  const repo = useEngineRepository(engineId);
  const channel = repo.data?.has_channel === true;
  useEffect(() => {
    onAnswer(engineId, channel);
  }, [engineId, channel, onAnswer]);
  return null;
}

/** The install of Basalt: the release action and its dialogs, and the other engines behind a closed disclosure. */
function BasaltInstall({ engine, others }: { readonly engine: Engine; readonly others: readonly Engine[] }) {
  const t = useT();
  const [, navigate] = useLocation();
  const repo = useEngineRepository(engine.id, true);
  const offered = offersReleases(repo.data);
  const flow = useReleaseFlow(engine, true, offered);
  const licence = engineLicence(engine.id);
  const repoFailed = repo.isError && !hasNoRepository(repo.error) && !isNotAvailable(repo.error);
  const [channels, setChannels] = useState<ReadonlySet<string>>(() => new Set());
  const onAnswer = useCallback((engineId: string, channel: boolean) => {
    setChannels((prev) => {
      if (prev.has(engineId) === channel) {
        return prev;
      }
      const next = new Set(prev);
      if (channel) {
        next.add(engineId);
      } else {
        next.delete(engineId);
      }
      return next;
    });
  }, []);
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
      {others.map((other) => (
        <ChannelReport key={other.id} engineId={other.id} onAnswer={onAnswer} />
      ))}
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
