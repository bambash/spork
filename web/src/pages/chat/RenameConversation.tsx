import { useId, useRef, useState, type FormEvent } from "react";

import type { ConversationSummary } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { Notice } from "../../ui/Notice";
import { TextField } from "../../ui/TextField";
import { troubleOf, type SaveTrouble } from "./chatSession";
import { cleanTitle, titleProblem } from "./stored";

/** Props of the dialog that renames a conversation. */
export interface RenameConversationProps {
  /** The conversation that is renamed, or null when the dialog is closed. */
  readonly asking: ConversationSummary | null;
  readonly onClose: () => void;
  /** Saves the title. A rejection keeps the dialog open and says why. */
  readonly onRename: (chat: ConversationSummary, title: string) => Promise<void>;
}

/** The dialog that renames a conversation. Enter saves, and Escape cancels. A refused title stays in the field. */
export function RenameConversation({ asking, onClose, onRename }: RenameConversationProps) {
  const t = useT();
  const formId = useId();
  const field = useRef<HTMLInputElement>(null);
  const [seen, setSeen] = useState<ConversationSummary | null>(null);
  const [draft, setDraft] = useState("");
  const [problem, setProblem] = useState<"empty" | "tooLong" | null>(null);
  const [failure, setFailure] = useState<SaveTrouble | null>(null);
  const [busy, setBusy] = useState(false);

  // Each opening starts with the title of the conversation that it names.
  if (asking !== seen) {
    setSeen(asking);
    setDraft(asking?.title ?? "");
    setProblem(null);
    setFailure(null);
  }

  const submit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (asking === null || busy) {
      return;
    }
    const title = cleanTitle(draft);
    const found = titleProblem(title);
    if (found !== null) {
      setProblem(found);
      return;
    }
    setProblem(null);
    setFailure(null);
    setBusy(true);
    onRename(asking, title).then(
      () => {
        setBusy(false);
        onClose();
      },
      (error: unknown) => {
        setBusy(false);
        setFailure(troubleOf(error));
      },
    );
  };

  // The conversation that another window changed or deleted is named, so the person knows why.
  const reason =
    failure?.kind === "changed" ? t("chat.save.changed.title") : failure?.kind === "deleted" ? t("chat.save.deleted.title") : null;

  return (
    <Dialog
      open={asking !== null}
      onClose={onClose}
      title={t("chat.rename.title")}
      initialFocus={field}
      actions={
        <>
          <Button onClick={onClose} disabled={busy}>
            {t("action.cancel")}
          </Button>
          <Button variant="primary" type="submit" form={formId} busy={busy}>
            {t("action.save")}
          </Button>
        </>
      }
    >
      <form id={formId} onSubmit={submit}>
        <TextField
          ref={field}
          label={t("chat.rename.label")}
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          error={problem === null ? undefined : t(problem === "empty" ? "chat.rename.empty" : "chat.rename.tooLong")}
          autoComplete="off"
        />
      </form>
      {failure === null ? null : (
        <Notice kind="failure" live title={t("chat.rename.failed")}>
          {reason}
        </Notice>
      )}
    </Dialog>
  );
}
