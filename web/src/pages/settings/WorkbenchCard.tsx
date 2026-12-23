import { useState, type FormEvent, type ReactNode } from "react";

import { LANFallbackCertificate, type ControlSettings, type ControlSettingsRequest } from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Command } from "../../ui/Command";
import { Notice } from "../../ui/Notice";
import { Segmented } from "../../ui/Segmented";
import { Spinner } from "../../ui/Spinner";
import { TextField } from "../../ui/TextField";
import { messageOf } from "../serve/Serve";
import { listensBeyond, parsePort, useGatewaySettings } from "./gateway";
import styles from "./Settings.module.css";
import {
  addressesMessage,
  controlFieldOf,
  hostOfMode,
  isLocalRefusal,
  modeOfHost,
  removesOpenAddress,
  sameAddresses,
  splitAddresses,
  useControlSettings,
  useSaveControl,
  type WorkbenchMode,
} from "./workbench";

/** Where the workbench listens now, and the addresses to open it at. */
function Listening({ settings }: { readonly settings: ControlSettings }) {
  const t = useT();
  return (
    <div className={styles.listening}>
      <p className={styles.quiet}>{t("settings.workbench.bound", { address: settings.bound_addr })}</p>
      {settings.workbench_urls.map((url) => (
        <Command key={url} command={url} label={t("settings.workbench.url")} />
      ))}
    </div>
  );
}

/** The key of the saved address in words: the mode and the host that the file holds. */
function summaryKey(saved: ControlSettings): StringKey {
  return modeOfHost(saved.host) === "all" ? "settings.workbench.savedAll" : "settings.workbench.savedLocal";
}

