import { useEffect, useId, useLayoutEffect, useRef, useState, type FormEvent, type ReactNode, type Ref } from "react";

import {
  EngineStateWorking,
  SettingBool,
  SettingChoice,
  SettingFloat,
  SettingGroupSimple,
  SettingInt,
  SettingJSON,
  SettingPath,
  type ModelSettingsResponse,
  type Setting,
} from "../../api/types.gen";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { cx } from "../../ui/cx";
import { formatAmount } from "../../ui/format";
import { IconLoad } from "../../ui/icons";
import { LeaderList } from "../../ui/LeaderList";
import { Link } from "../../ui/Link";
import { Notice } from "../../ui/Notice";
import { Select } from "../../ui/Select";
import { Spinner } from "../../ui/Spinner";
import { Switch } from "../../ui/Switch";
import { TextArea } from "../../ui/TextArea";
import { TextField } from "../../ui/TextField";
import { useEngines } from "../engines/engineData";
import { useClearModelSettings, useSaveModelSettings } from "./fleet";
import { checkJSONSetting, jsonHint, jsonHintVars, type JSONProblem } from "./jsonSetting";
import { ProposalNotice } from "./ProposalNotice";
import { Recipes } from "./Recipes";
import { plainLabel } from "./settingWords";
import {
  fieldErrors,
  hintOf,
  initialDraft,
  loadSummary,
  optionsOf,
  placeholderOf,
  plannedValues,
  changedCount,
  recipeOf,
  sameDraft,
  savedOptions,
  sourcedText,
  withProposal,
  type Draft,
  type DraftValue,
  type StartOptions,
} from "./settings";
import styles from "./SettingsPanel.module.css";

interface SettingFieldProps {
  readonly setting: Setting;
  /** The plain label of the setting. */
  readonly label: string;
  readonly value: DraftValue;
  readonly hint: string;
  readonly error: string | undefined;
  readonly placeholder: string | undefined;
  readonly onChange: (value: DraftValue) => void;
}

interface JSONSettingFieldProps {
  readonly setting: Setting;
  readonly label: string;
  readonly value: string;
  readonly hint: string;
  readonly error: string | undefined;
  readonly onChange: (value: string) => void;
}

// The result of the last Check, with the text that it checked.
interface CheckResult {
  readonly text: string;
  readonly problem: JSONProblem | null;
}

// A JSON setting: a text area, and a Check that runs in the browser. Typing
// clears the result. The daemon's refusal shows in the same place as the other
// refusals, under the field.
function JSONSettingField({ setting, label, value, hint, error, onChange }: JSONSettingFieldProps) {
  const t = useT();
  const resultId = useId();
  const [result, setResult] = useState<CheckResult | null>(null);
  // A result for an older text does not show: the text changed without a click.
  const shown = result !== null && result.text === value ? result : null;
  // A clean check says nothing while the daemon's refusal shows: the refusal stays until the next Load or Save.
  const status =
    shown === null
      ? null
      : shown.problem === null
        ? error === undefined
          ? t("serve.settings.json.valid")
          : null
        : t(shown.problem.key, shown.problem.vars);
  return (
    <>
      <TextArea
        className={styles.json}
        label={label} code={setting.key}
        hint={[hint, t(jsonHint(setting), jsonHintVars(setting))].join(" ")}
        error={error}
        rows={4}
        spellCheck={false}
        autoComplete="off"
        value={value}
        aria-describedby={status === null ? undefined : resultId}
        onChange={(event) => {
          setResult(null);
          onChange(event.currentTarget.value);
        }}
      />
      <div className={styles.check}>
        <Button
          variant="quiet"
          onClick={() => setResult({ text: value, problem: checkJSONSetting(setting, value) })}
        >
          {t("serve.settings.json.check")}
        </Button>
        <p
          id={resultId}
          aria-live="polite"
          className={cx(styles.checkResult, shown?.problem && styles.checkProblem)}
        >
          {status}
        </p>
      </div>
    </>
  );
}

