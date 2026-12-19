import { GatewayCard } from "./GatewayCard";
import styles from "./Settings.module.css";

/** The Settings page. It holds the gateway for now; the other settings come later. */
export function Settings() {
  return (
    <div className={styles.settings}>
      <GatewayCard />
    </div>
  );
}
