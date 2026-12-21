import { useIsFetching, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent, type ReactNode, type Ref } from "react";

import { queryKeys } from "../../api/queries";
import type { EngineFolders, EngineFoldersRequest } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { TextField } from "../../ui/TextField";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import {
  isFolderRefusal,
  useEngineFolders,
  useSaveEngineFolders,
  withEngineFolder,
  withoutEngineFolder,
} from "./engineData";
import styles from "./Engines.module.css";

/** The control that sent the last save, so a refusal shows beside it. */
type Action = "add" | "remove";

/** The folders and their controls. It mounts when the saved folders are there. */
function FolderForm({
  saved,
  addRef,
}: {
  readonly saved: EngineFolders;
  readonly addRef?: Ref<HTMLInputElement> | undefined;
}) {
  const t = useT();
  const save = useSaveEngineFolders();
  const queryClient = useQueryClient();
  const looking = useIsFetching({ queryKey: queryKeys.engines }) > 0;
  const [adding, setAdding] = useState("");
  const [action, setAction] = useState<Action | null>(null);
  const [removing, setRemoving] = useState<number | null>(null);
  /** The add was sent without a path: the page answers it without the daemon. */
  const [emptyAdd, setEmptyAdd] = useState(false);

  const send = (next: Action, body: EngineFoldersRequest, onSaved?: () => void): void => {
    if (save.isPending) {
      return;
    }
    save.reset();
    setEmptyAdd(false);
    setAction(next);
    save.mutate(body, { onSuccess: () => onSaved?.() });
  };

  const onAdd = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (adding.trim() === "") {
      save.reset();
      setAction("add");
      setEmptyAdd(true);
      return;
    }
    send("add", withEngineFolder(saved, adding), () => setAdding(""));
  };

  const onRemove = (index: number): void => {
    setRemoving(index);
    send("remove", withoutEngineFolder(saved, index));
  };

  const onLookAgain = (): void => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.engines });
  };

  const addError = emptyAdd
    ? t("engines.folders.add.empty")
    : save.isError && action === "add" && isFolderRefusal(save.error)
      ? messageOf(t, save.error)
      : undefined;
  const besideField = addError !== undefined && !emptyAdd;

  return (
    <div className={styles.folders}>
      <p className={styles.quiet}>{t("engines.folders.intro")}</p>
      {saved.dirs.length === 0 ? (
        <p className={styles.quiet}>{t("engines.folders.none")}</p>
      ) : (
        <ul className={styles.folderList} aria-label={t("engines.folders.list")}>
          {saved.dirs.map((dir, index) => (
            <li key={`${index}:${dir}`} className={styles.folder}>
              <span className={styles.path}>{dir}</span>
              <Button
                size="small"
                variant="quiet"
                busy={save.isPending && action === "remove" && removing === index}
                aria-label={t("engines.folders.removeFolder", { folder: dir })}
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
          ref={addRef}
          label={t("engines.folders.add")}
          hint={t("engines.folders.add.hint")}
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
        <Button busy={looking} onClick={onLookAgain}>
          {t("action.lookAgain")}
        </Button>
      </div>

      {save.isSuccess ? <Notice kind="success" live title={t("engines.folders.saved")} /> : null}
      {save.isError && !besideField ? (
        <Notice kind="failure" live title={t("engines.folders.saveFailed")} onDismiss={() => save.reset()}>
          {messageOf(t, save.error)}
        </Notice>
      ) : null}
    </div>
  );
}

/** The engine folders: where Spork looks for the engine copies, and the controls that change the list. */
export function FolderSettings({ addRef }: { readonly addRef?: Ref<HTMLInputElement> | undefined }) {
  const t = useT();
  const folders = useEngineFolders();
  let body: ReactNode;
  if (folders.isError && isNotAvailable(folders.error)) {
    body = (
      <Notice kind="info" title={t("engines.folders.notAvailable.title")}>
        {t("engines.folders.notAvailable.body")}
      </Notice>
    );
  } else if (folders.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("engines.folders.readFailed")}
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
        <Spinner size={16} /> {t("engines.folders.reading")}
      </p>
    );
  } else {
    body = <FolderForm saved={folders.data} addRef={addRef} />;
  }
  return <>{body}</>;
}