// One control for one setting, by its type.
function SettingField({ setting, label, value, hint, error, placeholder, onChange }: SettingFieldProps) {
  const t = useT();
  const text = typeof value === "string" ? value : "";
  switch (setting.type) {
    case SettingJSON:
      return (
        <JSONSettingField
          setting={setting}
          label={label}
          value={text}
          hint={hint}
          error={error}
          onChange={(next) => onChange(next)}
        />
      );
    case SettingPath:
      return (
        <TextField
          label={label} code={setting.key}
          hint={[hint, t("serve.settings.path.hint")].join(" ")}
          error={error}
          mono
          placeholder={placeholder}
          value={text}
          onChange={(event) => onChange(event.currentTarget.value)}
        />
      );
    case SettingBool:
      // A switch has no error line: the refusal takes the place of the hint.
      return (
        <Switch
          label={label} code={setting.key}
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
          label={label} code={setting.key}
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
          label={label} code={setting.key}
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
          label={label} code={setting.key}
          hint={hint}
          error={error}
          placeholder={placeholder}
          value={text}
          onChange={(event) => onChange(event.currentTarget.value)}
        />
      );
  }
}

export interface LaunchSettingsProps {
  readonly settings: ModelSettingsResponse | undefined;
  readonly readError: string | null;
  readonly busy: boolean;
  readonly problems: Readonly<Record<string, string>>;
  readonly loadMessage: string | null;
  /** The title of the load failure. Default: serve.settings.loadFailed. */
  readonly loadTitle?: string | undefined;
  readonly describeError: (error: unknown) => string;
  /**
   * Starts the load. options holds the values of the form. changed is false
   * when every field still holds the value it opened with: the row then sends
   * no options, so the load is the same as a load that names no settings.
   */
  readonly onLoad: (options: StartOptions, changed: boolean) => void;
  /** Shown last in the action row, apart from the actions of the form. */
  readonly endActions?: ReactNode;
  /** True while a load of another model runs: this row cannot load now, and says why. Default: false. */
  readonly locked?: boolean;
  /** The line that says why Load is off while locked. Default: the text of one model at a time. */
  readonly lockedText?: string | undefined;
  /**
   * Reports the values of the form: the options that Load would send, and
   * whether a field changed. It gets null while a field holds text that is no
   * number. The form reports when it opens and when either value changes.
   */
  readonly onDraftChange?: ((options: StartOptions | null, changed: boolean) => void) | undefined;
  /** Shown above the action row, beside Load. The fit of the model goes here. */
  readonly fit?: ReactNode;
  /** The name of the model, for the labels of its recipes. Default: the ID of the model. */
  readonly modelName?: string | undefined;
  /** Loads the model with a recipe of this name. Without it, the recipes of the model show no Load. */
  readonly onLoadRecipe?: ((name: string) => void) | undefined;
  /** The recipe that a loaded instance of the model holds, or null. */
  readonly loadedRecipe?: string | null | undefined;
}

interface SettingsFormProps {
  readonly settings: ModelSettingsResponse;
  readonly busy: boolean;
  readonly problems: Readonly<Record<string, string>>;
  /** The failure of the last load, shown above the actions, or null. */
  readonly loadNotice: ReactNode;
  readonly describeError: (error: unknown) => string;
  readonly onLoad: (options: StartOptions, changed: boolean) => void;
  readonly endActions?: ReactNode;
  readonly locked?: boolean;
  /** The line that says why Load is off while locked. Default: the text of one model at a time. */
  readonly lockedText?: string | undefined;
  /** Gives the Load of the form to the caller, to move the focus to it. */
  readonly loadRef?: Ref<HTMLButtonElement>;
  /** Reports the values of the form. See LaunchSettingsProps. */
  readonly onDraftChange?: ((options: StartOptions | null, changed: boolean) => void) | undefined;
  /** The fit of the model, above the action row. */
  readonly fit?: ReactNode;
  readonly modelName: string;
  readonly onLoadRecipe?: ((name: string) => void) | undefined;
  readonly loadedRecipe: string | null;
}

/** What the panel says after a save or a clear. */
type Outcome = "saved" | "cleared" | null;

