import { useEffect, useId, useRef, type ReactNode } from "react";

import type { Model } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { sizeText } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { messageOf } from "../serve/Serve";
import {
  deleteRefusalKey,
  isIncompleteDelete,
  isStaleDelete,
  remainingPaths,
  useDeletePreview,
  type NoDeleteReason,
} from "./library";
import styles from "./Models.module.css";

/** The paths that a delete left on the disk, from its error. It shows nothing when there are none. */
export function RemainingPaths({ error }: { readonly error: unknown }) {
  const t = useT();
  const remaining = remainingPaths(error);
  if (remaining.length === 0) {
    return null;
  }
  return (
    <ul className={styles.deletePaths} aria-label={t("models.delete.remaining")} tabIndex={0}>
      {remaining.map((path) => (
        <li key={path} className={styles.path}>
          {path}
        </li>
      ))}
    </ul>
  );
}

/** The short text in the place of the Delete action of a model that Spork cannot delete. It shows nothing for null. */
export function NoDeleteHint({ reason }: { readonly reason: NoDeleteReason | null }) {
  const t = useT();
  if (reason === null) {
    return null;
  }
  return (
    <span className={styles.noDelete}>
      {t(reason === "noMainFolder" ? "models.delete.noMainFolder" : "models.delete.onlyMain")}
    </span>
  );
}

/** Props of the delete dialog. */
export interface DeleteDialogProps {
  /** The model to delete. The dialog previews its delete when it opens. */
  readonly model: Model;
  /** A delete runs now. The page runs it, so its result outlives the dialog. */
  readonly busy: boolean;
  /** The last delete of this model failed. The dialog shows the error while it is open. */
  readonly failed: boolean;
  /** The error of the last delete. The dialog reads it only when failed is set. */
  readonly error: unknown;
  /** The list of models still holds this model. A delete that stopped part way offers a new preview only then. */
  readonly known: boolean;
  /** Starts the delete with the token of the preview. */
  readonly onDelete: (token: string) => void;
  /** Clears the result of the last delete, before a new preview. */
  readonly onReset: () => void;
  readonly onClose: () => void;
  /**
   * The reason why this model cannot be deleted now. When set, the dialog
   * shows it, sends no preview and offers no Delete.
   */
  readonly blocked?: string | null | undefined;
}

/**
 * The delete of one model. The preview lists every path and the size, and
 * the user confirms. A delete is final, and the dialog says so. The page runs
 * the delete: a dialog that closes does not stop it, and the page shows its
 * result.
 */
export function DeleteDialog({ model, busy, failed, error, known, onDelete, onReset, onClose, blocked = null }: DeleteDialogProps) {
  const t = useT();
  const preview = useDeletePreview();
  const keep = useRef<HTMLButtonElement>(null);
  const pathsHeading = useId();
  const staysHeading = useId();
  const { mutate: runPreview } = preview;

  useEffect(() => {
    if (blocked === null) {
      runPreview(model.id);
    }
  }, [model.id, runPreview, blocked]);

  const plan = preview.data;
  // After a delete that stopped part way, a new preview lists what is left.
  // A model that the list no longer holds has no preview to ask for.
  const canPreviewAgain = failed && (isStaleDelete(error) || (isIncompleteDelete(error) && known));

  const onPreviewAgain = (): void => {
    onReset();
    runPreview(model.id);
  };

  const onConfirm = (): void => {
    if (plan === undefined || busy) {
      return;
    }
    onDelete(plan.token);
  };

  let body: ReactNode;
  if (blocked !== null) {
    body = <p>{blocked}</p>;
  } else if (preview.isError) {
    body = (
      <Notice kind="failure" title={t(deleteRefusalKey(preview.error))}>
        {messageOf(t, preview.error)}
      </Notice>
    );
  } else if (plan === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("models.delete.reading")}
      </p>
    );
  } else {
    body = (
      <>
        <p>
          {t("models.delete.final", {
            model: model.name,
            size: sizeText(t, plan.total_bytes) ?? t("reading.none"),
          })}
        </p>
        <h3 id={pathsHeading} className={styles.listHeading}>
          {t("models.delete.paths")}
        </h3>
        <ul className={styles.deletePaths} aria-labelledby={pathsHeading} tabIndex={0}>
          {plan.paths.map((entry) => (
            <li key={entry.path}>
              <span className={styles.path}>{entry.path}</span>
              {entry.folder ? null : (
                <span className={styles.pathSize}> {sizeText(t, entry.size_bytes) ?? t("reading.none")}</span>
              )}
            </li>
          ))}
        </ul>
        {plan.other_models.length > 0 ? (
          <>
            <p>{t("models.delete.others")}</p>
            <ul className={styles.deletePaths} aria-label={t("models.delete.othersList")} tabIndex={0}>
              {plan.other_models.map((other) => (
                <li key={other.id} className={styles.path}>
                  {other.name}
                </li>
              ))}
            </ul>
          </>
        ) : null}
        {plan.download !== null ? (
          <p>
            {t(plan.download.stays_count === 0 ? "models.delete.download" : "models.delete.downloadStays", {
              repo: plan.download.repo,
              label: plan.download.label,
            })}
          </p>
        ) : null}
        {plan.download !== null && plan.download.stays_count > 0 ? (
          <>
            <h3 id={staysHeading} className={styles.listHeading}>
              {t("models.delete.stays")}
            </h3>
            <ul className={styles.deletePaths} aria-labelledby={staysHeading} tabIndex={0}>
              {plan.download.stays.map((path) => (
                <li key={path} className={styles.path}>
                  {path}
                </li>
              ))}
              {plan.download.stays_count > plan.download.stays.length ? (
                <li className={styles.quiet}>
                  {t("models.delete.staysMore", { count: plan.download.stays_count - plan.download.stays.length })}
                </li>
              ) : null}
            </ul>
          </>
        ) : null}
        {failed ? (
          <Notice
            kind="failure"
            live
            title={t(deleteRefusalKey(error))}
            actions={
              canPreviewAgain ? (
                <Button size="small" onClick={onPreviewAgain}>
                  {t("models.delete.previewAgain")}
                </Button>
              ) : undefined
            }
          >
            {messageOf(t, error)}
            <RemainingPaths error={error} />
          </Notice>
        ) : null}
      </>
    );
  }

  return (
    <Dialog
      open
      onClose={onClose}
      kind="confirm"
      title={t("models.delete.title", { model: model.name })}
      initialFocus={keep}
      actions={
        <>
          <Button ref={keep} onClick={onClose}>
            {t("models.delete.keep")}
          </Button>
          {blocked === null && plan !== undefined && !failed ? (
            <Button variant="destructive" busy={busy} onClick={onConfirm}>
              {t("models.delete")}
            </Button>
          ) : null}
        </>
      }
    >
      {body}
    </Dialog>
  );
}
