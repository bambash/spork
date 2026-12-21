// The browser check of a JSON launch setting. It mirrors the plain bounds of
// the wire: the size, the depth, the number of keys, the allowed keys and
// their types, and the denied keys. The daemon checks every value again when
// it is saved and when a start is planned, and the daemon is the authority.
//
// The patterns of the wire are never run here. The daemon writes them for
// another regular-expression engine, so a pattern that this engine reads
// differently would refuse a good value or accept a bad one.

import type { Setting, SettingJSONBounds, SettingJSONField } from "../../api/types.gen";
import type { StringKey, StringVars } from "../../strings";
import { numberText } from "./settings";

/** The first problem of a text, as the string key of its message and the values that the message names. */
export interface JSONProblem {
  readonly key: StringKey;
  readonly vars?: StringVars;
}

// The bounds of a setting that comes without any. Every bound is absent, so nothing is checked
// but the form of the text.
const NO_BOUNDS: SettingJSONBounds = {
  max_bytes: 0,
  max_depth: 0,
  max_keys: 0,
  open: true,
  key_pattern: "",
  denied: [],
  scalars: false,
  value_pattern: "",
  value_no_double_dot: false,
  fields: [],
};

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** Returns the size of a text in UTF-8 bytes. A lone surrogate counts as the replacement character that an encoder writes. */
function utf8Size(text: string): number {
  let size = 0;
  for (const char of text) {
    const code = char.codePointAt(0) ?? 0;
    if (code < 0x80) {
      size += 1;
    } else if (code < 0x800) {
      size += 2;
    } else if (code < 0x10000) {
      size += 3;
    } else {
      size += 4;
    }
  }
  return size;
}

/** Returns how many objects the value nests, the top object included. Arrays add no level. */
function depthOf(value: unknown): number {
  if (Array.isArray(value)) {
    return value.reduce<number>((deepest, item) => Math.max(deepest, depthOf(item)), 0);
  }
  if (isObject(value)) {
    return 1 + Object.values(value).reduce<number>((deepest, item) => Math.max(deepest, depthOf(item)), 0);
  }
  return 0;
}

function tooManyKeys(object: Record<string, unknown>, bounds: SettingJSONBounds): JSONProblem | null {
  if (bounds.max_keys > 0 && Object.keys(object).length > bounds.max_keys) {
    return { key: "serve.settings.json.tooManyKeys", vars: { count: bounds.max_keys } };
  }
  return null;
}

// A list that holds an object or a null, at any depth of lists. It returns true for such a list.
function listHoldsObjectOrNull(list: readonly unknown[]): boolean {
  return list.some((item) => item === null || isObject(item) || (Array.isArray(item) && listHoldsObjectOrNull(item)));
}

// The key of the first entry, in any object of the tree, whose value is null or
// is a list that holds an object or a null. It returns null when none is.
function keyOfNullOrObjectInList(root: Record<string, unknown>): string | null {
  const pending: Record<string, unknown>[] = [root];
  for (let object = pending.pop(); object !== undefined; object = pending.pop()) {
    for (const [key, inner] of Object.entries(object)) {
      if (inner === null || (Array.isArray(inner) && listHoldsObjectOrNull(inner))) {
        return key;
      }
      if (isObject(inner)) {
        pending.push(inner);
      }
    }
  }
  return null;
}

function keyRefused(key: string): JSONProblem {
  return { key: "serve.settings.json.keyRefused", vars: { key } };
}

// A value of an open object: every object of the tree takes the keys that it does not deny.
function checkOpen(value: Record<string, unknown>, bounds: SettingJSONBounds): JSONProblem | null {
  const denied = new Set(bounds.denied);
  const pending: unknown[] = [value];
  while (pending.length > 0) {
    const current = pending.pop();
    if (Array.isArray(current)) {
      for (const item of current) {
        pending.push(item);
      }
    } else if (isObject(current)) {
      const count = tooManyKeys(current, bounds);
      if (count !== null) {
        return count;
      }
      for (const [key, inner] of Object.entries(current)) {
        if (denied.has(key)) {
          return keyRefused(key);
        }
        pending.push(inner);
      }
    }
  }
  return null;
}

