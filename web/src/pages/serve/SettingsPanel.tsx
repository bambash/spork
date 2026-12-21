import { useId, useLayoutEffect, useRef, useState, type FormEvent, type ReactNode, type Ref } from "react";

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
import { formatAmount } from "../../ui/format";
import { IconChevronRight, IconLoad } from "../../ui/icons";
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
  sameDraft,
  savedOptions,
  shownProposal,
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

/** Where the launch settings show: in the open row of Serve, or in the dialog of the Models page. */
export type LaunchSettingsVariant = "row" | "dialog";

export interface LaunchSettingsProps {
  readonly variant: LaunchSettingsVariant;
  readonly settings: ModelSettingsResponse | undefined;
  readonly readError: string | null;
  readonly busy: boolean;
  readonly problems: Readonly<Record<string, string>>;
  readonly loadMessage: string | null;
  /** The title of the load failure. Default: serve.settings.loadFailed. */
  readonly loadTitle?: string;
  readonly describeError: (error: unknown) => string;
  /**
   * Starts the load. options holds the values of the form. changed is false
   * when every field still holds the value it opened with: the row then sends
   * no options, so the load is the same as a load that names no settings.
   */
  readonly onLoad: (options: StartOptions, changed: boolean) => void;
  /** Closes the dialog. The dialog variant only: it shows Cancel. */
  readonly onCancel?: () => void;
  /** Shown last in the action row of a row. The dialog variant ignores it. */
  readonly endActions?: ReactNode;
  /** True while a load of another model runs: this row cannot load now, and says why. Default: false. */
  readonly locked?: boolean;
}

interface SettingsFormProps {
  readonly variant: LaunchSettingsVariant;
  readonly settings: ModelSettingsResponse;
  readonly busy: boolean;
  readonly problems: Readonly<Record<string, string>>;
  /** The failure of the last load, shown above the actions, or null. */
  readonly loadNotice: ReactNode;
  readonly describeError: (error: unknown) => string;
  readonly onLoad: (options: StartOptions, changed: boolean) => void;
  readonly onCancel?: (() => void) | undefined;
  readonly endActions?: ReactNode;
  readonly locked?: boolean;
  /** Gives the Load of the form to the caller, to move the focus to it. */
  readonly loadRef?: Ref<HTMLButtonElement>;
}

/** What the panel says after a save or a clear. */
type Outcome = "saved" | "cleared" | null;

