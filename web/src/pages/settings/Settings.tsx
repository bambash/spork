import { CertificateCard } from "./CertificateCard";
import { GatewayCard } from "./GatewayCard";
import { KeysCard } from "./KeysCard";
import { PasswordCard } from "./PasswordCard";
import styles from "./Settings.module.css";
import { UpdatesCard } from "./UpdatesCard";
import { WorkbenchCard } from "./WorkbenchCard";

/** The Settings page: the gateway and its API keys, the workbench address and password, and the daily check for engine updates. */
export function Settings() {
  return (
    <div className={styles.settings}>
      <GatewayCard />
      <KeysCard />
      <WorkbenchCard />
      <CertificateCard />
      <PasswordCard />
      <UpdatesCard />
    </div>
  );
}
