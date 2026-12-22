import { ConversationInstructionsMax, MaxOutputMost } from "../../api/types.gen";
import { useT } from "../../strings";
import { TextArea } from "../../ui/TextArea";
import { TextField } from "../../ui/TextField";
import type { SettingsDraft, SettingsProblems } from "./chatSettings";
import styles from "./SettingsPanel.module.css";

/** Props of the settings panel. It is the content of the box panel. */
export interface SettingsPanelProps {
  /** The text of each field. */
  readonly draft: SettingsDraft;
  /** The fields that do not read as a value. Each one shows its error. */
  readonly problems: SettingsProblems;
  readonly onChange: (draft: SettingsDraft) => void;
}

// The limits as the person reads them: a comma between each three digits.
const count = new Intl.NumberFormat("en-US");

/** The fields of the settings of a conversation. Each field is empty by default. */
export function SettingsPanel({ draft, problems, onChange }: SettingsPanelProps) {
  const t = useT();
  return (
    <div className={styles.panel}>
      <TextArea
        label={t("chat.settings.instructions")}
        placeholder={t("chat.settings.instructions.placeholder")}
        rows={3}
        autoComplete="off"
        value={draft.instructions}
        error={problems.instructions ? t("chat.settings.instructions.error", { most: count.format(ConversationInstructionsMax) }) : undefined}
        onChange={(event) => onChange({ ...draft, instructions: event.target.value })}
      />
      <div className={styles.pair}>
        <TextField
          label={t("chat.settings.temperature")}
          inputMode="decimal"
          autoComplete="off"
          placeholder={t("chat.settings.default")}
          value={draft.temperature}
          error={problems.temperature ? t("chat.settings.temperature.error") : undefined}
          onChange={(event) => onChange({ ...draft, temperature: event.target.value })}
        />
        <TextField
          label={t("chat.settings.maxTokens")}
          inputMode="numeric"
          autoComplete="off"
          placeholder={t("chat.settings.default")}
          value={draft.maxTokens}
          error={problems.maxTokens ? t("chat.settings.maxTokens.error", { most: count.format(MaxOutputMost) }) : undefined}
          onChange={(event) => onChange({ ...draft, maxTokens: event.target.value })}
        />
      </div>
      <p className={styles.hint}>{t("chat.settings.hint")}</p>
    </div>
  );
}
