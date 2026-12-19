import type { Instance } from "../../api/types.gen";
import { useT } from "../../strings";
import { Command } from "../../ui/Command";
import { LeaderList } from "../../ui/LeaderList";
import styles from "./LaunchDetails.module.css";
import { valueText } from "./settings";

/** Props of the launch details. */
export interface LaunchDetailsProps {
  readonly instance: Instance;
}

/**
 * What the engine of an instance was started with: the launch settings that
 * differ from the defaults, and the command line in a part that is closed at
 * first. It shows nothing when the daemon knows neither.
 */
export function LaunchDetails({ instance }: LaunchDetailsProps) {
  const t = useT();
  const changed = Object.entries(instance.settings).sort(([a], [b]) => a.localeCompare(b));
  if (changed.length === 0 && instance.command_line === "") {
    return null;
  }
  return (
    <div className={styles.launch}>
      <h3 className={styles.title}>{t("serve.launch.title")}</h3>
      {changed.length === 0 ? (
        <p className={styles.quiet}>{t("serve.launch.defaults")}</p>
      ) : (
        <LeaderList
          items={changed.map(([key, value]) => ({ label: key, value: valueText(t, value) }))}
          unknownText={t("reading.none")}
        />
      )}
      {instance.command_line !== "" ? (
        <details className={styles.command}>
          <summary>{t("serve.launch.command")}</summary>
          <Command command={instance.command_line} label={t("serve.launch.commandLabel")} />
        </details>
      ) : null}
    </div>
  );
}
