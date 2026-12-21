import { useRef, useState, type ReactNode } from "react";

import { useMeta } from "../../api/provider";
import { HubDownloadFailed, type HubDownload } from "../../api/types.gen";
import { useT } from "../../strings";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Checkbox } from "../../ui/Checkbox";
import { Dialog } from "../../ui/Dialog";
import { EmptyState } from "../../ui/EmptyState";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { messageOf } from "../serve/Serve";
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
  const [removeFiles, setRemoveFiles] = useState(false);
  const keep = useRef<HTMLButtonElement>(null);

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
                    {actionsOf(job.state).map((name) => (
                      <Button
                        key={name}
                        size="small"
                        aria-label={t(actionNamedKey(name), { name: nameOf(t, job) })}
                        disabled={action.isPending}
                        busy={action.isPending && action.variables?.id === job.id && action.variables.action === name}
                        onClick={() => {
                          if (name === "cancel") {
                            setRemoveFiles(false);
                            setCancelling(job);
                          } else {
                            action.mutate({ id: job.id, action: name });
                          }
                        }}
                      >
                        {t(actionKey(name))}
                      </Button>
                    ))}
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
      <Dialog
        open={cancelling !== null}
        onClose={() => setCancelling(null)}
        kind="confirm"
        title={t("downloads.cancel.title")}
        initialFocus={keep}
        actions={
          <>
            <Button ref={keep} onClick={() => setCancelling(null)}>
              {t("action.keepDownload")}
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                if (cancelling !== null) {
                  action.mutate({ id: cancelling.id, action: "cancel", removeFiles });
                }
                setCancelling(null);
              }}
            >
              {t("action.cancelDownload")}
            </Button>
          </>
        }
      >
        <p>{t("downloads.cancel.body", { name: cancelling === null ? "" : nameOf(t, cancelling) })}</p>
        <Checkbox
          label={t("downloads.cancel.remove")}
          checked={removeFiles}
          onChange={(event) => setRemoveFiles(event.target.checked)}
        />
      </Dialog>
    </Section>
  );
}
