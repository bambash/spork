import type { ReactNode } from "react";

import { SettingGroupSimple, type Instance } from "../../api/types.gen";
import { useT, type Translate } from "../../strings";
import { Command } from "../../ui/Command";
import { LeaderList } from "../../ui/LeaderList";
import { Notice } from "../../ui/Notice";
import styles from "./LaunchDetails.module.css";
import { plainLabel } from "./settingWords";
import { sourcedText } from "./settings";

// The label of a setting: its plain label, with the engine's name after it. A key with no plain label is its own name.
function labelOf(t: Translate, key: string): ReactNode {
  const plain = plainLabel(t, { context_key: "" }, { key, label: key, group: SettingGroupSimple });
  if (plain === key) {
    return key;
  }
  return (
    <>
      {plain} <span className={styles.code}>{key}</span>
    </>
  );
}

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
  const recipe = instance.recipe ?? "";
  if (changed.length === 0 && recipe === "" && instance.command_line === "" && leftOut.length === 0) {
    return null;
  }
  // The recipe comes first: it names the settings that follow it.
  const items = [
    ...(recipe === "" ? [] : [{ label: t("serve.launch.recipe"), value: recipe }]),
    ...changed.map(([key, value]) => ({
      // The instance keeps no setting metadata: a known key gets its plain label, and any other keeps its name.
      label: labelOf(t, key),
      value: sourcedText(t, value, "", instance.setting_sources[key]),
    })),
  ];
  return (
    <div className={styles.launch}>
      <h3 className={styles.title}>{t("serve.launch.title")}</h3>
      {items.length === 0 ? (
        <p className={styles.quiet}>{t("serve.launch.defaults")}</p>
      ) : (
        <LeaderList items={items} unknownText={t("reading.none")} />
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
