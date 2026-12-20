import { useId, useState, type FormEvent, type ReactNode } from "react";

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
import { LeaderList } from "../../ui/LeaderList";
import { Notice } from "../../ui/Notice";
import { Select } from "../../ui/Select";
import { Spinner } from "../../ui/Spinner";
import { Switch } from "../../ui/Switch";
import { TextField } from "../../ui/TextField";
import { useClearModelSettings, useSaveModelSettings } from "./fleet";
import { ModelFactsPanel } from "./ModelFacts";
import { ProposalNotice } from "./ProposalNotice";
import {
  fieldErrors,
  hintOf,
  initialDraft,
  optionsOf,
  placeholderOf,
  plannedValues,
  savedOptions,
  sourcedText,
  withProposal,
  type Draft,
  type DraftValue,
  type StartOptions,
} from "./settings";
import styles from "./SettingsPanel.module.css";

/** Props of the settings panel. */
export interface SettingsPanelProps {
  /** The model to load. */
  readonly model: Model;
  /** The settings of the engine of the model, with its saved settings, or undefined while they are read. */
  readonly settings: ModelSettingsResponse | undefined;
  /** Why the settings could not be read, for people, or null. */
  readonly readError: string | null;
  /** True while the load runs. */
  readonly busy: boolean;
  /** The message of each setting that the daemon refused at the load, by option name. */
  readonly problems: Readonly<Record<string, string>>;
  /** Why the last load from the panel failed, for people, or null. */
  readonly loadMessage: string | null;
  /** Returns the text of an error of a save or a clear, for people. */
  readonly describeError: (error: unknown) => string;
  /** Starts the load with the values of the form. It saves nothing. */
  readonly onLoad: (options: StartOptions) => void;
  readonly onClose: () => void;
}

interface SettingFieldProps {
  readonly setting: Setting;
  readonly value: DraftValue;
  readonly hint: string;
  readonly error: string | undefined;
  readonly placeholder: string | undefined;
  readonly onChange: (value: DraftValue) => void;
}

// One control for one setting, by its type.
function SettingField({ setting, value, hint, error, placeholder, onChange }: SettingFieldProps) {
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
          placeholder={placeholder}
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
          placeholder={placeholder}
          value={text}
          onChange={(event) => onChange(event.currentTarget.value)}
        />
      );
  }
}

interface SettingsFormProps {
  readonly settings: ModelSettingsResponse;
  readonly busy: boolean;
  readonly problems: Readonly<Record<string, string>>;
  readonly describeError: (error: unknown) => string;
  readonly onLoad: (options: StartOptions) => void;
  readonly onCancel: () => void;
}

/** What the panel says after a save or a clear. */
type Outcome = "saved" | "cleared" | null;

