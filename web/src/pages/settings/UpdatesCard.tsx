import { useState } from "react";

import { ageText } from "../../notify/notifyData";
import { useT } from "../../strings";
import { Card } from "../../ui/Card";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { Switch } from "../../ui/Switch";
import styles from "./Settings.module.css";
import { useSaveUpdates, useUpdateCheckEnabled, useUpdateSettings } from "./updates";

/** The daily check for engine updates: the switch and the time of the last check. */
export function UpdatesCard() {
  const t = useT();
  const enabled = useUpdateCheckEnabled();
  const settings = useUpdateSettings();
  const save = useSaveUpdates();
  const [now] = useState(() => Date.now());
  if (!enabled) {
    return null;
  }
  const data = settings.data;
  const last =
    data?.checked_at == null
      ? t("settings.updates.never")
      : t(data.check_failed ? "settings.updates.lastFailed" : "settings.updates.last", {
          age: ageText(t, data.checked_at, now),
        });
  return (
    <Card title={t("settings.updates.title")}>
      {settings.isPending ? (
        <p className={styles.quiet}>
          <Spinner size={16} /> <span>{t("settings.updates.loading")}</span>
        </p>
      ) : settings.isError || !data ? (
        <Notice kind="failure" title={t("settings.updates.readFailed")} />
      ) : (
        <div className={styles.form}>
          <Switch
            label={t("settings.updates.check")}
            hint={t("settings.updates.hint")}
            checked={data.check}
            disabled={save.isPending}
            onChange={(event) => save.mutate({ check: event.target.checked })}
          />
          <p className={styles.quiet}>{last}</p>
          {save.isError ? <Notice kind="failure" title={t("settings.updates.saveFailed")} live /> : null}
        </div>
      )}
    </Card>
  );
}
