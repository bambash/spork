// The launch settings of the Serve page: the fields of the panel, the
// settings that a load sends and where each comes from, and the refusals of
// the daemon by field.

import { ApiError } from "../../api/errors";
import {
  SettingBool,
  SettingFloat,
  SettingInt,
  SettingSourceDefaultContext,
  SettingSourceRequest,
  SettingSourceSaved,
  type ModelSettingsResponse,
  type Setting,
} from "../../api/types.gen";
import type { Translate } from "../../strings";
import { formatAmount } from "../../ui/format";

/** One value of a launch setting, as the start route takes it. */
export type SettingValue = string | number | boolean;

/** The launch settings of a start, by option name. */
export type StartOptions = Record<string, SettingValue>;

/** The value of one field of the panel: the text of a box, or the state of a switch. */
export type DraftValue = string | boolean;

/** The fields of the panel, by option name. */
export type Draft = Record<string, DraftValue>;

const numberFormat = new Intl.NumberFormat("en-US", { maximumFractionDigits: 6 });

/** Returns a number with a comma between thousands and all its decimals, up to six. */
export function numberText(value: number): string {
  return numberFormat.format(value);
}

function isValue(value: unknown): value is SettingValue {
  return (
    typeof value === "string" || typeof value === "boolean" || (typeof value === "number" && Number.isFinite(value))
  );
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function draftOf(setting: Setting, value: unknown): DraftValue {
  if (setting.type === SettingBool) {
    return value === true;
  }
  return typeof value === "string" || typeof value === "number" ? String(value) : "";
}

/**
 * Returns the first fields of the panel: the saved value of each setting, or
 * its default. The context field starts empty unless a context is saved: an
 * empty field lets the daemon choose the full context of the model.
 */
export function initialDraft(settings: readonly Setting[], saved: StartOptions, contextKey = ""): Draft {
  const draft: Draft = {};
  for (const setting of settings) {
    if (setting.key === contextKey && !(setting.key in saved)) {
      draft[setting.key] = "";
      continue;
    }
    draft[setting.key] = draftOf(setting, setting.key in saved ? saved[setting.key] : setting.default);
  }
  return draft;
}

/** The settings that the fields give, and the fields whose text is no number. */
export interface ReadDraft {
  readonly options: StartOptions;
  readonly notNumbers: readonly string[];
}

/**
 * Reads the fields into the settings of a start. A field that is empty is
 * left out: the engine then uses its default. A field that equals the
 * default of its setting is left out too, except the field of the key
 * `keep`: the context length, which the daemon would otherwise set to the
 * full context of the model.
 */
export function optionsOf(settings: readonly Setting[], draft: Draft, keep = ""): ReadDraft {
  const options: StartOptions = {};
  const notNumbers: string[] = [];
  for (const setting of settings) {
    const field = draft[setting.key];
    if (setting.type === SettingBool) {
      const on = field === true;
      if (on !== (setting.default === true)) {
        options[setting.key] = on;
      }
      continue;
    }
    const text = typeof field === "string" ? field.trim() : "";
    if (text === "") {
      continue;
    }
    let value: SettingValue = text;
    if (setting.type === SettingInt || setting.type === SettingFloat) {
      const number = Number(text);
      if (!Number.isFinite(number)) {
        notNumbers.push(setting.key);
        continue;
      }
      value = number;
    }
    if (value !== setting.default || setting.key === keep) {
      options[setting.key] = value;
    }
  }
  return { options, notNumbers };
}

/** Returns the message of each setting that the daemon refused, by option name. */
export function fieldErrors(error: unknown): Record<string, string> {
  const out: Record<string, string> = {};
  if (!(error instanceof ApiError)) {
    return out;
  }
  const problems = error.detail["problems"];
  if (!Array.isArray(problems)) {
    return out;
  }
  for (const problem of problems as unknown[]) {
    if (!isRecord(problem)) {
      continue;
    }
    const { key, message } = problem;
    if (typeof key === "string" && key !== "" && typeof message === "string" && !(key in out)) {
      out[key] = message;
    }
  }
  return out;
}

function withUnit(t: Translate, value: number, unit: string): string {
  return unit === "" ? numberText(value) : t("amount.unit", { amount: numberText(value), unit });
}

/** Returns a value of a setting for people. */
export function valueText(t: Translate, value: unknown, unit = ""): string {
  if (typeof value === "boolean") {
    return t(value ? "serve.settings.on" : "serve.settings.off");
  }
  if (typeof value === "number") {
    return withUnit(t, value, unit);
  }
  return String(value);
}

function rangeText(t: Translate, setting: Setting): string | null {
  if (setting.type !== SettingInt && setting.type !== SettingFloat) {
    return null;
  }
  const { min, max, unit } = setting;
  if (min !== null && max !== null) {
    return t("serve.settings.range", { min: withUnit(t, min, unit), max: withUnit(t, max, unit) });
  }
  if (min !== null) {
    return t("serve.settings.atLeast", { min: withUnit(t, min, unit) });
  }
  if (max !== null) {
    return t("serve.settings.atMost", { max: withUnit(t, max, unit) });
  }
  return null;
}

/** Returns the hint of a field: what the setting does, its range, its default, and for the context size the context length of the model. */
export function hintOf(t: Translate, settings: ModelSettingsResponse, setting: Setting): string {
  const parts: string[] = [];
  if (setting.help !== "") {
    parts.push(setting.help);
  }
  const range = rangeText(t, setting);
  if (range !== null) {
    parts.push(range);
  }
  if (setting.default !== null) {
    parts.push(t("serve.settings.default", { value: valueText(t, setting.default, setting.unit) }));
  } else if (setting.type === SettingBool) {
    parts.push(t("serve.settings.default", { value: t("serve.settings.off") }));
  } else {
    parts.push(t("serve.settings.defaultNone"));
  }
  if (setting.key === settings.context_key && settings.context_length > 0) {
    parts.push(
      t("serve.settings.modelContext", {
        context: t("serve.context.tokens", { amount: formatAmount(settings.context_length) }),
      }),
    );
  }
  if (setting.key === settings.context_key) {
    parts.push(emptyText(t, settings, setting));
  }
  return parts.join(" ");
}

/**
 * Returns what an empty field of the setting leads to: the full context of
 * the model, or the default of the engine. It returns null when the engine
 * decides. A saved context makes the full context of the model not apply.
 */
function emptyValueOf(settings: ModelSettingsResponse, setting: Setting): { value: SettingValue; full: boolean } | null {
  const full = settings.effective.find(
    (entry) => entry.key === setting.key && entry.source === SettingSourceDefaultContext,
  );
  if (full !== undefined && !(setting.key in settings.saved) && isValue(full.value)) {
    return { value: full.value, full: true };
  }
  if (setting.default !== null) {
    return { value: setting.default, full: false };
  }
  return null;
}

function emptyText(t: Translate, settings: ModelSettingsResponse, setting: Setting): string {
  const empty = emptyValueOf(settings, setting);
  if (empty === null) {
    return t("serve.settings.emptyEngine");
  }
  return t(empty.full ? "serve.settings.emptyFull" : "serve.settings.emptyDefault", {
    value: valueText(t, empty.value, setting.unit),
  });
}

/** Returns the text that an empty context field shows as its placeholder, or undefined for any other setting. */
export function placeholderOf(t: Translate, settings: ModelSettingsResponse, setting: Setting): string | undefined {
  if (setting.key !== settings.context_key) {
    return undefined;
  }
  const empty = emptyValueOf(settings, setting);
  return empty === null ? undefined : valueText(t, empty.value, setting.unit);
}

/** The source of a value that the panel sends and that differs from the saved value. */
export const SOURCE_FORM = "form";

/** One value that a load sends, with where it comes from: a SettingSource constant or SOURCE_FORM. */
export interface PlannedValue {
  readonly key: string;
  readonly value: SettingValue;
  readonly source: string;
}

/** Returns the saved launch settings of a model as a start takes them. */
export function savedOptions(settings: ModelSettingsResponse): StartOptions {
  const out: StartOptions = {};
  for (const [key, value] of Object.entries(settings.saved)) {
    if (isValue(value)) {
      out[key] = value;
    }
  }
  return out;
}

/**
 * Returns the values that a load from the panel sends, each with where it
 * comes from. It follows the rule of the daemon: a load with no values gets
 * what the settings route calls effective; a load with values sends those,
 * and the daemon adds the full context of the model when they hold no
 * context length and the effective settings show that it would.
 */
export function plannedValues(settings: ModelSettingsResponse, options: StartOptions): PlannedValue[] {
  if (Object.keys(options).length === 0) {
    const out: PlannedValue[] = [];
    for (const entry of settings.effective) {
      if (isValue(entry.value)) {
        out.push({ key: entry.key, value: entry.value, source: entry.source });
      }
    }
    return out;
  }
  const saved = savedOptions(settings);
  const out: PlannedValue[] = [];
  for (const setting of settings.settings) {
    const value = options[setting.key];
    if (value === undefined) {
      continue;
    }
    out.push({ key: setting.key, value, source: saved[setting.key] === value ? SettingSourceSaved : SOURCE_FORM });
  }
  const key = settings.context_key;
  if (key !== "" && !(key in options)) {
    const full = settings.effective.find((entry) => entry.key === key && entry.source === SettingSourceDefaultContext);
    if (full !== undefined && isValue(full.value)) {
      out.push({ key, value: full.value, source: SettingSourceDefaultContext });
    }
  }
  return out;
}

/** Returns where a value of a load comes from, for people, or null for a source that the workbench does not know. */
export function sourceLabel(t: Translate, source: string): string | null {
  switch (source) {
    case SettingSourceRequest:
      return t("serve.launch.source.request");
    case SettingSourceSaved:
      return t("serve.launch.source.saved");
    case SettingSourceDefaultContext:
      return t("serve.launch.source.defaultContext");
    case SOURCE_FORM:
      return t("serve.settings.source.form");
    default:
      return null;
  }
}

/** Returns a value of a setting with where it comes from, for people. */
export function sourcedText(t: Translate, value: unknown, unit: string, source: string | undefined): string {
  const text = valueText(t, value, unit);
  const label = source === undefined ? null : sourceLabel(t, source);
  return label === null ? text : t("serve.launch.from", { value: text, source: label });
}
