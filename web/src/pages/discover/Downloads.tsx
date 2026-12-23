import { useState, type ReactNode } from "react";

import { useMeta } from "../../api/provider";
import { HubDownloadFailed, type HubDownload } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { EmptyState } from "../../ui/EmptyState";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { messageOf } from "../serve/Serve";
import { CancelDownload } from "./CancelDownload";
import {
  actionKey,
  actionNamedKey,
  actionsOf,
  DOWNLOADS_FEATURE,
  nameOf,
  ordered,
  progressText,
  speedText,
  stateKey,
  stateTone,
  timeLeftText,
  useDownloadAction,
  useHubDownloads,
} from "./downloadData";
import styles from "./Discover.module.css";

/**
 * The downloads of the Hub: the one that runs with its progress, speed and
 * time left, the waiting and paused ones, and the finished, failed and
 * cancelled ones, each with its actions. A cancel asks first, and can remove
 * the files. It shows nothing when the daemon has no download manager.
 */
export function Downloads() {
  const t = useT();
  const meta = useMeta();
  const enabled = meta.data?.features.includes(DOWNLOADS_FEATURE) ?? false;
  const list = useHubDownloads(enabled);
  const action = useDownloadAction();
  const [cancelling, setCancelling] = useState<HubDownload | null>(null);

  if (!enabled) {
    return null;
  }

  let body: ReactNode;
  if (list.isPending) {
    body = (
      <p className={styles.status}>
        <Spinner size={16} /> {t("downloads.reading")}
      </p>
    );
  } else if (list.isError) {
    body = (
      <Notice kind="failure" title={t("downloads.error")}>
        {messageOf(t, list.error)}
      </Notice>
    );
  } else if (list.data.downloads.length === 0) {
    body = <EmptyState title={t("downloads.empty.title")}>{t("downloads.empty.hint")}</EmptyState>;
  } else {
    body = (
      <Table caption={t("downloads.caption")} stack>
        <THead>
          <TR>
            <TH>{t("downloads.col.model")}</TH>
            <TH>{t("downloads.col.state")}</TH>
            <TH>{t("downloads.col.progress")}</TH>
            <TH>{t("downloads.col.speed")}</TH>
            <TH>{t("downloads.col.actions")}</TH>
          </TR>
        </THead>
        <TBody>
          {ordered(list.data.downloads).map((job) => (
            <TR key={job.id}>
              <TD label={t("downloads.col.model")}>
                {nameOf(t, job)}
                {job.state === HubDownloadFailed && job.failure ? (
                  <p className={styles.hint}>{job.failure.message}</p>
                ) : null}
              </TD>
              <TD label={t("downloads.col.state")}>
                <Badge tone={stateTone(job.state)}>{t(stateKey(job.state))}</Badge>
              </TD>
              <TD label={t("downloads.col.progress")}>{progressText(t, job)}</TD>
              <TD label={t("downloads.col.speed")}>
                {[speedText(t, job), timeLeftText(t, job)].filter((part) => part !== "").join(" · ")}
              </TD>
              <TD label={t("downloads.col.actions")}>
                {actionsOf(job.state).length === 0 ? null : (
                  <span className={styles.badges}>
                    {actionsOf(job.state).map((name) => {
                      // The kept button is one of pause, resume and retry, and cancel is the other. A new state of the
                      // download can arrive before the answer, so the button is matched by its kind, not by its word.
                      const pressed =
                        action.isPending &&
                        action.variables?.id === job.id &&
                        (action.variables.action === "cancel") === (name === "cancel");
                      return (
                        <Button
                          // Pause, Resume and Retry are one button that changes its word, so it keeps the focus.
                          key={name === "cancel" ? "cancel" : "main"}
                          size="small"
                          aria-label={t(actionNamedKey(name), { name: nameOf(t, job) })}
                          disabled={action.isPending && !pressed}
                          busy={pressed}
                          onClick={() => {
                            if (name === "cancel") {
                              setCancelling(job);
                            } else {
                              action.mutate({ id: job.id, action: name });
                            }
                          }}
                        >
                          {t(actionKey(name))}
                        </Button>
                      );
                    })}
                  </span>
                )}
              </TD>
            </TR>
          ))}
        </TBody>
      </Table>
    );
  }

  return (
    <Section title={t("discover.downloads.title")}>
      {action.isError ? (
        <Notice kind="failure" live title={t("downloads.actionFailed")}>
          {messageOf(t, action.error)}
        </Notice>
      ) : null}
      {body}
      <CancelDownload
        job={cancelling}
        onClose={() => setCancelling(null)}
        onCancel={(job, removeFiles) => {
          action.mutate({ id: job.id, action: "cancel", removeFiles });
          setCancelling(null);
        }}
      />
    </Section>
  );
}
