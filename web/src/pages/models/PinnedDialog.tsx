import { useRef } from "react";

import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";

/** Props of the question before a load replaces a pinned model. */
export interface PinnedDialogProps {
  /** The name of the loaded model that the load replaces. */
  readonly name: string;
  /** Sends the load again, with the confirmation of the pin. The caller closes the dialog. */
  readonly onReplace: () => void;
  readonly onClose: () => void;
}

/**
 * The question before a load replaces a pinned model. The focus starts on
 * **Keep it loaded**, so a stray Enter keeps the model.
 */
export function PinnedDialog({ name, onReplace, onClose }: PinnedDialogProps) {
  const t = useT();
  const keep = useRef<HTMLButtonElement>(null);
  return (
    <Dialog
      open
      kind="confirm"
      onClose={onClose}
      title={t("models.load.pinned.title", { model: name })}
      initialFocus={keep}
      actions={
        <>
          <Button ref={keep} onClick={onClose}>
            {t("models.unload.keep")}
          </Button>
          <Button variant="destructive" onClick={onReplace}>
            {t("models.load.pinned.confirm")}
          </Button>
        </>
      }
    >
      <p>{t("models.load.pinned.body")}</p>
    </Dialog>
  );
}
