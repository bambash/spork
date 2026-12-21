import { useState, type FormEvent, type ReactNode } from "react";

import type { GatewaySettings as GatewayState } from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Checkbox } from "../../ui/Checkbox";
import { Command } from "../../ui/Command";
import { Notice } from "../../ui/Notice";
import { Segmented } from "../../ui/Segmented";
import { Spinner } from "../../ui/Spinner";
import { TextField } from "../../ui/TextField";
import { isNotAvailable } from "../serve/fleet";
import { messageOf } from "../serve/Serve";
import {
  fieldOf,
  hostOf,
  modeOf,
  parsePort,
  toggleEngine,
  useGatewaySettings,
  useSaveGateway,
  type AddressMode,
} from "./gateway";
import { useGatewayKeys } from "./keys";
import styles from "./Settings.module.css";

/** A problem that the page finds before it sends the request. */
interface LocalProblem {
  readonly field: "host" | "port";
  readonly message: string;
}

/** Where the gateway listens now, with the URLs that clients use. */
function Listening({ settings }: { readonly settings: GatewayState }) {
  const t = useT();
  if (settings.client_urls.length === 0) {
    return <Notice kind="caution" title={t("settings.gateway.notListening")} />;
  }
  return (
    <div className={styles.listening}>
      <p className={styles.quiet}>{t("settings.gateway.bound", { address: settings.bound_addr })}</p>
      {settings.client_urls.map((url) => (
        <Command key={url} command={url} label={t("settings.gateway.clientUrl")} />
      ))}
    </div>
  );
}

