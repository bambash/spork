import type { ReactNode } from "react";

import { useMeta } from "../../api/provider";
import { EngineStateNotFound, type Engine } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge, Status } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { formatAmount } from "../../ui/format";
import { LeaderList, type LeaderItem } from "../../ui/LeaderList";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { isNotAvailable, useModels } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { CopyList } from "./CopyList";
import { ENGINE_COPIES_FEATURE, modelCount, purposeKey, stateLabel, useEngines } from "./engineData";
import { ENGINE_INSTALL_FEATURE, useEngineReleases } from "./installData";
import styles from "./Engines.module.css";
import { FolderSettings } from "./FolderSettings";
import { RepositoryPanel } from "./RepositoryPanel";

/** The Advanced badge of an engine whose install facts say it suits users who know it. The facts come with the releases. */
function AdvancedBadge({ engineId }: { readonly engineId: string }) {
  const t = useT();
  const releases = useEngineReleases(engineId);
  return releases.data?.install.advanced === true ? <Badge>{t("engines.advanced")}</Badge> : null;
}

/** One engine: what it is for, the copy that Spork found, and the models it would serve. */
function EngineCard({
  engine,
  models,
  copyActions,
  installs,
}: {
  readonly engine: Engine;
  readonly models: number | null;
  readonly copyActions: boolean;
  readonly installs: boolean;
}) {
  const t = useT();
  const state = stateLabel(engine.state);
  const found = engine.state !== EngineStateNotFound;
  const facts: LeaderItem[] = [
    { label: t("engines.fact.formats"), value: engine.formats.map((format) => format.toUpperCase()).join(", ") },
  ];
  if (found) {
    facts.push(
      { label: t("engines.fact.folder"), value: <span className={styles.path}>{engine.folder}</span> },
      {
        label: t("engines.fact.program"),
        value: engine.program === "" ? null : <span className={styles.path}>{engine.program}</span>,
      },
      { label: t("engines.fact.version"), value: engine.version === "" ? null : engine.version },
    );
  }
  return (
    <Card
      title={engine.name}
      aside={
        <span className={styles.aside}>
          {installs ? <AdvancedBadge engineId={engine.id} /> : null}
          <Status tone={state.tone}>{t(state.key)}</Status>
        </span>
      }
    >
      <p className={styles.text}>{t(purposeKey(engine.id))}</p>
      <LeaderList items={facts} unknownText={t("engines.unknown")} />
      {engine.problem !== "" && engine.installations.length === 0 ? <p className={styles.text}>{engine.problem}</p> : null}
      <CopyList engine={engine} actions={copyActions} />
      {installs ? <RepositoryPanel engine={engine} /> : null}
      {found ? null : <p className={styles.quiet}>{t("engines.notFound.hint")}</p>}
      {models === null ? null : (
        <p className={styles.quiet}>
          {t("engines.models", { count: formatAmount(models) })} <Link href="/models">{t("action.openModels")}</Link>
        </p>
      )}
    </Card>
  );
}

/** The Engines page: the engines that Spork knows, the copy of each, and the folders it looks in. */
export function Engines() {
  const t = useT();
  const engines = useEngines();
  const models = useModels();
  const meta = useMeta();
  const copyActions = meta.data?.features.includes(ENGINE_COPIES_FEATURE) ?? false;
  const installs = meta.data?.features.includes(ENGINE_INSTALL_FEATURE) ?? false;
  const list = models.data?.models;

  let body: ReactNode;
  if (engines.isError && isNotAvailable(engines.error)) {
    body = (
      <Notice kind="info" title={t("engines.notAvailable.title")}>
        {t("engines.notAvailable.body")}
      </Notice>
    );
  } else if (engines.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("engines.failed")}
        actions={
          <Button size="small" onClick={() => void engines.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, engines.error)}
      </Notice>
    );
  } else if (engines.data === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("engines.reading")}
      </p>
    );
  } else {
    body = (
      <div className={styles.cards}>
        {engines.data.engines.map((engine) => (
          <EngineCard
            key={engine.id}
            engine={engine}
            models={list === undefined ? null : modelCount(list, engine.id)}
            copyActions={copyActions}
            installs={installs}
          />
        ))}
      </div>
    );
  }

  return (
    <div className={styles.engines}>
      <Section title={t("engines.list.title")}>{body}</Section>
      <Section title={t("engines.folders.title")}>
        <FolderSettings />
      </Section>
    </div>
  );
}
