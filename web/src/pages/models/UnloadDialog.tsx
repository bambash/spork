import { useRef } from "react";

import type { Instance } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { formatAmount } from "../../ui/format";

/** Props of the question before an unload that cuts replies. */
export interface UnloadDialogProps {
  /** The loaded instance that the unload stops. Its replies are counted in the question. */
  readonly instance: Instance;
  /** Stops the instance. The caller closes the dialog. */
  readonly onUnload: () => void;
  readonly onClose: () => void;
  /** The name of the model that a queued load loads after this unload, or null when no load waits for it. */
  readonly loadsNext?: string | null;
}

/**
 * The question before an unload while requests run. The focus starts on
 * **Keep it loaded**, so a stray Enter keeps the model.
 */
export function UnloadDialog({ instance, onUnload, onClose, loadsNext = null }: UnloadDialogProps) {
  const t = useT();
  const keep = useRef<HTMLButtonElement>(null);
  const count = instance.in_flight;
  return (
    <Dialog
      open
      kind="confirm"
      onClose={onClose}
      title={t("models.unload.title", { model: instance.model_name })}
      initialFocus={keep}
      actions={
        <>
          <Button ref={keep} onClick={onClose}>
            {t("models.unload.keep")}
          </Button>
          <Button variant="destructive" onClick={onUnload}>
            {t("action.unload")}
          </Button>
        </>
      }
    >
      <p>
        {count === 1
          ? t("models.unload.body.one")
          : t("models.unload.body.other", { count: formatAmount(count) })}
      </p>
      {loadsNext === null ? null : <p>{t("models.unload.loadsNext", { model: loadsNext })}</p>}
    </Dialog>
  );
}
