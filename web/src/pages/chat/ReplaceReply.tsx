import { useRef } from "react";

import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";

/** Props of the question before a reply is replaced. */
export interface ReplaceReplyProps {
  readonly open: boolean;
  /** False when nothing can be sent, such as after the model unloaded. */
  readonly canSend: boolean;
  /** Closes the question. The edit goes on. */
  readonly onClose: () => void;
  readonly onReplace: () => void;
}

/** The question that asks before an edited message replaces a reply that has text. */
export function ReplaceReply({ open, canSend, onClose, onReplace }: ReplaceReplyProps) {
  const t = useT();
  const keep = useRef<HTMLButtonElement>(null);
  return (
    <Dialog
      open={open}
      onClose={onClose}
      kind="confirm"
      title={t("chat.edit.replace.title")}
      initialFocus={keep}
      actions={
        <>
          <Button ref={keep} onClick={onClose}>
            {t("chat.edit.replace.keep")}
          </Button>
          <Button variant="destructive" disabled={!canSend} onClick={onReplace}>
            {t("chat.edit.replace")}
          </Button>
        </>
      }
    >
      <p>{t("chat.edit.replace.body")}</p>
    </Dialog>
  );
}
