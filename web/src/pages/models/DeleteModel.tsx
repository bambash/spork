import { useEffect, useId, useRef, type ReactNode } from "react";

import type { Model } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { sizeText } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { messageOf } from "../serve/Serve";
import { deleteRefusalKey, isStaleDelete, remainingPaths, useDeleteModel, useDeletePreview } from "./library";
import styles from "./Models.module.css";

/** Props of the delete dialog. */
export interface DeleteDialogProps {
  /** The model to delete. The dialog previews its delete when it opens. */
  readonly model: Model;
  readonly onClose: () => void;
  /** Called after a delete that removed every path, with the size that it freed. */
  readonly onDeleted: (model: Model, freedBytes: number) => void;
}

/**
 * The delete of one model. The preview lists every path and the size, and
 * the user confirms. A delete is final, and the dialog says so.
 */
export function DeleteDialog({ model, onClose, onDeleted }: DeleteDialogProps) {
  const t = useT();
  const preview = useDeletePreview();
  const remove = useDeleteModel();
  const keep = useRef<HTMLButtonElement>(null);
  const pathsHeading = useId();
  const staysHeading = useId();
  const { mutate: runPreview } = preview;

  useEffect(() => {
    runPreview(model.id);
  }, [model.id, runPreview]);

  const plan = preview.data;
  const remaining = remainingPaths(remove.error);

  const onPreviewAgain = (): void => {
    remove.reset();
    runPreview(model.id);
  };

  const onDelete = (): void => {
    if (plan === undefined || remove.isPending) {
      return;
    }
    remove.mutate({ id: model.id, token: plan.token }, { onSuccess: (result) => onDeleted(model, result.freed_bytes) });
  };

  let body: ReactNode;
  if (preview.isError) {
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
        {remove.isError ? (
          <Notice
            kind="failure"
            live
            title={t(deleteRefusalKey(remove.error))}
            actions={
              isStaleDelete(remove.error) ? (
                <Button size="small" onClick={onPreviewAgain}>
                  {t("models.delete.previewAgain")}
                </Button>
              ) : undefined
            }
          >
            {messageOf(t, remove.error)}
            {remaining.length > 0 ? (
              <ul className={styles.deletePaths} aria-label={t("models.delete.remaining")}>
                {remaining.map((path) => (
                  <li key={path} className={styles.path}>
                    {path}
                  </li>
                ))}
              </ul>
            ) : null}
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
          {plan !== undefined && !remove.isError ? (
            <Button variant="destructive" busy={remove.isPending} onClick={onDelete}>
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
