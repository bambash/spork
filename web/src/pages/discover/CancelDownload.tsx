import { useRef, useState } from "react";

import type { HubDownload } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Checkbox } from "../../ui/Checkbox";
import { Dialog } from "../../ui/Dialog";
import { nameOf } from "./downloadData";

/** Props of the question that cancels a download. */
export interface CancelDownloadProps {
  /** The download to cancel, or null while the question is closed. */
  readonly job: HubDownload | null;
  /** Closes the question without a change. */
  readonly onClose: () => void;
  /** Cancels the download. removeFiles says whether its files go too. The caller closes the question. */
  readonly onCancel: (job: HubDownload, removeFiles: boolean) => void;
}

/**
 * The question that asks before a download is cancelled. The safe answer has
 * the focus. The choice to remove the files starts unticked for each download.
 */
export function CancelDownload({ job, onClose, onCancel }: CancelDownloadProps) {
  const t = useT();
  const keep = useRef<HTMLButtonElement>(null);
  const [removeFiles, setRemoveFiles] = useState(false);
  // A new download starts with the choice unticked. The change is seen during the render.
  const [seen, setSeen] = useState<string | null>(null);
  const jobId = job?.id ?? null;
  if (jobId !== seen) {
    setSeen(jobId);
    setRemoveFiles(false);
  }

  return (
    <Dialog
      open={job !== null}
      onClose={onClose}
      kind="confirm"
      title={t("downloads.cancel.title")}
      initialFocus={keep}
      actions={
        <>
          <Button ref={keep} onClick={onClose}>
            {t("action.keepDownload")}
          </Button>
          <Button
            variant="destructive"
            onClick={() => {
              if (job !== null) {
                onCancel(job, removeFiles);
              }
            }}
          >
            {t("action.cancelDownload")}
          </Button>
        </>
      }
    >
      <p>{t("downloads.cancel.body", { name: job === null ? "" : nameOf(t, job) })}</p>
      <Checkbox
        label={t("downloads.cancel.remove")}
        checked={removeFiles}
        onChange={(event) => setRemoveFiles(event.target.checked)}
      />
    </Dialog>
  );
}
