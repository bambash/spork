import { useEffect, useRef, type ReactNode } from "react";
import type { UseQueryResult } from "@tanstack/react-query";

import { useMeta } from "../../api/provider";
import { HubChoiceCheckpoint, HubFileProjector, type HubCard, type HubChoice, type HubRepo } from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { formatAmount, sizeText } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { messageOf } from "../serve/Serve";
import { kindKey, useHubCard, useHubRepo } from "./discoverData";
import { DOWNLOADS_FEATURE, downloadRequest, inList, useAddDownload, useHubDownloads } from "./downloadData";
import { ModelCard } from "./ModelCard";
import styles from "./Discover.module.css";

/** Props of the view of one repo. */
export interface RepoViewProps {
  /** The repo ID: owner/name. */
  readonly repo: string;
  /** Goes back to the results of the search. */
  readonly onBack: () => void;
  /** What the view shows after the model card: the download list. */
  readonly after?: ReactNode;
}

/**
 * One repo: its facts, the choices of a download with their files and
 * sizes, and its model card. With the download manager each choice has a
 * Download button, and `after` shows the download list.
 */
export function RepoView({ repo, onBack, after }: RepoViewProps) {
  const t = useT();
  const back = useRef<HTMLButtonElement>(null);
  const detail = useHubRepo(repo);
  const card = useHubCard(repo, detail.isSuccess);

  // The results are gone from the page, so the focus moves to the way back.
  useEffect(() => {
    back.current?.focus();
  }, []);

  let facts: ReactNode;
  if (detail.isPending) {
    facts = (
      <p className={styles.status}>
        <Spinner size={16} /> {t("discover.repo.reading")}
      </p>
    );
  } else if (detail.isError) {
    facts = (
      <Notice kind="failure" title={t("discover.repo.error")}>
        {messageOf(t, detail.error)}
      </Notice>
    );
  } else {
    facts = <RepoFacts repo={detail.data} />;
  }

  return (
    <div className={styles.discover}>
      <div>
        <Button ref={back} onClick={onBack}>
          {t("action.backToResults")}
        </Button>
      </div>
      <Section title={repo}>{facts}</Section>
      {detail.isSuccess ? (
        <>
          <Section title={t("discover.choices.title")}>
            <Choices repo={detail.data} />
          </Section>
          <Section title={t("discover.card.title")}>
            <CardPanel card={card} />
          </Section>
        </>
      ) : null}
      {after}
    </div>
  );
}

