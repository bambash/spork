import { useRef, useState } from "react";

import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Dialog } from "../../ui/Dialog";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { Switch } from "../../ui/Switch";
import styles from "./Settings.module.css";
import { useChatFeatureEnabled, useChatSettings, useDeleteAllConversations, useSaveChatSettings } from "./chatHistory";

/** The conversations of the Chat page: the switch that keeps them, their count, and the way to delete them all. */
export function ConversationsCard() {
  const t = useT();
  const enabled = useChatFeatureEnabled();
  const settings = useChatSettings();
  const save = useSaveChatSettings();
  const remove = useDeleteAllConversations();
  const [asking, setAsking] = useState(false);
  const keep = useRef<HTMLButtonElement>(null);
  if (!enabled) {
    return null;
  }

  const close = (): void => {
    remove.reset();
    setAsking(false);
  };
  const confirm = (): void => {
    remove.mutate(undefined, { onSuccess: () => setAsking(false) });
  };

  const data = settings.data;
  const count = data?.stored ?? 0;
  return (
    <Card title={t("settings.chat.title")}>
      {settings.isPending ? (
        <p className={styles.quiet}>
          <Spinner size={16} /> <span>{t("settings.chat.loading")}</span>
        </p>
      ) : settings.isError || !data ? (
        <Notice kind="failure" title={t("settings.chat.readFailed")} />
      ) : (
        <div className={styles.form}>
          <Switch
            label={t("settings.chat.keep")}
            hint={t("settings.chat.hint")}
            checked={data.keep_history}
            disabled={save.isPending}
            onChange={(event) => save.mutate({ keep_history: event.target.checked })}
          />
          <p className={styles.quiet}>
            {count === 1 ? t("settings.chat.stored.one") : t("settings.chat.stored.other", { count })}
          </p>
          <div>
            <Button
              size="small"
              variant="destructive"
              disabled={count === 0}
              onClick={() => {
                remove.reset();
                setAsking(true);
              }}
            >
              {t("settings.chat.deleteAll")}
            </Button>
          </div>
          {save.isError ? <Notice kind="failure" live title={t("settings.chat.saveFailed")} /> : null}
        </div>
      )}
      <Dialog
        open={asking}
        onClose={close}
        kind="confirm"
        title={t("settings.chat.deleteAll.title")}
        initialFocus={keep}
        actions={
          <>
            <Button ref={keep} onClick={close}>
              {t("settings.chat.deleteAll.keep")}
            </Button>
            <Button variant="destructive" busy={remove.isPending} onClick={confirm}>
              {t("settings.chat.deleteAll.confirm")}
            </Button>
          </>
        }
      >
        <p>{t("settings.chat.deleteAll.body")}</p>
        {remove.isError ? <Notice kind="failure" live title={t("settings.chat.deleteAll.failed")} /> : null}
      </Dialog>
    </Card>
  );
}
