import type { Instance } from "../../api/types.gen";
import { useT } from "../../strings";
import { Command } from "../../ui/Command";
import { LeaderList } from "../../ui/LeaderList";
import { Notice } from "../../ui/Notice";
import styles from "./LaunchDetails.module.css";
import { sourcedText } from "./settings";

/** Props of the launch details. */
export interface LaunchDetailsProps {
  readonly instance: Instance;
}

/**
 * What the engine of an instance was started with: the launch settings that
 * differ from the defaults, each with where it came from, the saved
 * settings that the start left out, and the command line in a part that is
 * closed at first. It shows nothing when the daemon knows none of these.
 */
export function LaunchDetails({ instance }: LaunchDetailsProps) {
  const t = useT();
  const changed = Object.entries(instance.settings).sort(([a], [b]) => a.localeCompare(b));
  const leftOut = instance.left_out;
  if (changed.length === 0 && instance.command_line === "" && leftOut.length === 0) {
    return null;
  }
  return (
    <div className={styles.launch}>
      <h3 className={styles.title}>{t("serve.launch.title")}</h3>
      {changed.length === 0 ? (
        <p className={styles.quiet}>{t("serve.launch.defaults")}</p>
      ) : (
        <LeaderList
          items={changed.map(([key, value]) => ({
            label: key,
            value: sourcedText(t, value, "", instance.setting_sources[key]),
          }))}
          unknownText={t("reading.none")}
        />
      )}
      {leftOut.length > 0 ? (
        <Notice kind="caution" title={t("serve.launch.leftOut")}>
          <ul className={styles.leftOut}>
            {leftOut.map((problem) => (
              <li key={problem.key}>{t("serve.settings.problem", { key: problem.key, message: problem.message })}</li>
            ))}
          </ul>
        </Notice>
      ) : null}
      {instance.command_line !== "" ? (
        <details className={styles.command}>
          <summary>{t("serve.launch.command")}</summary>
          <Command command={instance.command_line} label={t("serve.launch.commandLabel")} />
        </details>
      ) : null}
    </div>
  );
}