function inRange(field: SettingJSONField, number: number): boolean {
  return (field.min === null || number >= field.min) && (field.max === null || number <= field.max);
}

// A value of one field of a closed object. An unknown type is left to the daemon.
function checkField(field: SettingJSONField, value: unknown): JSONProblem | null {
  const invalid: JSONProblem = { key: "serve.settings.json.fieldInvalid", vars: { key: field.key } };
  const tooLong: JSONProblem = {
    key: "serve.settings.json.fieldTooLong",
    vars: { key: field.key, length: field.max_len },
  };
  switch (field.type) {
    case "bool":
      return typeof value === "boolean" ? null : invalid;
    case "int":
    case "float":
      if (typeof value !== "number" || !Number.isFinite(value)) {
        return invalid;
      }
      if (field.type === "int" && !Number.isInteger(value)) {
        return invalid;
      }
      return inRange(field, value) ? null : invalid;
    case "string":
    case "path":
      if (typeof value !== "string") {
        return invalid;
      }
      return field.max_len > 0 && utf8Size(value) > field.max_len ? tooLong : null;
    case "choice":
      if (typeof value !== "string") {
        return invalid;
      }
      return field.choices.length === 0 || field.choices.includes(value) ? null : invalid;
    case "int_list": {
      if (!Array.isArray(value)) {
        return invalid;
      }
      if (field.max_len > 0 && value.length > field.max_len) {
        return tooLong;
      }
      for (const item of value) {
        if (typeof item !== "number" || !Number.isInteger(item) || !inRange(field, item)) {
          return invalid;
        }
      }
      return null;
    }
    default:
      return null;
  }
}

// A value of a closed object: only the keys of the fields, each with its type.
// An absent list of fields leaves the keys unchecked.
function checkClosed(value: Record<string, unknown>, bounds: SettingJSONBounds): JSONProblem | null {
  const count = tooManyKeys(value, bounds);
  if (count !== null) {
    return count;
  }
  if (bounds.fields.length === 0) {
    return null;
  }
  const fields = new Map(bounds.fields.map((field) => [field.key, field]));
  for (const [key, inner] of Object.entries(value)) {
    const field = fields.get(key);
    if (field === undefined) {
      return keyRefused(key);
    }
    const problem = checkField(field, inner);
    if (problem !== null) {
      return problem;
    }
  }
  return null;
}

/**
 * Returns the first problem of the text of a JSON setting, or null when the
 * text passes the plain bounds. The text is checked as typed.
 */
export function checkJSONSetting(setting: Setting, text: string): JSONProblem | null {
  const bounds = setting.json ?? NO_BOUNDS;
  if (bounds.max_bytes > 0 && utf8Size(text) > bounds.max_bytes) {
    return { key: "serve.settings.json.tooLarge", vars: { size: `${numberText(bounds.max_bytes)} bytes` } };
  }
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return { key: "serve.settings.json.notJSON" };
  }
  if (!isObject(value)) {
    return { key: "serve.settings.json.notJSON" };
  }
  if (bounds.max_depth > 0 && depthOf(value) > bounds.max_depth) {
    return { key: "serve.settings.json.tooDeep", vars: { depth: bounds.max_depth } };
  }
  // The daemon refuses a null at any depth, and an object in a list. Neither has a field type.
  const invalidKey = keyOfNullOrObjectInList(value);
  if (invalidKey !== null) {
    return { key: "serve.settings.json.fieldInvalid", vars: { key: invalidKey } };
  }
  return bounds.open ? checkOpen(value, bounds) : checkClosed(value, bounds);
}

/** Returns the message key of the hint of a JSON setting: the allowed keys, or the count of keys of an open object. */
export function jsonHint(setting: Setting): StringKey {
  return (setting.json ?? NO_BOUNDS).open ? "serve.settings.json.hintOpen" : "serve.settings.json.hintKeys";
}

/** Returns the values that the hint of a JSON setting names. */
export function jsonHintVars(setting: Setting): StringVars {
  const bounds = setting.json ?? NO_BOUNDS;
  if (bounds.open) {
    return { count: bounds.max_keys };
  }
  return { keys: bounds.fields.map((field) => field.key).join(", ") };
}
