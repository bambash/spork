import type { Instance, Model, StorageFolder, StorageModel } from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Button } from "../../ui/Button";
import { formatDate, sizeText } from "../../ui/format";
import { Meter } from "../../ui/Meter";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { NoDeleteHint } from "./DeleteModel";
import { formatLabel, isLoaded, useLibraryStorage } from "./library";
import styles from "./Models.module.css";

/** Props of the storage view. */
export interface StorageViewProps {
  /** The instances of the fleet. A loaded model cannot be deleted. */
  readonly instances: readonly Instance[];
  /** No main models folder is set. The hint of a model that Spork cannot delete then says where to set it. */
  readonly noMainFolder: boolean;
  /** Opens the delete dialog for a model of the main models folder. */
  readonly onDelete: (model: Model) => void;
}

/** Returns the model that the delete dialog takes, made from a model of the storage view. */
export function modelOfStorage(model: StorageModel): Model {
  return {
    id: model.id,
    name: model.name,
    engine: model.engine,
    format: model.format,
    size_bytes: model.size_bytes,
    context_length: 0,
    vision: false,
    demo: false,
    path: model.path,
  };
}

/** The text of a size, with "at least" when the measure stopped before it counted every file. */
function spaceText(t: Translate, bytes: number, partial: boolean): string {
  const size = sizeText(t, bytes) ?? t("reading.none");
  return partial ? t("models.space.atLeast", { size }) : size;
}

/** The text of the last use of a model: its date, or that Spork has no record of a use. */
function lastUseText(t: Translate, at: string | null): string {
  return (at === null ? null : formatDate(new Date(at))) ?? t("models.space.neverUsed");
}

/** One model folder: the space of its disk, and its models, the largest first. */
function FolderSpace({
  folder,
  instances,
  noMainFolder,
  onDelete,
}: { readonly folder: StorageFolder } & StorageViewProps) {
  const t = useT();
  const free = folder.free_bytes;
  const total = folder.total_bytes;
  const models = spaceText(
    t,
    folder.model_bytes,
    folder.models.some((model) => model.partial),
  );
  return (
    <div className={styles.folderSpace}>
      <Meter
        label={t(folder.managed ? "models.space.main" : "models.space.readOnly", { path: folder.path })}
        value={free !== null && total !== null ? total - free : null}
        max={total ?? 0}
        note={
          free !== null
            ? t("models.space.note", { models, free: sizeText(t, free) ?? t("reading.none") })
            : t("models.space.noteNoDisk", { models })
        }
      />
      {folder.models.length === 0 ? (
        <p className={styles.quiet}>{t("models.space.empty")}</p>
      ) : (
        <Table caption={t("models.space.caption", { path: folder.path })} stack>
          <THead>
            <TR>
              <TH>{t("models.col.name")}</TH>
              <TH>{t("models.col.format")}</TH>
              <TH numeric>{t("models.col.size")}</TH>
              <TH>{t("models.space.col.lastUse")}</TH>
              <TH>
                <span className="visually-hidden">{t("models.col.action")}</span>
              </TH>
            </TR>
          </THead>
          <TBody>
            {folder.models.map((model) => (
              <TR key={model.id}>
                <TD label={t("models.col.name")}>{model.name}</TD>
                <TD label={t("models.col.format")}>{formatLabel(model.format)}</TD>
                <TD numeric label={t("models.col.size")}>
                  {spaceText(t, model.size_bytes, model.partial)}
                </TD>
                <TD label={t("models.space.col.lastUse")}>{lastUseText(t, model.last_used_at)}</TD>
                <TD label={t("models.col.action")}>
                  {model.deletable ? (
                    <Button
                      size="small"
                      variant="quiet"
                      disabled={isLoaded(instances, model.id)}
                      aria-label={t("models.space.deleteNamed", { model: model.name })}
                      onClick={() => onDelete(modelOfStorage(model))}
                    >
                      {t("models.delete")}
                    </Button>
                  ) : (
                    <NoDeleteHint reason={noMainFolder ? "noMainFolder" : "notInMainFolder"} />
                  )}
                </TD>
              </TR>
            ))}
          </TBody>
        </Table>
      )}
    </div>
  );
}

/**
 * The space of each model folder, its models by size with their last use,
 * and the models that Spork downloaded more than once from one repo. The
 * Delete button opens the dialog of the Models page.
 */
export function StorageView({ instances, noMainFolder, onDelete }: StorageViewProps) {
  const t = useT();
  const storage = useLibraryStorage();
  if (storage.isPending) {
    return (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("models.space.reading")}
      </p>
    );
  }
  if (storage.isError) {
    // A daemon without a model library has no storage view. The list of
    // models says what the daemon cannot do.
    if (isNotAvailable(storage.error)) {
      return null;
    }
    return (
      <Notice kind="failure" title={t("models.space.failed")}>
        {messageOf(t, storage.error)}
      </Notice>
    );
  }
  const { folders, duplicates, partial } = storage.data;
  if (folders.length === 0) {
    return null;
  }
  const names = new Map<string, string>();
  for (const folder of folders) {
    for (const model of folder.models) {
      names.set(model.id, model.name);
    }
  }
  return (
    <div className={styles.space}>
      {partial ? (
        <Notice kind="info" title={t("models.space.partial")}>
          {t("models.space.partial.body")}
        </Notice>
      ) : null}
      {folders.map((folder) => (
        <FolderSpace
          key={folder.path}
          folder={folder}
          instances={instances}
          noMainFolder={noMainFolder}
          onDelete={onDelete}
        />
      ))}
      <h3 className={styles.subheading}>{t("models.space.duplicates.title")}</h3>
      {duplicates.length === 0 ? (
        <p className={styles.quiet}>{t("models.space.duplicates.none")}</p>
      ) : (
        <Table caption={t("models.space.duplicates.caption")}>
          <THead>
            <TR>
              <TH>{t("models.space.col.repo")}</TH>
              <TH>{t("models.space.col.models")}</TH>
              <TH numeric>{t("models.col.size")}</TH>
            </TR>
          </THead>
          <TBody>
            {duplicates.map((group) => (
              <TR key={group.repo}>
                <TD>{group.repo}</TD>
                <TD>
                  <ul className={styles.folderList}>
                    {group.models.map((id) => (
                      <li key={id}>{names.get(id) ?? id}</li>
                    ))}
                  </ul>
                </TD>
                <TD numeric>{sizeText(t, group.total_bytes) ?? t("reading.none")}</TD>
              </TR>
            ))}
          </TBody>
        </Table>
      )}
    </div>
  );
}
