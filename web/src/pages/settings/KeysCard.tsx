import { useRef, useState, type FormEvent, type ReactNode } from "react";

import { GatewayScopeInference, GatewayScopeInferenceModels, type GatewayKey } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Command } from "../../ui/Command";
import { Dialog } from "../../ui/Dialog";
import { formatDate } from "../../ui/format";
import { Notice } from "../../ui/Notice";
import { Segmented } from "../../ui/Segmented";
import { Spinner } from "../../ui/Spinner";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { TextField } from "../../ui/TextField";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import { keyFieldOf, useCreateKey, useGatewayKeys, useRevokeKey, type KeyScope } from "./keys";
import styles from "./Settings.module.css";

function dateText(iso: string): string {
  return formatDate(new Date(iso)) ?? "";
}

/** The form that creates a key, and the value of the new key, shown once. */
function CreateKeyForm() {
  const t = useT();
  const create = useCreateKey();
  const [name, setName] = useState("");
  const [scope, setScope] = useState<KeyScope>(GatewayScopeInference);
  const [empty, setEmpty] = useState(false);

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (create.isPending) {
      return;
    }
    create.reset();
    const trimmed = name.trim();
    if (trimmed === "") {
      setEmpty(true);
      return;
    }
    setEmpty(false);
    create.mutate({ name: trimmed, scope }, { onSuccess: () => setName("") });
  };

  const field = create.isError ? keyFieldOf(create.error) : null;
  const nameError = empty
    ? t("settings.keys.name.empty")
    : field === "name"
      ? messageOf(t, create.error)
      : undefined;

  return (
    <form className={styles.form} onSubmit={onSubmit} noValidate>
      <TextField
        label={t("settings.keys.name")}
        hint={t("settings.keys.name.hint")}
        error={nameError}
        value={name}
        onChange={(event) => setName(event.target.value)}
        autoComplete="off"
        spellCheck={false}
        maxLength={64}
      />
      <Segmented<KeyScope>
        label={t("settings.keys.scope")}
        options={[
          { value: GatewayScopeInference, label: t("settings.keys.scope.inference") },
          { value: GatewayScopeInferenceModels, label: t("settings.keys.scope.inferenceModels") },
        ]}
        value={scope}
        onChange={setScope}
      />
      <p className={styles.quiet}>{t("settings.keys.scope.hint")}</p>
      <div className={styles.actions}>
        <Button type="submit" variant="primary" busy={create.isPending}>
          {t("settings.keys.create")}
        </Button>
      </div>
      {create.isError && field !== "name" ? (
        <Notice kind="failure" live title={t("settings.keys.createFailed")}>
          {messageOf(t, create.error)}
        </Notice>
      ) : null}
      {create.isSuccess ? (
        <Notice
          kind="success"
          live
          title={t("settings.keys.created.title", { name: create.data.key.name })}
          onDismiss={() => create.reset()}
        >
          <Command command={create.data.value} label={t("settings.keys.created.value")} />
          <p>{t("settings.keys.created.once")}</p>
        </Notice>
      ) : null}
    </form>
  );
}

/** The list of keys, with a revoke that asks first. */
function KeyList({ keys }: { readonly keys: readonly GatewayKey[] }) {
  const t = useT();
  const revoke = useRevokeKey();
  const [asking, setAsking] = useState<GatewayKey | null>(null);
  const keep = useRef<HTMLButtonElement>(null);

  if (keys.length === 0) {
    return <p className={styles.quiet}>{t("settings.keys.empty")}</p>;
  }
  const scopeText = (scope: string): string =>
    t(scope === GatewayScopeInferenceModels ? "settings.keys.scope.inferenceModels" : "settings.keys.scope.inference");

  const onRevoke = (): void => {
    if (asking === null) {
      return;
    }
    revoke.mutate(asking.id, { onSettled: () => setAsking(null) });
  };

  return (
    <>
      <Table caption={t("settings.keys.caption")} stack>
        <THead>
          <TR>
            <TH>{t("settings.keys.column.name")}</TH>
            <TH>{t("settings.keys.column.scope")}</TH>
            <TH>{t("settings.keys.column.created")}</TH>
            <TH>{t("settings.keys.column.lastUsed")}</TH>
            <TH>{t("settings.keys.column.actions")}</TH>
          </TR>
        </THead>
        <TBody>
          {keys.map((key) => (
            <TR key={key.id}>
              <TD label={t("settings.keys.column.name")}>{key.name}</TD>
              <TD label={t("settings.keys.column.scope")}>{scopeText(key.scope)}</TD>
              <TD label={t("settings.keys.column.created")}>{dateText(key.created_at)}</TD>
              <TD label={t("settings.keys.column.lastUsed")}>
                {key.last_used_at === null ? t("settings.keys.never") : dateText(key.last_used_at)}
              </TD>
              <TD label={t("settings.keys.column.actions")}>
                <Button
                  size="small"
                  variant="quiet"
                  aria-label={t("settings.keys.revokeNamed", { name: key.name })}
                  onClick={() => {
                    revoke.reset();
                    setAsking(key);
                  }}
                >
                  {t("settings.keys.revoke")}
                </Button>
              </TD>
            </TR>
          ))}
        </TBody>
      </Table>
      {revoke.isError ? (
        <Notice kind="failure" live title={t("settings.keys.revokeFailed")}>
          {messageOf(t, revoke.error)}
        </Notice>
      ) : null}
      <Dialog
        open={asking !== null}
        onClose={() => setAsking(null)}
        kind="confirm"
        title={t("settings.keys.revoke.title", { name: asking?.name ?? "" })}
        initialFocus={keep}
        actions={
          <>
            <Button ref={keep} onClick={() => setAsking(null)}>
              {t("settings.keys.revoke.keep")}
            </Button>
            <Button variant="destructive" busy={revoke.isPending} onClick={onRevoke}>
              {t("settings.keys.revoke")}
            </Button>
          </>
        }
      >
        <p>{t("settings.keys.revoke.body")}</p>
      </Dialog>
    </>
  );
}

/** The API keys card of the Settings page. */
export function KeysCard() {
  const t = useT();
  const keys = useGatewayKeys();
  let body: ReactNode;
  if (keys.isError && isNotAvailable(keys.error)) {
    body = (
      <Notice kind="info" title={t("settings.keys.notAvailable.title")}>
        {t("settings.keys.notAvailable.body")}
      </Notice>
    );
  } else if (keys.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("settings.keys.readFailed")}
        actions={
          <Button size="small" onClick={() => void keys.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
        {messageOf(t, keys.error)}
      </Notice>
    );
  } else if (keys.data === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("settings.keys.reading")}
      </p>
    );
  } else {
    body = (
      <div className={styles.form}>
        <p className={styles.quiet}>{t("settings.keys.intro")}</p>
        <KeyList keys={keys.data.keys} />
        <CreateKeyForm />
      </div>
    );
  }
  return <Card title={t("settings.keys.title")}>{body}</Card>;
}
