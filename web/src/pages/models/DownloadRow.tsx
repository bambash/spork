import { useState } from "react";

import { HubDownloadFailed, type HubDownload } from "../../api/types.gen";
import { CancelDownload } from "../discover/CancelDownload";
import { actionKey, actionNamedKey, actionsOf, nameOf, progressText, stateKey, stateTone, useDownloadAction } from "../discover/downloadData";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { cx } from "../../ui/cx";
import { sizeText } from "../../ui/format";
import { Menu, type MenuItem } from "../../ui/Menu";
import { Status } from "../../ui/Badge";
import { TD, TH, TR } from "../../ui/Table";
import { messageOf } from "../serve/messages";
import { RowProgress } from "./RowProgress";
import styles from "./ModelTable.module.css";

/** Props of a download row. */
export interface DownloadRowProps {
  /** The download that the row shows. It is queued, running, paused or failed. */
  readonly job: HubDownload;
}

/**
 * A download as a row of the table of models. Its main button is the action of
 * its state: Pause, Resume or Retry. Cancel is in its menu, and asks first. A
 * download row has no Load: the model is not on the disk yet.
 */
export function DownloadRow({ job }: DownloadRowProps) {
  const t = useT();
  const action = useDownloadAction();
  const [cancelling, setCancelling] = useState<HubDownload | null>(null);
  const name = nameOf(t, job);
  const actions = actionsOf(job.state);
  const main = actions.find((item) => item !== "cancel") ?? null;
  const busy = action.isPending && action.variables?.id === job.id;
  const fraction = job.total_bytes > 0 ? job.done_bytes / job.total_bytes : null;
  const items: MenuItem[] = actions.includes("cancel")
    ? [{ id: "cancel", label: t("action.cancelDownload"), onSelect: () => setCancelling(job) }]
    : [];

  return (
    <TR data-download={job.id} className={styles.row}>
      <TD className={styles.favorite} />
      <TH scope="row" className={styles.name}>
        <span className={styles.nameText}>{name}</span>
        <span className={styles.facts}>
          <span>{t("models.download.from")}</span>
        </span>
        {job.state === HubDownloadFailed && job.failure ? <span className={styles.note}>{job.failure.message}</span> : null}
        {action.isError ? <span className={styles.note}>{messageOf(t, action.error)}</span> : null}
      </TH>
      <TD className={styles.state}>
        <span className={styles.stateRow}>
          <Status tone={stateTone(job.state)}>{t(stateKey(job.state))}</Status>
        </span>
        <span className={cx(styles.note, styles.progressText)}>{progressText(t, job)}</span>
        {fraction !== null ? <RowProgress label={t("ticket.progress")} value={fraction} /> : null}
      </TD>
      <TD className={styles.fit} />
      <TD numeric>
        {sizeText(t, job.total_bytes) ?? t("reading.none")}
      </TD>
      <TD className={styles.engine} />
      <TD className={styles.actions}>
        <div className={styles.actionRow}>
          {main === null ? null : (
            <Button
              size="small"
              busy={busy}
              disabled={action.isPending}
              aria-label={t(actionNamedKey(main), { name })}
              onClick={() => action.mutate({ id: job.id, action: main })}
            >
              {t(actionKey(main))}
            </Button>
          )}
          {items.length > 0 ? <Menu label={t("models.download.actions", { name })} items={items} /> : null}
        </div>
        <CancelDownload
          job={cancelling}
          onClose={() => setCancelling(null)}
          onCancel={(target, removeFiles) => action.mutate({ id: target.id, action: "cancel", removeFiles })}
        />
      </TD>
    </TR>
  );
}