// The form. It starts from the saved values once, when the settings are
// there. Save and Clear change the saved settings and load nothing; Load
// loads and saves nothing.
function SettingsForm({ settings, busy, problems, describeError, onLoad, onCancel }: SettingsFormProps) {
  const t = useT();
  const planId = useId();
  const save = useSaveModelSettings();
  const clear = useClearModelSettings();
  const [draft, setDraft] = useState<Draft>(() =>
    initialDraft(settings.settings, savedOptions(settings), settings.context_key),
  );
  const [notNumbers, setNotNumbers] = useState<readonly string[]>([]);
  const [outcome, setOutcome] = useState<Outcome>(null);

  // Reads the fields and marks each field whose text is no number. It
  // returns null when a field has such a text.
  const read = (): StartOptions | null => {
    const result = optionsOf(settings.settings, draft, settings.context_key);
    setNotNumbers(result.notNumbers);
    return result.notNumbers.length === 0 ? result.options : null;
  };

  const submit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (busy) {
      return;
    }
    const options = read();
    if (options !== null) {
      onLoad(options);
    }
  };

  const onSave = (): void => {
    if (save.isPending) {
      return;
    }
    const options = read();
    if (options === null) {
      return;
    }
    clear.reset();
    setOutcome(null);
    save.mutate({ model: settings.model, options }, { onSuccess: () => setOutcome("saved") });
  };

  const onClear = (): void => {
    if (clear.isPending) {
      return;
    }
    save.reset();
    setOutcome(null);
    clear.mutate(settings.model, {
      onSuccess: () => {
        setDraft(initialDraft(settings.settings, {}, settings.context_key));
        setNotNumbers([]);
        setOutcome("cleared");
      },
    });
  };

  // Puts the proposed values into the fields. It saves and loads nothing.
  const takeProposal = (): void => {
    if (save.isError) {
      save.reset();
    }
    setDraft((old) => withProposal(settings, old));
  };

  const saveProblems = fieldErrors(save.error);
  const errorOf = (key: string): string | undefined =>
    notNumbers.includes(key) ? t("serve.settings.notANumber") : (saveProblems[key] ?? problems[key]);
  const unitOf = (key: string): string => settings.settings.find((setting) => setting.key === key)?.unit ?? "";
  const readNow = optionsOf(settings.settings, draft, settings.context_key).options;
  const planned = plannedValues(settings, readNow);
  const hasSaved = Object.keys(settings.saved).length > 0;
  const noOptions = hasSaved && Object.keys(readNow).length === 0;
  const failed: unknown = save.isError ? save.error : clear.isError ? clear.error : null;

  const groups = [
    { id: "simple", legend: t("serve.settings.simple"), list: settings.settings.filter((s) => s.group === SettingGroupSimple) },
    { id: "advanced", legend: t("serve.settings.advanced"), list: settings.settings.filter((s) => s.group !== SettingGroupSimple) },
  ];
  return (
    <form className={styles.form} onSubmit={submit} noValidate>
      {settings.saved_problems.length > 0 ? (
        <Notice kind="caution" title={t("serve.settings.savedProblems")}>
          <ul className={styles.problems}>
            {settings.saved_problems.map((problem) => (
              <li key={problem.key}>{t("serve.settings.problem", { key: problem.key, message: problem.message })}</li>
            ))}
          </ul>
        </Notice>
      ) : null}
      <ProposalNotice settings={settings} describeError={describeError} onUse={takeProposal} />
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
                placeholder={placeholderOf(t, settings, setting)}
                onChange={(value) => {
                  // A refusal of the last save belongs to the old values: it leaves with the edit.
                  if (save.isError) {
                    save.reset();
                  }
                  setDraft((old) => ({ ...old, [setting.key]: value }));
                }}
              />
            ))}
          </fieldset>
        ),
      )}
      <section className={styles.plan} aria-labelledby={planId}>
        <h3 id={planId} className={styles.planTitle}>
          {t("serve.settings.plan.title")}
        </h3>
        {planned.length === 0 ? (
          <p className={styles.quiet}>{t("serve.launch.defaults")}</p>
        ) : (
          <LeaderList
            items={planned.map((entry) => ({
              label: entry.key,
              value: sourcedText(t, entry.value, unitOf(entry.key), entry.source),
            }))}
            unknownText={t("reading.none")}
          />
        )}
        <p className={styles.quiet}>{t("serve.settings.listLoad")}</p>
      </section>
      {outcome === "saved" ? <Notice kind="success" live title={t("serve.settings.saved")} /> : null}
      {outcome === "cleared" ? <Notice kind="success" live title={t("serve.settings.cleared")} /> : null}
      {failed !== null ? (
        <Notice kind="failure" live title={t("serve.settings.saveFailed")}>
          {describeError(failed)}
        </Notice>
      ) : null}
      {noOptions ? <Notice kind="info" title={t("serve.settings.noOptions")} /> : null}
      <div className={styles.actions}>
        <Button variant="quiet" onClick={onCancel}>
          {t("serve.settings.cancel")}
        </Button>
        {hasSaved ? (
          <Button variant="quiet" busy={clear.isPending} disabled={save.isPending || busy} onClick={onClear}>
            {t("serve.settings.clear")}
          </Button>
        ) : null}
        <Button busy={save.isPending} disabled={clear.isPending || busy} onClick={onSave}>
          {t("serve.settings.save")}
        </Button>
        <Button
          type="submit"
          variant="primary"
          icon={<IconLoad />}
          busy={busy}
          disabled={save.isPending || clear.isPending}
        >
          {t("action.load")}
        </Button>
      </div>
    </form>
  );
}

/**
 * The launch settings of one load: the settings of the engine of the model,
 * grouped, each with its default, filled with the saved values of the
 * model. It says what a load sends and where each value comes from, saves
 * and clears the settings of the model, and shows a refused value beside
 * its field.
 */
export function SettingsPanel({
  model,
  settings,
  readError,
  busy,
  problems,
  loadMessage,
  describeError,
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
          busy={busy}
          problems={problems}
          describeError={describeError}
          onLoad={onLoad}
          onCancel={onClose}
        />
        <ModelFactsPanel model={model.id} describeError={describeError} />
      </>
    );
  }
  return (
    <Dialog open onClose={onClose} title={t("serve.settings.title", { model: model.name })}>
      {body}
    </Dialog>
  );
}
