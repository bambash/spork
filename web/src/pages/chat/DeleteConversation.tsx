import { useRef } from "react";

import type { ConversationSummary } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { Notice } from "../../ui/Notice";
import { useDeleteConversation } from "./conversations";

/** Props of the question before a delete. */
export interface DeleteConversationProps {
  /** The conversation that the question is about, or null when the question is closed. */
  readonly asking: ConversationSummary | null;
  readonly onClose: () => void;
  /** The conversation was deleted. The page takes it off its list and, if it was open, opens a new one. */
  readonly onDeleted: (chat: ConversationSummary) => void;
}

/** The question that asks before a conversation is deleted. A failure shows here, and the question stays open. */
export function DeleteConversation({ asking, onClose, onDeleted }: DeleteConversationProps) {
  const t = useT();
  const remove = useDeleteConversation();
  const keep = useRef<HTMLButtonElement>(null);

  const close = (): void => {
    remove.reset();
    onClose();
  };
  const confirm = (): void => {
    if (asking === null) {
      return;
    }
    const chat = asking;
    remove.mutate(chat.id, {
      onSuccess: () => {
        remove.reset();
        onDeleted(chat);
      },
    });
  };

  return (
    <Dialog
      open={asking !== null}
      onClose={close}
      kind="confirm"
      title={t("chat.delete.title")}
      initialFocus={keep}
      actions={
        <>
          <Button ref={keep} onClick={close}>
            {t("chat.delete.keep")}
          </Button>
          <Button variant="destructive" busy={remove.isPending} onClick={confirm}>
            {t("chat.delete")}
          </Button>
        </>
      }
    >
      <p>{t("chat.delete.body", { title: asking?.title ?? "" })}</p>
      {remove.isError ? (
        <Notice kind="failure" live title={t("chat.delete.failed")} />
      ) : null}
    </Dialog>
  );
}
