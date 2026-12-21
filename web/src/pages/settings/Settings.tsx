import { useState } from "react";

import { LANFallbackCertificate, type ControlSettings, type GatewaySettings as GatewayState } from "../../api/types.gen";
import { useT } from "../../strings";
import { Disclosure } from "../../ui/Disclosure";
import { Link } from "../../ui/Link";
import { Section } from "../../ui/Section";
import { isNotAvailable } from "../serve/fleet";
import { CertificateCard } from "./CertificateCard";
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

/** The facts of the gateway and the workbench that need a decision. */
export interface NetworkFacts {
  /** The gateway or the workbench listens beyond this machine. */
  readonly beyond: boolean;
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
  const problems =
    (gateway.failed ? 1 : 0) +
    (controls.failed ? 1 : 0) +
    (gateway.data?.lan_fallback === true ? 1 : 0) +
    (controls.data?.lan_fallback === true || controls.data?.lan_fallback_reason === LANFallbackCertificate ? 1 : 0);
  return { beyond, problems };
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
  const open = chosen ?? (facts.beyond || facts.problems > 0);

  return (
    <div className={styles.settings}>
      {facts.beyond ? <p className={styles.quiet}>{t("settings.network.open")}</p> : null}
      <Section title={t("settings.connect.title")}>
        <GatewayStatus />
        <p className={styles.quiet}>
          {t("settings.connect.integrations")} <Link href="/integrations">{t("action.openIntegrations")}</Link>
        </p>
        <KeysCard />
      </Section>
      <UpdatesCard />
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