// The form. It starts from the saved values once, when the settings are
// there. Save and Clear change the saved settings and load nothing; Load
// loads and saves nothing.
function SettingsForm({
  variant,
  settings,
  busy,
  problems,
  loadNotice,
  describeError,
  onLoad,
  onCancel,
  endActions,
  locked = false,
  loadRef,
}: SettingsFormProps) {
  const t = useT();
  const planId = useId();
  const save = useSaveModelSettings();
  const clear = useClearModelSettings();
  const [draft, setDraft] = useState<Draft>(() =>
    initialDraft(settings.settings, savedOptions(settings), settings.context_key),
  );
  const [notNumbers, setNotNumbers] = useState<readonly string[]>([]);
  const [outcome, setOutcome] = useState<Outcome>(null);
  // Changed means that a field holds another value than the one it opened with.
  const baseline = initialDraft(settings.settings, savedOptions(settings), settings.context_key);
  const changed = !sameDraft(draft, baseline);
  const simple = settings.settings.filter((s) => s.group === SettingGroupSimple);
  const advanced = settings.settings.filter((s) => s.group !== SettingGroupSimple);
  const advancedId = useId();
  // Open at the start when a saved value is in it, so the owner sees what a load uses.
  const [showAdvanced, setShowAdvanced] = useState(() => advanced.some((s) => s.key in settings.saved));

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
      onLoad(options, changed);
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
    if (shownProposal(settings).some((entry) => advanced.some((s) => s.key === entry.key))) {
      setShowAdvanced(true);
    }
  };

  const saveProblems = fieldErrors(save.error);
  const errorOf = (key: string): string | undefined =>
    notNumbers.includes(key) ? t("serve.settings.notANumber") : (saveProblems[key] ?? problems[key]);
  const unitOf = (key: string): string => settings.settings.find((setting) => setting.key === key)?.unit ?? "";
  const readNow = optionsOf(settings.settings, draft, settings.context_key).options;
  // An unchanged row sends no options, so it shows the values that the daemon gives.
  const planned = plannedValues(settings, variant === "row" && !changed ? {} : readNow);
  const hasSaved = Object.keys(settings.saved).length > 0;
  const noOptions = hasSaved && Object.keys(readNow).length === 0;
  const failed: unknown = save.isError ? save.error : clear.isError ? clear.error : null;

  const advancedHasError = advanced.some((s) => errorOf(s.key) !== undefined);
  const advancedOpen = showAdvanced || advancedHasError;
  const renderField = (setting: Setting) => (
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
  );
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
      {simple.length > 0 ? (
        <fieldset className={styles.group}>
          <legend className={styles.legend}>{t("serve.settings.simple")}</legend>
          {simple.map(renderField)}
        </fieldset>
      ) : null}
      {variant === "dialog" && advanced.length > 0 ? (
        <fieldset className={styles.group}>
          <legend className={styles.legend}>{t("serve.settings.advanced")}</legend>
          {advanced.map(renderField)}
        </fieldset>
      ) : null}
      {variant === "row" && advanced.length > 0 ? (
        <div className={styles.advanced}>
          <Button
            variant="quiet"
            className={styles.disclosure}
            icon={<IconChevronRight size={16} className={styles.chevron} />}
            aria-expanded={advancedOpen}
            aria-controls={advancedId}
            onClick={() => setShowAdvanced(!advancedOpen)}
          >
            {t("serve.settings.advancedCount", { count: formatAmount(advanced.length) })}
          </Button>
          <fieldset id={advancedId} className={styles.group} hidden={!advancedOpen}>
            <legend className="visually-hidden">{t("serve.settings.advanced")}</legend>
            {advanced.map(renderField)}
          </fieldset>
        </div>
      ) : null}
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
        {variant === "dialog" ? <p className={styles.quiet}>{t("serve.settings.listLoad")}</p> : null}
      </section>
      {outcome === "saved" ? (
        <Notice kind="success" live title={t(variant === "row" ? "serve.settings.savedRow" : "serve.settings.saved")} />
      ) : null}
      {outcome === "cleared" ? <Notice kind="success" live title={t("serve.settings.cleared")} /> : null}
      {failed !== null ? (
        <Notice kind="failure" live title={t("serve.settings.saveFailed")}>
          {describeError(failed)}
        </Notice>
      ) : null}
      {noOptions ? <Notice kind="info" title={t("serve.settings.noOptions")} /> : null}
      {variant === "row" && locked ? <p className={styles.quiet}>{t("serve.oneAtATime")}</p> : null}
      {variant === "row" ? loadNotice : null}
      {variant === "row" ? (
        <div className={styles.rowActions} data-row-actions="true">
          <Button
            type="submit"
            variant="primary"
            icon={<IconLoad />}
            busy={busy}
            disabled={save.isPending || clear.isPending || locked}
            ref={loadRef}
          >
            {t("action.load")}
          </Button>
          <Button variant="quiet" busy={save.isPending} disabled={clear.isPending || busy} onClick={onSave}>
            {t("serve.settings.save")}
          </Button>
          {hasSaved ? (
            <Button variant="quiet" busy={clear.isPending} disabled={save.isPending || busy} onClick={onClear}>
              {t("serve.settings.clear")}
            </Button>
          ) : null}
          {endActions ? <div className={styles.endActions}>{endActions}</div> : null}
        </div>
      ) : (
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
      )}
    </form>
  );
}