// The form. It starts from the saved values once, when the settings are
// there. Save and Clear change the saved settings and load nothing; Load
// loads and saves nothing.
function SettingsForm({
  settings,
  busy,
  problems,
  loadNotice,
  describeError,
  onLoad,
  endActions,
  locked = false,
  lockedText,
  loadRef,
  onDraftChange,
  fit,
  modelName,
  onLoadRecipe,
  loadedRecipe,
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
  // The count beside Advanced settings: the same comparison that decides what Load sends.
  const changes = changedCount(draft, baseline);
  const changesText =
    changes === 0 ? null : changes === 1 ? t("serve.settings.changed.one") : t("serve.settings.changed.other", { count: formatAmount(changes) });
  const simple = settings.settings.filter((s) => s.group === SettingGroupSimple);
  const advanced = settings.settings.filter((s) => s.group !== SettingGroupSimple);
  const engines = useEngines();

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
  };

  const saveProblems = fieldErrors(save.error);
  const errorOf = (key: string): string | undefined =>
    notNumbers.includes(key) ? t("serve.settings.notANumber") : (saveProblems[key] ?? problems[key]);
  const unitOf = (key: string): string => settings.settings.find((setting) => setting.key === key)?.unit ?? "";
  const reading = optionsOf(settings.settings, draft, settings.context_key);
  const readNow = reading.options;
  const unreadable = reading.notNumbers.length > 0;
  // The report goes to the latest callback. The effect runs when the values change, not on every render.
  const reportRef = useRef(onDraftChange);
  useEffect(() => {
    reportRef.current = onDraftChange;
  }, [onDraftChange]);
  const readKey = JSON.stringify(readNow);
  useEffect(() => {
    reportRef.current?.(unreadable ? null : (JSON.parse(readKey) as StartOptions), changed);
  }, [readKey, unreadable, changed]);
  // An unchanged row sends no options, so it shows the values that the daemon gives.
  const planned = plannedValues(settings, changed ? readNow : {});
  // A recipe saves what the box under it lists: the values of the form and the proposal that a load keeps.
  const recipe = recipeOf(settings, draft);
  const readRecipe = (): StartOptions | null => {
    setNotNumbers(recipe.notNumbers);
    return recipe.notNumbers.length === 0 ? recipe.options : null;
  };
  const hasSaved = Object.keys(settings.saved).length > 0;
  const noOptions = hasSaved && Object.keys(readNow).length === 0;
  const failed: unknown = save.isError ? save.error : clear.isError ? clear.error : null;

  // The problems of the fields, for the count on the button of Advanced settings.
  const fieldProblems = settings.settings.filter((s) => errorOf(s.key) !== undefined).length;
  const advancedProblems = advanced.filter((s) => errorOf(s.key) !== undefined).length;
  // A model whose engine does not work cannot load now. Load stays on: the daemon decides.
  const engine = engines.data?.engines.find((candidate) => candidate.id === settings.engine);
  const engineBroken = engines.data !== undefined && (engine === undefined || engine.state !== EngineStateWorking);
  const renderField = (setting: Setting) => (
    <SettingField
      key={setting.key}
      setting={setting}
      label={plainLabel(t, settings, setting)}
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
      <p className={styles.summary}>
        {loadSummary(t, settings, changed, readNow)}
      </p>
      {settings.saved_problems.length > 0 ? (
        <Notice kind="caution" title={t("serve.settings.savedProblems")}>
          <ul className={styles.problems}>
            {settings.saved_problems.map((problem) => (
              <li key={problem.key}>{t("serve.settings.problem", { key: problem.key, message: problem.message })}</li>
            ))}
          </ul>
        </Notice>
      ) : null}
      {engineBroken ? (
        <Notice
          kind="caution"
          title={t("serve.summary.engineMissing", { engine: settings.engine_name })}
          actions={<Link href="/models/engines">{t("action.openEngines")}</Link>}
        />
      ) : null}
      {noOptions ? <Notice kind="info" title={t("serve.settings.noOptions")} /> : null}
      {locked ? <p className={styles.quiet}>{lockedText ?? t("serve.oneAtATime")}</p> : null}
      {loadNotice}
      {fit}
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
        {endActions ? <div className={styles.endActions}>{endActions}</div> : null}
      </div>
      <Disclosure label={t("serve.settings.advanced")} problems={fieldProblems} aside={changesText}>
        <ProposalNotice settings={settings} describeError={describeError} onUse={takeProposal} />
        {simple.length > 0 ? (
          <fieldset className={styles.group}>
            <legend className={styles.legend}>{t("serve.settings.simple")}</legend>
            {simple.map(renderField)}
          </fieldset>
        ) : null}
        {advanced.length > 0 ? (
          <Disclosure label={t("serve.settings.advancedCount", { count: formatAmount(advanced.length) })} problems={advancedProblems}>
            <fieldset className={styles.group}>
              <legend className="visually-hidden">{t("serve.settings.advanced")}</legend>
              {advanced.map(renderField)}
            </fieldset>
          </Disclosure>
        ) : null}
        <section className={styles.plan} aria-labelledby={planId}>
          <h3 id={planId} className={styles.planTitle}>
            {t("serve.settings.plan.title")}
          </h3>
          {planned.length === 0 ? (
            <p className={styles.quiet}>{t("serve.launch.defaults")}</p>
          ) : (
            <LeaderList
              items={planned.map((entry) => {
                const setting = settings.settings.find((candidate) => candidate.key === entry.key);
                return {
                  label:
                    setting === undefined ? (
                      entry.key
                    ) : (
                      <>
                        {plainLabel(t, settings, setting)} <span className={styles.code}>{entry.key}</span>
                      </>
                    ),
                  value: sourcedText(t, entry.value, unitOf(entry.key), entry.source),
                };
              })}
              unknownText={t("reading.none")}
            />
          )}
        </section>
        {outcome === "saved" ? (
          <Notice kind="success" live title={t("serve.settings.savedRow")} />
        ) : null}
        {outcome === "cleared" ? <Notice kind="success" live title={t("serve.settings.cleared")} /> : null}
        {failed !== null ? (
          <Notice kind="failure" live title={t("serve.settings.saveFailed")}>
            {describeError(failed)}
          </Notice>
        ) : null}
        <div className={styles.rowActions} data-row-actions="true">
          <Button variant="quiet" busy={save.isPending} disabled={clear.isPending || busy} onClick={onSave}>
            {t("serve.settings.save")}
          </Button>
          {hasSaved ? (
            <Button variant="quiet" busy={clear.isPending} disabled={save.isPending || busy} onClick={onClear}>
              {t("serve.settings.clear")}
            </Button>
          ) : null}
        </div>
        <Recipes
          settings={settings}
          modelName={modelName}
          holds={recipe.planned}
          readOptions={readRecipe}
          onEdit={(entry) => {
            if (save.isError) {
              save.reset();
            }
            setNotNumbers([]);
            setOutcome(null);
            setDraft(initialDraft(settings.settings, entry.options, settings.context_key));
          }}
          onLoad={onLoadRecipe}
          loaded={loadedRecipe}
          busy={busy || save.isPending || clear.isPending}
          locked={locked}
          describeError={describeError}
        />
      </Disclosure>
    </form>
  );
}

