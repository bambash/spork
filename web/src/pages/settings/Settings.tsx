import { GatewayCard } from "./GatewayCard";
import { KeysCard } from "./KeysCard";
import { PasswordCard } from "./PasswordCard";
import styles from "./Settings.module.css";
import { WorkbenchCard } from "./WorkbenchCard";

/** The Settings page: the gateway and its API keys, and the workbench address and password. The other settings come later. */
export function Settings() {
  return (
    <div className={styles.settings}>
      <GatewayCard />
      <KeysCard />
      <WorkbenchCard />
      <PasswordCard />
    </div>
  );
}