/** The form. It mounts when the saved values are there. A session from another device sees the values and why it cannot change them. */
function WorkbenchForm({ saved, hostname }: { readonly saved: ControlSettings; readonly hostname: string }) {
  const t = useT();
  const save = useSaveControl();
  const gateway = useGatewaySettings();
  const [mode, setMode] = useState<WorkbenchMode>(() => modeOfHost(saved.host));
  const [portText, setPortText] = useState(() => String(saved.port));
  // The text of the further addresses, once the person edits the field. Null means the person has not
  // edited it, so the field shows the saved list and a save sends no list.
  const [addressText, setAddressText] = useState<string | null>(null);
  const [local, setLocal] = useState<string | null>(null);
  // The field of further addresses is for a forwarded port. It stays closed for a person who listens on this
  // machine only and has no address. A gateway on the network is a forwarded port too, so the field shows then.
  // A gateway read that is out or has failed counts as not on the network.
  const gatewayOnNetwork = gateway.data !== undefined && listensBeyond(gateway.data.host);
  const showAddresses = mode === "all" || saved.addresses.length > 0 || gatewayOnNetwork;
  const addressValue = addressText ?? saved.addresses.join(", ");

  if (!saved.can_change) {
    return (
      <div className={styles.form}>
        <Notice kind="info" title={t("settings.workbench.localOnly.title")}>
          {t("settings.workbench.localOnly.body")}
        </Notice>
        <p className={styles.quiet}>{t(summaryKey(saved), { host: saved.host, port: String(saved.port) })}</p>
        <Listening settings={saved} />
      </div>
    );
  }

  // A refusal of another device: the controls stop, and the calm notice says why.
  const refused = save.isError && isLocalRefusal(save.error);

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (save.isPending || refused) {
      return;
    }
    save.reset();
    const port = parsePort(portText);
    if (port === null) {
      setLocal(t("settings.workbench.port.notNumber"));
      return;
    }
    setLocal(null);
    // Only a change of the mode changes the host. A saved loopback host such as 127.0.0.2 stays as it is.
    const host = mode === modeOfHost(saved.host) ? saved.host : hostOfMode(mode);
    const body: ControlSettingsRequest = { host, port };
    // The list goes only when the person edited the field and the entries differ from the list that is saved
    // now. A page that reads the settings again keeps an untouched field out of the request, so no save puts
    // back or empties a list that changed behind the page.
    if (showAddresses && addressText !== null) {
      const addresses = splitAddresses(addressText);
      if (!sameAddresses(addresses, saved.addresses)) {
        body.addresses = addresses;
      }
    }
    save.mutate(body, {
      // The field shows the saved list again, so the next save reads it from the settings.
      onSuccess: () => setAddressText(null),
    });
  };

  const field = save.isError ? controlFieldOf(save.error) : null;
  // The daemon's words name the setting. The page puts the label of the field in their place, in every place that shows them.
  const errorText = save.isError
    ? field === "addresses"
      ? addressesMessage(t, messageOf(t, save.error))
      : messageOf(t, save.error)
    : undefined;
  const portError = local ?? (field === "port" ? errorText : undefined);
  const addressesError = showAddresses && field === "addresses" ? errorText : undefined;

  return (
    <form className={styles.form} onSubmit={onSubmit} noValidate>
      <p className={styles.quiet}>{t("settings.workbench.intro")}</p>
      <p className={styles.quiet}>{t(summaryKey(saved), { host: saved.host, port: String(saved.port) })}</p>
      <Segmented<WorkbenchMode>
        label={t("settings.workbench.address")}
        disabled={refused}
        options={[
          { value: "local", label: t("settings.workbench.address.local") },
          { value: "all", label: t("settings.workbench.address.all") },
        ]}
        value={mode}
        onChange={(next) => {
          setMode(next);
          save.reset();
        }}
      />
      <TextField
        label={t("settings.workbench.port")}
        hint={t("settings.workbench.port.hint")}
        error={portError}
        mono
        inputMode="numeric"
        disabled={refused}
        value={portText}
        onChange={(event) => setPortText(event.target.value)}
        className={styles.port}
      />
      {showAddresses ? (
        <TextField
          label={t("settings.workbench.addresses")}
          hint={t("settings.workbench.addresses.hint")}
          error={addressesError}
          mono
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          disabled={refused}
          value={addressValue}
          onChange={(event) => setAddressText(event.target.value)}
          className={styles.addresses}
        />
      ) : null}
      {/* Not live: the notice would speak at every key. Save stays on. */}
      {showAddresses && removesOpenAddress(saved.addresses, addressText, hostname) ? (
        <Notice kind="caution" title={t("settings.workbench.addresses.removesOpen.title", { address: hostname })}>
          {t("settings.workbench.addresses.removesOpen.body")}
        </Notice>
      ) : null}
      {mode === "all" ? (
        <Notice kind="info" title={t("settings.workbench.https.title")}>
          {t("settings.workbench.https.body")}
        </Notice>
      ) : null}
      {mode === "all" && !saved.password_set ? (
        <Notice kind="caution" title={t("settings.workbench.noPassword.title")}>
          {t("settings.workbench.noPassword.body")}
        </Notice>
      ) : null}
      <p className={styles.quiet}>{t("settings.workbench.nextStart")}</p>
      <div className={styles.actions}>
        <Button type="submit" variant="primary" busy={save.isPending} disabled={refused}>
          {t("action.save")}
        </Button>
      </div>
      {save.isSuccess ? <Notice kind="success" live title={t("settings.workbench.saved")} /> : null}
      {refused ? (
        <Notice kind="info" live title={t("settings.workbench.localOnly.title")}>
          {t("settings.workbench.localOnly.body")}
        </Notice>
      ) : null}
      {save.isError && !refused && field !== "port" && (field !== "addresses" || !showAddresses) ? (
        <Notice kind="failure" live title={t("settings.workbench.saveFailed")}>
          {errorText}
        </Notice>
      ) : null}
      {saved.lan_fallback_reason === LANFallbackCertificate ? (
        <Notice kind="caution" title={t("notify.httpsFailed.title")}>
          {t("settings.workbench.fallback.certificate.body")}
        </Notice>
      ) : saved.lan_fallback === true ? (
        <Notice kind="caution" title={t("settings.workbench.fallback.title")}>
          {t("settings.workbench.fallback.body")}
        </Notice>
      ) : null}
      <Listening settings={saved} />
    </form>
  );
}

/**
 * The Workbench address card of the Settings page. The page address is the
 * one the page is open through; a test may give another.
 */
export function WorkbenchCard({ hostname = window.location.hostname }: { readonly hostname?: string }) {
  const t = useT();
  const settings = useControlSettings();
  let body: ReactNode;
  if (settings.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("settings.workbench.readFailed")}
        actions={
          <Button size="small" onClick={() => void settings.refetch()}>
            {t("action.tryAgain")}
          </Button>
        }
      >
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
    body = <WorkbenchForm saved={settings.data} hostname={hostname} />;
  }
  return <Card title={t("settings.workbench.title")}>{body}</Card>;
}
