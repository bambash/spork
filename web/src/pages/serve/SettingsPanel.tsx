import { useState, type FormEvent, type ReactNode } from "react";

import {
  SettingBool,
  SettingChoice,
  SettingFloat,
  SettingGroupSimple,
  SettingInt,
  type Model,
  type ModelSettingsResponse,
  type Setting,
} from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { IconLoad } from "../../ui/icons";
import { Notice } from "../../ui/Notice";
import { Select } from "../../ui/Select";
import { Spinner } from "../../ui/Spinner";
import { Switch } from "../../ui/Switch";
import { TextField } from "../../ui/TextField";
import { hintOf, initialDraft, optionsOf, type Draft, type DraftValue, type StartOptions } from "./settings";
import styles from "./SettingsPanel.module.css";

/** Props of the settings panel. */
export interface SettingsPanelProps {
  /** The model to load. */
  readonly model: Model;
  /** The settings of the engine of the model, or undefined while they are read. */
  readonly settings: ModelSettingsResponse | undefined;
  /** Why the settings could not be read, for people, or null. */
  readonly readError: string | null;
  /** The values of the last load of the model. The form starts with them. */
  readonly last: StartOptions;
  /** True while the load runs. */
  readonly busy: boolean;
  /** The message of each setting that the daemon refused, by option name. */
  readonly problems: Readonly<Record<string, string>>;
  /** Why the last load from the panel failed, for people, or null. */
  readonly loadMessage: string | null;
  /** Starts the load with the settings that differ from the defaults. */
  readonly onLoad: (options: StartOptions) => void;
  readonly onClose: () => void;
}

interface SettingFieldProps {
  readonly setting: Setting;
  readonly value: DraftValue;
  readonly hint: string;
  readonly error: string | undefined;
  readonly onChange: (value: DraftValue) => void;
}

// One control for one setting, by its type.
function SettingField({ setting, value, hint, error, onChange }: SettingFieldProps) {
  const t = useT();
  const text = typeof value === "string" ? value : "";
  switch (setting.type) {
    case SettingBool:
      // A switch has no error line: the refusal takes the place of the hint.
      return (
        <Switch
          label={setting.label}
          hint={error ?? hint}
          checked={value === true}
          onChange={(event) => onChange(event.currentTarget.checked)}
        />
      );
    case SettingChoice: {
      const options = [
        ...(setting.default === null ? [{ value: "", label: t("serve.settings.engineDecides") }] : []),
        ...setting.choices.map((choice) => ({ value: choice, label: choice })),
      ];
      return (
        <Select
          label={setting.label}
          hint={hint}
          error={error}
          options={options}
          value={text}
          onChange={(event) => onChange(event.currentTarget.value)}
        />
      );
    }
    case SettingInt:
    case SettingFloat:
      return (
        <TextField
          label={setting.label}
          hint={hint}
          error={error}
          mono
          inputMode={setting.type === SettingInt ? "numeric" : "decimal"}
          suffix={setting.unit === "" ? undefined : setting.unit}
          value={text}
          onChange={(event) => onChange(event.currentTarget.value)}
        />
      );
    default:
      return (
        <TextField
          label={setting.label}
          hint={hint}
          error={error}
          value={text}
          onChange={(event) => onChange(event.currentTarget.value)}
        />
      );
  }
}

interface SettingsFormProps {
  readonly settings: ModelSettingsResponse;
  readonly last: StartOptions;
  readonly busy: boolean;
  readonly problems: Readonly<Record<string, string>>;
  readonly onLoad: (options: StartOptions) => void;
  readonly onCancel: () => void;
}

// The form. It starts from the last values once, when the settings are there.
function SettingsForm({ settings, last, busy, problems, onLoad, onCancel }: SettingsFormProps) {
  const t = useT();
  const [draft, setDraft] = useState<Draft>(() => initialDraft(settings.settings, last));
  const [notNumbers, setNotNumbers] = useState<readonly string[]>([]);

  const submit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (busy) {
      return;
    }
    const read = optionsOf(settings.settings, draft);
    setNotNumbers(read.notNumbers);
    if (read.notNumbers.length === 0) {
      onLoad(read.options);
    }
  };
  const errorOf = (key: string): string | undefined =>
    notNumbers.includes(key) ? t("serve.settings.notANumber") : problems[key];

  const groups = [
    { id: "simple", legend: t("serve.settings.simple"), list: settings.settings.filter((s) => s.group === SettingGroupSimple) },
    { id: "advanced", legend: t("serve.settings.advanced"), list: settings.settings.filter((s) => s.group !== SettingGroupSimple) },
  ];
  return (
    <form className={styles.form} onSubmit={submit} noValidate>
      {groups.map((group) =>
        group.list.length === 0 ? null : (
          <fieldset key={group.id} className={styles.group}>
            <legend className={styles.legend}>{group.legend}</legend>
            {group.list.map((setting) => (
              <SettingField
                key={setting.key}
                setting={setting}
                value={draft[setting.key] ?? ""}
                hint={hintOf(t, settings, setting)}
                error={errorOf(setting.key)}
                onChange={(value) => setDraft((old) => ({ ...old, [setting.key]: value }))}
              />
            ))}
          </fieldset>
        ),
      )}
      <div className={styles.actions}>
        <Button variant="quiet" onClick={onCancel}>
          {t("serve.settings.cancel")}
        </Button>
        <Button type="submit" variant="primary" icon={<IconLoad />} busy={busy}>
          {t("action.load")}
        </Button>
      </div>
    </form>
  );
}

/**
 * The launch settings of one load: the settings of the engine of the model,
 * grouped, each with its default, filled with the values of the last load.
 * A refused value shows beside its field.
 */
export function SettingsPanel({
  model,
  settings,
  readError,
  last,
  busy,
  problems,
  loadMessage,
  onLoad,
  onClose,
}: SettingsPanelProps) {
  const t = useT();
  let body: ReactNode;
  if (readError !== null) {
    body = (
      <Notice kind="failure" title={t("serve.settings.failed")}>
        {readError}
      </Notice>
    );
  } else if (settings === undefined) {
    body = (
      <p className={styles.quiet}>
        <Spinner size={16} /> {t("serve.settings.reading")}
      </p>
    );
  } else {
    body = (
      <>
        {loadMessage !== null ? (
          <Notice kind="failure" live title={t("serve.settings.loadFailed")}>
            {loadMessage}
          </Notice>
        ) : null}
        <SettingsForm
          settings={settings}
          last={last}
          busy={busy}
          problems={problems}
          onLoad={onLoad}
          onCancel={onClose}
        />
      </>
    );
  }
  return (
    <Dialog open onClose={onClose} title={t("serve.settings.title", { model: model.name })}>
      {body}
    </Dialog>
  );
}
