// The launch settings of the Serve page: the fields of the panel, the
// settings that a load sends, the refusals of the daemon by field, and the
// values of the last load of each model in the browser.

import { ApiError } from "../../api/errors";
import {
  SettingBool,
  SettingFloat,
  SettingInt,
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

/** The key in the local storage of the workbench's origin that holds the last launch settings of each model. */
export const LAST_SETTINGS_KEY = "spork.launchSettings";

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

/** Returns the local storage of the page, or null when the browser refuses it. */
export function browserStorage(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

function readAll(storage: Storage): Record<string, unknown> {
  const all: unknown = JSON.parse(storage.getItem(LAST_SETTINGS_KEY) ?? "{}");
  return isRecord(all) ? all : {};
}

/** Returns the launch settings of the last load of a model. A stored text that cannot be read gives none. */
export function readLastSettings(storage: Storage | null, model: string): StartOptions {
  if (storage === null) {
    return {};
  }
  try {
    const entry = readAll(storage)[model];
    const out: StartOptions = {};
    if (isRecord(entry)) {
      for (const [key, value] of Object.entries(entry)) {
        if (isValue(value)) {
          out[key] = value;
        }
      }
    }
    return out;
  } catch {
    return {};
  }
}

/** Keeps the launch settings of a load of a model, beside those of the other models. */
export function writeLastSettings(storage: Storage | null, model: string, options: StartOptions): void {
  if (storage === null) {
    return;
  }
  try {
    storage.setItem(LAST_SETTINGS_KEY, JSON.stringify({ ...readAll(storage), [model]: options }));
  } catch {
    // A full or closed storage keeps nothing: the next panel shows the defaults.
  }
}

function draftOf(setting: Setting, value: unknown): DraftValue {
  if (setting.type === SettingBool) {
    return value === true;
  }
  return typeof value === "string" || typeof value === "number" ? String(value) : "";
}

/** Returns the first fields of the panel: the last value of each setting, or its default. */
export function initialDraft(settings: readonly Setting[], last: StartOptions): Draft {
  const draft: Draft = {};
  for (const setting of settings) {
    draft[setting.key] = draftOf(setting, setting.key in last ? last[setting.key] : setting.default);
  }
  return draft;
}

/** The settings that the fields give, and the fields whose text is no number. */
export interface ReadDraft {
  readonly options: StartOptions;
  readonly notNumbers: readonly string[];
}

/**
 * Reads the fields into the settings of a start. A field that is empty, or
 * that equals the default of its setting, is left out: the engine then uses
 * its default.
 */
export function optionsOf(settings: readonly Setting[], draft: Draft): ReadDraft {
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
    if (value !== setting.default) {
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
  return parts.join(" ");
}