/** The form. It mounts when the saved values are there, and takes them as its first values. */
function GatewayForm({ saved }: { readonly saved: GatewayState }) {
  const t = useT();
  const save = useSaveGateway();
  const keys = useGatewayKeys();
  // While no key exists, an address for other machines is refused, so the page says so first.
  const noKey = keys.data !== undefined && keys.data.keys.length === 0;
  const [mode, setMode] = useState<AddressMode>(() => modeOf(saved.host));
  const [typed, setTyped] = useState(() => (modeOf(saved.host) === "address" ? saved.host : ""));
  const [portText, setPortText] = useState(() => String(saved.port));
  const [engines, setEngines] = useState<readonly string[]>(() => saved.on_demand_engines);
  // Whether the last save sent another address. It picks the success notice.
  const [moved, setMoved] = useState(true);
  const [local, setLocal] = useState<LocalProblem | null>(null);

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (save.isPending) {
      return;
    }
    save.reset();
    const port = parsePort(portText);
    if (port === null) {
      setLocal({ field: "port", message: t("settings.gateway.port.notNumber") });
      return;
    }
    const host = hostOf(mode, typed);
    if (host === "") {
      setLocal({ field: "host", message: t("settings.gateway.ip.empty") });
      return;
    }
    setLocal(null);
    setMoved(host !== saved.host || port !== saved.port);
    save.mutate({ host, port, on_demand_engines: [...engines] });
  };

  const onMode = (next: AddressMode): void => {
    setMode(next);
    setLocal(null);
    save.reset();
  };

  const onEngine = (id: string, on: boolean): void => {
    setEngines(toggleEngine(engines, saved.on_demand_choices, id, on));
    save.reset();
  };

  const serverField = save.isError ? fieldOf(save.error) : null;
  // An error of the host shows beside the typed address. With another choice
  // there is no field to show it beside, so it goes into the notice.
  const besideField =
    serverField === "port" || serverField === "engines" || (serverField === "host" && mode === "address");
  const hostError =
    local?.field === "host" ? local.message : serverField === "host" ? messageOf(t, save.error) : undefined;
  const portError =
    local?.field === "port" ? local.message : serverField === "port" ? messageOf(t, save.error) : undefined;
  const enginesError = serverField === "engines" ? messageOf(t, save.error) : undefined;

  return (
    <form className={styles.form} onSubmit={onSubmit} noValidate>
      <p className={styles.quiet}>{t("settings.gateway.intro")}</p>
      <Segmented<AddressMode>
        label={t("settings.gateway.address")}
        options={[
          { value: "local", label: t("settings.gateway.address.local") },
          { value: "all", label: t("settings.gateway.address.all") },
          { value: "address", label: t("settings.gateway.address.one") },
        ]}
        value={mode}
        onChange={onMode}
      />
      {mode === "address" ? (
        <TextField
          label={t("settings.gateway.ip")}
          hint={t("settings.gateway.ip.hint")}
          error={hostError}
          mono
          value={typed}
          onChange={(event) => setTyped(event.target.value)}
          autoComplete="off"
          spellCheck={false}
        />
      ) : (
        <p className={styles.quiet}>
          {t(mode === "local" ? "settings.gateway.address.hintLocal" : "settings.gateway.address.hintAll")}
        </p>
      )}
      <TextField
        label={t("settings.gateway.port")}
        hint={t("settings.gateway.port.hint")}
        error={portError}
        mono
        inputMode="numeric"
        value={portText}
        onChange={(event) => setPortText(event.target.value)}
        className={styles.port}
      />
      {saved.on_demand_choices.length > 0 ? (
        <fieldset className={styles.engines}>
          <legend className={styles.legend}>{t("settings.gateway.onDemand.title")}</legend>
          <p className={styles.quiet}>{t("settings.gateway.onDemand.body")}</p>
          {saved.on_demand_choices.map((choice) => (
            <Checkbox
              key={choice.id}
              label={choice.name}
              checked={engines.includes(choice.id)}
              onChange={(event) => onEngine(choice.id, event.currentTarget.checked)}
            />
          ))}
          {enginesError !== undefined ? <Notice kind="failure" live title={enginesError} /> : null}
        </fieldset>
      ) : null}
      {mode !== "local" && noKey ? (
        <Notice kind="caution" title={t("settings.gateway.lan.noKey.title")}>
          {t("settings.gateway.lan.noKey.body")}
        </Notice>
      ) : null}
      {mode !== "local" && !noKey ? (
        <Notice kind="caution" title={t("settings.gateway.lan.title")}>
          {t("settings.gateway.lan.body")}
        </Notice>
      ) : null}
      {saved.lan ? (
        <Notice kind="caution" title={t("settings.gateway.plainHttp.title")}>
          {t("settings.gateway.plainHttp.body")}
        </Notice>
      ) : null}
      <div className={styles.actions}>
        <Button type="submit" variant="primary" busy={save.isPending}>
          {t("action.save")}
        </Button>
      </div>
      {save.isSuccess ? (
        <Notice kind="success" live title={t(moved ? "settings.gateway.saved" : "settings.gateway.savedOnDemand")} />
      ) : null}
      {save.isError && !besideField ? (
        <Notice kind="failure" live title={t("settings.gateway.saveFailed")}>
          {messageOf(t, save.error)}
        </Notice>
      ) : null}
      {saved.lan_fallback === true ? (
        <Notice kind="caution" title={t("settings.gateway.fallback.title")}>
          {t("settings.gateway.fallback.body", { host: saved.host })}
        </Notice>
      ) : null}
    </form>
  );
}

/**
 * Where the gateway listens now, with the URLs that clients use. It sits
 * under Connect a client, so a person sees the address first. It shows
 * nothing while the value is read or when the service does not exist: the
 * form under Gateway and network settings shows those states.
 */
export function GatewayStatus() {
  const settings = useGatewaySettings();
  if (settings.data === undefined) {
    return null;
  }
  return <Listening settings={settings.data} />;
}

/** The gateway form in its card: the address, the port and the engines that load on demand. */
export function GatewaySettings() {
  const t = useT();
  const settings = useGatewaySettings();
  let body: ReactNode;
  if (settings.isError && isNotAvailable(settings.error)) {
    body = (
      <Notice kind="info" title={t("settings.gateway.notAvailable.title")}>
        {t("settings.gateway.notAvailable.body")}
      </Notice>
    );
  } else if (settings.isError) {
    body = (
      <Notice
        kind="failure"
        title={t("settings.gateway.readFailed")}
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
        <Spinner size={16} /> {t("settings.gateway.reading")}
      </p>
    );
  } else {
    body = <GatewayForm saved={settings.data} />;
  }
  return <Card title={t("settings.gateway.title")}>{body}</Card>;
}
