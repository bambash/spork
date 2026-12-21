import { useT } from "../../../strings";
import { Command } from "../../../ui/Command";
import { Link } from "../../../ui/Link";
import { GatewayStatus } from "../../settings/GatewayCard";
import styles from "../Setup.module.css";

/**
 * The connect step: the gateway address and the one command that starts a
 * coding agent through Spork. Setup changes no tool. Integrations does that,
 * behind its own preview.
 */
export function ConnectStep() {
  const t = useT();
  return (
    <>
      <p className={styles.quiet}>{t("setup.connect.intro")}</p>
      <GatewayStatus />
      <Command command={t("setup.connect.command")} label={t("setup.connect.commandLabel")} />
      <p className={styles.quiet}>
        <Link href="/integrations">{t("action.openIntegrations")}</Link>
      </p>
    </>
  );
}
