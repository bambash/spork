import type { ReactNode } from "react";

import { useT } from "../../strings";
import { Command } from "../../ui/Command";
import { Link } from "../../ui/Link";
import { Section } from "../../ui/Section";
import { useGatewaySettings } from "../settings/gateway";
import { clientAddress } from "./connectData";
import styles from "./ConnectTool.module.css";

/**
 * The address that a tool uses to reach the gateway, with a button that
 * copies it. No key is read, shown or copied. When the gateway listens on no
 * address, or the settings cannot be read, the part says so and links on.
 */
export function ConnectTool({ host = window.location.hostname }: { readonly host?: string }) {
  const t = useT();
  const settings = useGatewaySettings();

  let body: ReactNode;
  if (settings.isError) {
    body = <Link href="/integrations">{t("action.openIntegrations")}</Link>;
  } else if (settings.data === undefined) {
    body = null;
  } else {
    const address = clientAddress(settings.data.client_urls, host);
    body =
      address === null ? (
        <>
          <p className={styles.hint}>{t("settings.gateway.notListening")}</p>
          <Link href="/settings">{t("action.openSettings")}</Link>
        </>
      ) : (
        <>
          <p className={styles.hint}>{t("home.connect.body")}</p>
          <Command command={address.url} label={t("settings.gateway.clientUrl")} />
          {address.machineOnly ? <p className={styles.hint}>{t("home.connect.machineOnly")}</p> : null}
          <p className={styles.hint}>{t("home.connect.keys")}</p>
          <Link href="/integrations">{t("home.connect.setup")}</Link>
        </>
      );
  }

  return (
    <Section title={t("home.connect.title")}>
      <div className={styles.body}>{body}</div>
    </Section>
  );
}
