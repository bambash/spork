import { useState, type FormEvent } from "react";

import type { ModelFolders } from "../../../api/types.gen";
import { useT } from "../../../strings";
import { Button } from "../../../ui/Button";
import { Notice } from "../../../ui/Notice";
import { TextField } from "../../../ui/TextField";
import { folderFieldOf, useSaveModelFolders, withMainFolder } from "../../models/library";
import { messageOf } from "../../serve/Serve";
import styles from "../Setup.module.css";

/**
 * The models folder: one path, typed in full. There is no default path. The
 * save is the one of the Models page, and a refusal shows the field error.
 */
export function FolderStep({ saved }: { readonly saved: ModelFolders }) {
  const t = useT();
  const save = useSaveModelFolders();
  const [folder, setFolder] = useState("");
  const [empty, setEmpty] = useState(false);
  const field = save.isError ? folderFieldOf(save.error) : null;
  const fieldError = save.isError && field === "dir" ? messageOf(t, save.error) : undefined;
  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (folder.trim() === "") {
      setEmpty(true);
      return;
    }
    setEmpty(false);
    save.mutate(withMainFolder(saved, folder));
  };
  return (
    <>
      <form className={styles.form} onSubmit={onSubmit} noValidate>
        <TextField
          label={t("setup.folder.label")}
          hint={t("setup.folder.hint")}
          error={empty ? t("setup.folder.empty") : fieldError}
          mono
          value={folder}
          onChange={(event) => setFolder(event.target.value)}
          autoComplete="off"
          spellCheck={false}
        />
        <div className={styles.actions}>
          <Button type="submit" busy={save.isPending}>
            {t("setup.folder.save")}
          </Button>
        </div>
      </form>
      {save.isError && field !== "dir" ? (
        <Notice kind="failure" live title={t("setup.folder.failed")}>
          {messageOf(t, save.error)}
        </Notice>
      ) : null}
    </>
  );
}
