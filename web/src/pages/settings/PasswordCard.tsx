import { useState, type FormEvent, type ReactNode } from "react";

import type { ControlSettings } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Notice } from "../../ui/Notice";
import { Spinner } from "../../ui/Spinner";
import { TextField } from "../../ui/TextField";
import { messageOf } from "../serve/Serve";
import styles from "./Settings.module.css";
import { isLocalRefusal, passwordProblem, useClearPassword, useControlSettings, useSetPassword } from "./workbench";

/** The form that sets and clears the password. A session from another device sees the state and why it cannot change it. */
function PasswordForm({ saved }: { readonly saved: ControlSettings }) {
  const t = useT();
  const set = useSetPassword();
  const clear = useClearPassword();
  const [first, setFirst] = useState("");
  const [second, setSecond] = useState("");
  const [local, setLocal] = useState<"short" | "long" | "mismatch" | null>(null);
  // The notice of a success. It is kept here, because the set mutation is reset after it succeeds.
  const [done, setDone] = useState<"set" | "clear" | null>(null);

  const state =<p className={styles.quiet}>{t(saved.password_set ? "settings.password.isSet" : "settings.password.notSet")}</p>;
  if (!saved.can_change) {
    return (
      <div className={styles.form}>
        {state}
        <Notice kind="info" title={t("settings.workbench.localOnly.title")}>
          {t("settings.password.localOnly")}
        </Notice>
      </div>
    );
  }

  // A refusal of another device: the controls stop, and the calm notice says why.
  const refused = (set.isError && isLocalRefusal(set.error)) || (clear.isError && isLocalRefusal(clear.error));

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (set.isPending || refused) {
      return;
    }
    set.reset();
    clear.reset();
    setDone(null);
    const problem = passwordProblem(first, second);
    setLocal(problem);
    if (problem !== null) {
      return;
    }
    set.mutate(
      { password: first },
      {
        onSuccess: () => {
          setDone("set");
          // The mutation holds the password in its variables: reset it, so the cache lets it go.
          set.reset();
        },
        onSettled: () => {
          setFirst("");
          setSecond("");
        },
      },
    );
  };

  const localText =
    local === "short"
      ? t("settings.password.short")
      : local === "long"
        ? t("settings.password.long")
        : local === "mismatch"
          ? t("settings.password.mismatch")
          : undefined;
  const failure = set.isError ? set.error : clear.isError ? clear.error : null;

  return (
    <form className={styles.form} onSubmit={onSubmit} noValidate>
      <p className={styles.quiet}>{t("settings.password.intro")}</p>
      {state}
      <TextField
        label={t("settings.password.new")}
        hint={t("settings.password.new.hint")}
        type="password"
        autoComplete="new-password"
        disabled={refused}
        value={first}
        onChange={(event) => setFirst(event.target.value)}
        error={local === "short" || local === "long" ? localText : undefined}
      />
      <TextField
        label={t("settings.password.again")}
        type="password"
        autoComplete="new-password"
        disabled={refused}
        value={second}
        onChange={(event) => setSecond(event.target.value)}
        error={local === "mismatch" ? localText : undefined}
      />
      <div className={styles.actions}>
        <Button type="submit" variant="primary" busy={set.isPending} disabled={refused}>
          {t("settings.password.set")}
        </Button>
        {saved.password_set ? (
          <Button
            busy={clear.isPending}
            disabled={refused}
            onClick={() => {
              set.reset();
              setDone(null);
              clear.mutate(undefined, { onSuccess: () => setDone("clear") });
            }}
          >
            {t("settings.password.clear")}
          </Button>
        ) : null}
      </div>
      {done === "set" ? <Notice kind="success" live title={t("settings.password.setDone")} /> : null}
      {done === "clear" ? <Notice kind="success" live title={t("settings.password.clearDone")} /> : null}
      {refused ? (
        <Notice kind="info" live title={t("settings.workbench.localOnly.title")}>
          {t("settings.password.localOnly")}
        </Notice>
      ) : null}
      {failure !== null && !refused ? (
        <Notice kind="failure" live title={t("settings.password.failed")}>
          {messageOf(t, failure)}
        </Notice>
      ) : null}
    </form>
  );
}

/** The Workbench password card of the Settings page. */
export function PasswordCard() {
  const t = useT();
  const settings = useControlSettings();
  let body: ReactNode;
  if (settings.isError) {
    body = (
      <Notice kind="failure" title={t("settings.workbench.readFailed")}>
        {messageOf(t, settings.error)}
      </Notice>
    );
  } else if (settings.data === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("settings.workbench.reading")}
      </p>
    );
  } else {
    body = <PasswordForm saved={settings.data} />;
  }
  return <Card title={t("settings.password.title")}>{body}</Card>;
}