/** The licence, the access, the token and the revision of a repo, and a note on a gate. */
function RepoFacts({ repo }: { readonly repo: HubRepo }) {
  const t = useT();
  const rows: readonly (readonly [StringKey, string])[] = [
    ["discover.repo.license", repo.license === "" ? t("discover.repo.licenseNone") : repo.license],
    ["discover.repo.access", t(repo.gated ? "discover.repo.gated" : "discover.repo.open")],
    ["discover.repo.token", t(repo.token_present ? "discover.repo.tokenPresent" : "discover.repo.tokenMissing")],
    ["discover.repo.revision", repo.revision],
    ["discover.repo.commit", repo.commit === "" ? t("discover.cell.none") : repo.commit],
  ];
  return (
    <>
      <dl className={styles.facts}>
        {rows.map(([key, value]) => (
          <div key={key} className={styles.fact}>
            <dt>{t(key)}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      {repo.gated ? (
        <Notice
          kind="caution"
          title={t(repo.token_present ? "discover.gated.token.title" : "discover.gated.noToken.title")}
        >
          {t(repo.token_present ? "discover.gated.token.body" : "discover.gated.noToken.body")}
        </Notice>
      ) : null}
      {repo.skipped_files > 0 ? (
        <p className={styles.hint}>{t("discover.repo.skipped", { count: formatAmount(repo.skipped_files) })}</p>
      ) : null}
    </>
  );
}

/** The choices of a download, each with its files and its size, and its Download button with the download manager. */
function Choices({ repo }: { readonly repo: HubRepo }) {
  const t = useT();
  const meta = useMeta();
  const downloads = meta.data?.features.includes(DOWNLOADS_FEATURE) ?? false;
  const list = useHubDownloads(downloads);
  const add = useAddDownload();
  if (repo.choices.length === 0) {
    return <EmptyState title={t("discover.choices.empty")} />;
  }
  return (
    <>
      {add.isError ? (
        <Notice kind="failure" live title={t("downloads.addFailed")}>
          {messageOf(t, add.error)}
        </Notice>
      ) : null}
      {add.isSuccess ? (
        <Notice kind="success" live title={t("downloads.added.title")}>
          {t("downloads.added.body")}
        </Notice>
      ) : null}
      <Table caption={t("discover.choices.caption")}>
        <THead>
          <TR>
            <TH>{t("discover.col.kind")}</TH>
            <TH>{t("discover.col.choice")}</TH>
            <TH>{t("discover.col.files")}</TH>
            <TH numeric>{t("discover.col.size")}</TH>
            {downloads ? <TH>{t("discover.col.download")}</TH> : null}
          </TR>
        </THead>
        <TBody>
          {repo.choices.map((choice) => (
            <TR key={choice.id}>
              <TD>{t(kindKey(choice.kind))}</TD>
              <TD>
                {choice.kind === HubChoiceCheckpoint ? t("discover.choice.checkpoint") : choice.label}
                {choice.complete ? null : (
                  <>
                    {" "}
                    <Badge tone="caution">{t("discover.choice.incomplete")}</Badge>
                  </>
                )}
              </TD>
              <TD>
                <ul className={styles.files}>
                  {choice.files.map((file) => (
                    <li key={file.path}>
                      <span className={styles.path}>{file.path}</span>
                      {file.role === HubFileProjector ? (
                        <>
                          {" "}
                          <Badge>{t("discover.file.projector")}</Badge>
                        </>
                      ) : null}
                    </li>
                  ))}
                </ul>
              </TD>
              <TD numeric>{sizeText(t, choice.size_bytes) ?? t("reading.none")}</TD>
              {downloads ? (
                <TD>
                  <DownloadButton
                    choice={choice}
                    listed={inList(list.data, repo, choice.id)}
                    busy={add.isPending && add.variables?.choice === choice.id}
                    onDownload={() => add.mutate(downloadRequest(repo, choice.id))}
                  />
                </TD>
              ) : null}
            </TR>
          ))}
        </TBody>
      </Table>
      <p className={styles.hint}>{t(downloads ? "discover.choices.folder" : "discover.choices.noDownloads")}</p>
    </>
  );
}

/** Props of the Download button of a choice. */
interface DownloadButtonProps {
  readonly choice: HubChoice;
  /** The choice is in the download list and has not finished or been cancelled. */
  readonly listed: boolean;
  readonly busy: boolean;
  readonly onDownload: () => void;
}

/** The Download button of a choice, turned off with its reason when the choice cannot download now. */
function DownloadButton({ choice, listed, busy, onDownload }: DownloadButtonProps) {
  const t = useT();
  const reason = !choice.complete
    ? t("discover.download.incomplete")
    : listed
      ? t("discover.download.inList")
      : null;
  return (
    <>
      <Button size="small" disabled={reason !== null} busy={busy} onClick={onDownload}>
        {t("action.download")}
      </Button>
      {reason === null ? null : <span className={styles.hint}> {reason}</span>}
    </>
  );
}

/** The model card, or the state of its read. */
function CardPanel({ card }: { readonly card: UseQueryResult<HubCard> }) {
  const t = useT();
  if (card.isPending) {
    return (
      <p className={styles.status}>
        <Spinner size={16} /> {t("discover.card.reading")}
      </p>
    );
  }
  if (card.isError) {
    return (
      <Notice kind="failure" title={t("discover.card.error")}>
        {messageOf(t, card.error)}
      </Notice>
    );
  }
  if (!card.data.present) {
    return <p className={styles.hint}>{t("discover.card.none")}</p>;
  }
  return (
    <>
      <p className={styles.hint}>{t("discover.card.note")}</p>
      <ModelCard text={card.data.text} />
    </>
  );
}
