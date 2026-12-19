import { GatewayCard } from "./GatewayCard";
import { KeysCard } from "./KeysCard";
import styles from "./Settings.module.css";

/** The Settings page. It holds the gateway and its API keys for now; the other settings come later. */
export function Settings() {
  return (
    <div className={styles.settings}>
      <GatewayCard />
      <KeysCard />
    </div>
  );
}
