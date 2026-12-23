import { useIsFetching, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent, type ReactNode, type Ref } from "react";

import { queryKeys } from "../../api/queries";
import type { ModelFolders, ModelFoldersRequest } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { TextField } from "../../ui/TextField";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import {
  folderFieldOf,
  useLibraryNotes,
  useModelFolders,
  useSaveModelFolders,
  withFolder,
  withMainFolder,
  withoutFolder,
} from "./library";
import styles from "./Models.module.css";

/** The control that sent the last save, so a refusal shows beside it. */
type Action = "main" | "add" | "remove";

/** The folders and their controls. It mounts when the saved folders are there. */
function FolderForm({ saved, mainRef }: { readonly saved: ModelFolders; readonly mainRef: Ref<HTMLInputElement> | undefined }) {
  const t = useT();
  const save = useSaveModelFolders();
  const queryClient = useQueryClient();
  // Exact: the notes share the prefix of the models, and a poll of the notes is not a scan.
  const scanning = useIsFetching({ queryKey: queryKeys.models, exact: true }) > 0;
  const [main, setMain] = useState(saved.dir);
  const [adding, setAdding] = useState("");
  const [action, setAction] = useState<Action | null>(null);
  const [removing, setRemoving] = useState<number | null>(null);
  /** The add was sent without a path: the page answers it without the daemon. */
  const [emptyAdd, setEmptyAdd] = useState(false);

  const send = (next: Action, body: ModelFoldersRequest, onSaved?: () => void): void => {
    if (save.isPending) {
      return;
    }
    save.reset();
    setEmptyAdd(false);
    setAction(next);
    save.mutate(body, { onSuccess: () => onSaved?.() });
  };

  const onMain = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    send("main", withMainFolder(saved, main));
  };

  const onAdd = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (adding.trim() === "") {
      save.reset();
      setAction("add");
      setEmptyAdd(true);
      return;
    }
    send("add", withFolder(saved, adding), () => setAdding(""));
  };

  const onRemove = (index: number): void => {
    setRemoving(index);
    send("remove", withoutFolder(saved, index));
  };

  const onScan = (): void => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.models });
  };

  const field = save.isError ? folderFieldOf(save.error) : null;
  const mainError = save.isError && action === "main" && field === "dir" ? messageOf(t, save.error) : undefined;
  const addError = emptyAdd
    ? t("models.folders.add.empty")
    : save.isError && action === "add" && field === "extra"
      ? messageOf(t, save.error)
      : undefined;
  const besideField = mainError !== undefined || (addError !== undefined && !emptyAdd);

  return (
    <div className={styles.folders}>
      <p className={styles.quiet}>{t("models.folders.intro")}</p>
      <form className={styles.form} onSubmit={onMain} noValidate>
        <TextField
          ref={mainRef}
          label={t("models.folders.main")}
          hint={t("models.folders.main.hint")}
          error={mainError}
          mono
          value={main}
          onChange={(event) => setMain(event.target.value)}
          autoComplete="off"
          spellCheck={false}
        />
        <div className={styles.actions}>
          <Button type="submit" busy={save.isPending && action === "main"}>
            {t("action.save")}
          </Button>
        </div>
      </form>

      <h3 className={styles.subheading}>{t("models.folders.extra")}</h3>
      {saved.extra_dirs.length === 0 ? (
        <p className={styles.quiet}>{t("models.folders.extra.none")}</p>
      ) : (
        <ul className={styles.folderList} aria-label={t("models.folders.extra")}>
          {saved.extra_dirs.map((dir, index) => (
            <li key={`${index}:${dir}`} className={styles.folder}>
              <span className={styles.path}>{dir}</span>
              <Button
                size="small"
                variant="quiet"
                busy={save.isPending && action === "remove" && removing === index}
                aria-label={t("models.folders.removeFolder", { folder: dir })}
                onClick={() => onRemove(index)}
              >
                {t("action.remove")}
              </Button>
            </li>
          ))}
        </ul>
      )}

      <form className={styles.form} onSubmit={onAdd} noValidate>
        <TextField
          label={t("models.folders.add")}
          hint={t("models.folders.add.hint")}
          error={addError}
          mono
          value={adding}
          onChange={(event) => setAdding(event.target.value)}
          autoComplete="off"
          spellCheck={false}
        />
        <div className={styles.actions}>
          <Button type="submit" busy={save.isPending && action === "add"}>
            {t("action.add")}
          </Button>
        </div>
      </form>

      <div className={styles.actions}>
        <Button busy={scanning} onClick={onScan}>
          {t("action.scanAgain")}
        </Button>
      </div>

      {save.isSuccess ? <Notice kind="success" live title={t("models.folders.saved")} /> : null}
      {save.isError && !besideField ? (
        <Notice kind="failure" live title={t("models.folders.saveFailed")} onDismiss={() => save.reset()}>
          {messageOf(t, save.error)}
        </Notice>
      ) : null}
    </div>
  );
}

/** Props of the model folders. */
export interface FoldersProps {
  /** Gives the caller the Main folder field, to move the focus to it. */
  readonly mainRef?: Ref<HTMLInputElement> | undefined;
}

/** The model folders: the folders that Spork scans, and the controls that change them. */
export function Folders({ mainRef }: FoldersProps) {
  const t = useT();
  const folders = useModelFolders();
  const notes = useLibraryNotes();
  const slow = notes.data?.slow_folders ?? [];
  let body: ReactNode;
  if (folders.isError && isNotAvailable(folders.error)) {
    body = (
      <Notice kind="info" title={t("models.folders.notAvailable.title")}>
        {t("models.folders.notAvailable.body")}
      </Notice>
    );
  } else if (folders.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("models.folders.readFailed")}
        actions={
          <Button size="small" onClick={() => void folders.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, folders.error)}
      </Notice>
    );
  } else if (folders.data === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("models.folders.reading")}
      </p>
    );
  } else {
    body = <FolderForm saved={folders.data} mainRef={mainRef} />;
  }
  return (
    <>
      {slow.length > 0 ? (
        <Notice kind="caution" title={t("models.slowFolder.title")}>
          <p>{t("models.slowFolder.body")}</p>
          <ul className={styles.folderList}>
            {slow.map((folder) => (
              <li key={folder} className={styles.path}>
                {folder}
              </li>
            ))}
          </ul>
        </Notice>
      ) : null}
      {body}
    </>
  );
}
