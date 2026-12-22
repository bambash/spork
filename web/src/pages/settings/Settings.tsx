import { useState } from "react";

import { LANFallbackCertificate, type ControlSettings, type GatewaySettings as GatewayState } from "../../api/types.gen";
import { useT } from "../../strings";
import { Disclosure } from "../../ui/Disclosure";
import { Link } from "../../ui/Link";
import { Section } from "../../ui/Section";
import { isNotAvailable } from "../serve/fleet";
import { CertificateCard } from "./CertificateCard";
import { ConversationsCard } from "./ConversationsCard";
import { GatewaySettings, GatewayStatus } from "./GatewayCard";
import { useGatewaySettings } from "./gateway";
import { KeysCard } from "./KeysCard";
import { PasswordCard } from "./PasswordCard";
import styles from "./Settings.module.css";
import { UpdatesCard } from "./UpdatesCard";
import { useControlSettings } from "./workbench";
import { WorkbenchCard } from "./WorkbenchCard";

/** Whether a host listens beyond this machine. The loopback hosts do not. */
export function listensBeyond(host: string): boolean {
  return !(host === "localhost" || host === "::1" || host.startsWith("127."));
}

/** The host of a bound address, such as 127.0.0.1:7777 or [::]:7776. */
export function hostOfBound(address: string): string {
  const cut = address.lastIndexOf(":");
  return (cut < 0 ? address : address.slice(0, cut)).replace(/^\[|\]$/g, "");
}

/** The facts of the gateway and the workbench that need a decision. */
export interface NetworkFacts {
  /** The saved host listens beyond this machine. It opens the section. */
  readonly beyond: boolean;
  /** The address that is bound now listens beyond this machine, and no fallback holds it on this machine. */
  readonly bound: boolean;
  /** The count of problems: a failed read or a fallback notice. */
  readonly problems: number;
}

/** Returns the facts that open the network settings and count on their button. */
export function networkFacts(
  gateway: { readonly data: GatewayState | undefined; readonly failed: boolean },
  controls: { readonly data: ControlSettings | undefined; readonly failed: boolean },
): NetworkFacts {
  const beyond =
    (gateway.data !== undefined && listensBeyond(gateway.data.host)) ||
    (controls.data !== undefined && listensBeyond(controls.data.host));
  const boundBeyond = (data: { readonly bound_addr: string; readonly lan_fallback?: boolean | undefined } | undefined) =>
    data !== undefined && data.bound_addr !== "" && data.lan_fallback !== true && listensBeyond(hostOfBound(data.bound_addr));
  const bound = boundBeyond(gateway.data) || boundBeyond(controls.data);
  const problems =
    (gateway.failed ? 1 : 0) +
    (controls.failed ? 1 : 0) +
    (gateway.data?.lan_fallback === true ? 1 : 0) +
    (controls.data?.lan_fallback === true || controls.data?.lan_fallback_reason === LANFallbackCertificate ? 1 : 0);
  return { beyond, bound, problems };
}

/**
 * The Settings page. The client address, the keys and the updates come
 * first. The gateway and network settings sit in a disclosure: it opens by
 * itself when the gateway or the workbench listens beyond this machine, or
 * when a read or a notice needs a decision, and it counts the problems on
 * its button when it is closed.
 */
export function Settings() {
  const t = useT();
  const gateway = useGatewaySettings();
  const controls = useControlSettings();
  // The person's choice wins over the facts once they open or close the section.
  const [chosen, setChosen] = useState<boolean | null>(null);
  const facts = networkFacts(
    {
      data: gateway.data,
      failed: gateway.isError && !isNotAvailable(gateway.error),
    },
    { data: controls.data, failed: controls.isError },
  );
  const wantOpen = facts.beyond || facts.problems > 0;
  // Once a fact opens the section, it stays open until the person closes it.
  const [opened, setOpened] = useState(false);
  if (wantOpen && !opened) {
    setOpened(true);
  }
  const open = chosen ?? (opened || wantOpen);

  return (
    <div className={styles.settings}>
      {facts.bound ? <p className={styles.quiet}>{t("settings.network.open")}</p> : null}
      <Section title={t("settings.connect.title")}>
        <GatewayStatus />
        <p className={styles.quiet}>
          {t("settings.connect.integrations")} <Link href="/integrations">{t("action.openIntegrations")}</Link>
        </p>
        <KeysCard />
      </Section>
      <UpdatesCard />
      <ConversationsCard />
      <p className={styles.quiet}>
        {t("settings.setup.line")} <Link href="/setup">{t("settings.setup.run")}</Link>
      </p>
      <Disclosure
        variant="section"
        label={t("settings.network.title")}
        description={t("settings.network.description")}
        problems={facts.problems}
        open={open}
        onOpenChange={setChosen}
      >
        <div className={styles.network}>
          <GatewaySettings />
          <WorkbenchCard />
          <CertificateCard />
          <PasswordCard />
        </div>
      </Disclosure>
    </div>
  );
}
