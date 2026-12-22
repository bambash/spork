import { useEffect, useId, useRef, useState, type FormEvent } from "react";

import type { ConversationSummary } from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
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

// The plain reason of each refusal that the daemon names. Any other failure gets the general sentence only.
const reasons: Partial<Record<SaveTrouble["kind"], StringKey>> = {
  changed: "chat.save.changed.title",
  deleted: "chat.save.deleted.title",
  full: "chat.rename.full",
  tooLarge: "chat.rename.tooLarge",
  off: "chat.save.off.body",
};

/** The dialog that renames a conversation. Enter saves, and Escape cancels. A refused title stays in the field. */
export function RenameConversation({ asking, onClose, onRename }: RenameConversationProps) {
  const t = useT();
  const formId = useId();
  const field = useRef<HTMLInputElement>(null);
  // Counts each opening. A save that answers after its dialog closed, or after another opened, is not news for the dialog now open.
  const opening = useRef(0);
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
    setBusy(false);
  }
  useEffect(() => {
    opening.current += 1;
  }, [asking]);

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
    const mine = opening.current;
    onRename(asking, title).then(
      () => {
        if (mine === opening.current) {
          setBusy(false);
          onClose();
        }
      },
      (error: unknown) => {
        if (mine === opening.current) {
          setBusy(false);
          setFailure(troubleOf(error));
        }
      },
    );
  };

  const reasonKey = failure === null ? undefined : reasons[failure.kind];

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
          {reasonKey === undefined ? null : t(reasonKey)}
        </Notice>
      )}
    </Dialog>
  );
}