interface BareLoadProps {
  readonly busy: boolean;
  readonly locked: boolean;
  readonly endActions: ReactNode;
  readonly onLoad: () => void;
  readonly handoff: { current: boolean };
}

// The Load of a row whose settings are not read yet. When it leaves with the
// focus, the form marks the handoff, so the focus moves to the Load of the form.
function BareLoad({ busy, locked, endActions, onLoad, handoff }: BareLoadProps) {
  const t = useT();
  const ref = useRef<HTMLButtonElement>(null);
  useLayoutEffect(
    () => () => {
      handoff.current = ref.current !== null && ref.current === document.activeElement;
    },
    [handoff],
  );
  return (
    <>
      {locked ? <p className={styles.quiet}>{t("serve.oneAtATime")}</p> : null}
      <div className={styles.rowActions} data-row-actions="true">
        <Button ref={ref} variant="primary" icon={<IconLoad />} busy={busy} disabled={locked} onClick={onLoad}>
          {t("action.load")}
        </Button>
        {endActions ? <div className={styles.endActions}>{endActions}</div> : null}
      </div>
    </>
  );
}

export function LaunchSettings({
  variant,
  settings,
  readError,
  busy,
  problems,
  loadMessage,
  loadTitle,
  describeError,
  onLoad,
  onCancel,
  endActions,
  locked = false,
}: LaunchSettingsProps) {
  const t = useT();
  // Set when the bare Load of a row had the focus and leaves for the form.
  const handoff = useRef(false);
  const loadRef = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    if (settings !== undefined && handoff.current) {
      handoff.current = false;
      loadRef.current?.focus();
    }
  }, [settings]);
  const loadNotice =
    loadMessage === null ? null : (
      <Notice kind="failure" live title={loadTitle ?? t("serve.settings.loadFailed")}>
        {loadMessage}
      </Notice>
    );
  // A row can load before its settings are read, or when they cannot be read.
  const bare =
    variant === "row" ? (
      <BareLoad
        busy={busy}
        locked={locked}
        endActions={endActions}
        onLoad={() => onLoad({}, false)}
        handoff={handoff}
      />
    ) : null;
  if (readError !== null) {
    return (
      <>
        <Notice kind="failure" title={t("serve.settings.failed")}>
          {readError}
        </Notice>
        {variant === "row" ? loadNotice : null}
        {bare}
      </>
    );
  }
  if (settings === undefined) {
    return (
      <>
        <p className={styles.quiet}>
          <Spinner size={16} /> {t("serve.settings.reading")}
        </p>
        {variant === "row" ? loadNotice : null}
        {bare}
      </>
    );
  }
  const form = (
    <SettingsForm
      variant={variant}
      settings={settings}
      busy={busy}
      problems={problems}
      loadNotice={loadNotice}
      describeError={describeError}
      onLoad={onLoad}
      onCancel={onCancel}
      endActions={endActions}
      locked={locked}
      loadRef={loadRef}
    />
  );
  // The dialog shows its failure above the form, as it did before the rows.
  return variant === "dialog" ? (
    <>
      {loadNotice}
      {form}
    </>
  ) : (
    form
  );
}

/**
 * The launch settings dialog of the Models page. Its props and its behavior
 * are the same as before the rows of Serve: a load sends its options, and the
 * dialog closes only when the load starts with them.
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
  return (
    <Dialog open onClose={onClose} title={t("serve.settings.title", { model: model.name })}>
      <LaunchSettings
        variant="dialog"
        settings={settings}
        readError={readError}
        busy={busy}
        problems={problems}
        loadMessage={loadMessage}
        describeError={describeError}
        onLoad={(options) => onLoad(options)}
        onCancel={onClose}
      />
      {readError === null && settings !== undefined ? (
        <ModelFactsPanel model={model.id} describeError={describeError} />
      ) : null}
    </Dialog>
  );
}