interface BareLoadProps {
  readonly busy: boolean;
  readonly locked: boolean;
  readonly lockedText?: string | undefined;
  readonly endActions: ReactNode;
  readonly onLoad: () => void;
  readonly handoff: { current: boolean };
  readonly fit?: ReactNode;
}

// The Load of a row whose settings are not read yet. When it leaves with the
// focus, the form marks the handoff, so the focus moves to the Load of the form.
function BareLoad({ busy, locked, lockedText, endActions, onLoad, handoff, fit }: BareLoadProps) {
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
      {locked ? <p className={styles.quiet}>{lockedText ?? t("serve.oneAtATime")}</p> : null}
      {fit}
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
  settings,
  readError,
  busy,
  problems,
  loadMessage,
  loadTitle,
  describeError,
  onLoad,
  endActions,
  locked = false,
  lockedText,
  onDraftChange,
  fit,
  modelName,
  onLoadRecipe,
  loadedRecipe,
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
  const bare = (
    <BareLoad
      busy={busy}
      locked={locked}
      lockedText={lockedText}
      endActions={endActions}
      onLoad={() => onLoad({}, false)}
      handoff={handoff}
      fit={fit}
    />
  );
  if (readError !== null) {
    return (
      <>
        <Notice kind="failure" title={t("serve.settings.failed")}>
          {readError}
        </Notice>
        {loadNotice}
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
        {loadNotice}
        {bare}
      </>
    );
  }
  return (
    <SettingsForm
      settings={settings}
      busy={busy}
      problems={problems}
      loadNotice={loadNotice}
      describeError={describeError}
      onLoad={onLoad}
      endActions={endActions}
      locked={locked}
      lockedText={lockedText}
      loadRef={loadRef}
      onDraftChange={onDraftChange}
      fit={fit}
      modelName={modelName ?? settings.model}
      onLoadRecipe={onLoadRecipe}
      loadedRecipe={loadedRecipe ?? null}
    />
  );
}
