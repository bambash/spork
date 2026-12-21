import { describe, expect, test } from "vitest";

import type { Setting, SettingJSONBounds, SettingJSONField } from "../../api/types.gen";
import { translate } from "../../strings";
import { checkJSONSetting, jsonHint, jsonHintVars } from "./jsonSetting";

const t = (key: Parameters<typeof translate>[0], vars?: Parameters<typeof translate>[2]) =>
  translate(key, false, vars);

const CLOSED_FIELDS: SettingJSONField[] = [
  { key: "mode", type: "choice", min: null, max: null, choices: ["fast", "safe"], max_len: 0, pattern: "" },
  { key: "steps", type: "int", min: 1, max: 16, choices: [], max_len: 0, pattern: "" },
  { key: "label", type: "string", min: null, max: null, choices: [], max_len: 8, pattern: "^(a|b)$" },
  { key: "sizes", type: "int_list", min: 1, max: 8192, choices: [], max_len: 3, pattern: "" },
  { key: "on", type: "bool", min: null, max: null, choices: [], max_len: 0, pattern: "" },
];

function bounds(overrides: Partial<SettingJSONBounds> = {}): SettingJSONBounds {
  return {
    max_bytes: 1024,
    max_depth: 1,
    max_keys: 8,
    open: false,
    key_pattern: "",
    denied: [],
    scalars: false,
    value_pattern: "",
    value_no_double_dot: false,
    fields: CLOSED_FIELDS,
    ...overrides,
  };
}

function jsonSetting(overrides: Partial<SettingJSONBounds> = {}): Setting {
  return {
    key: "speculative-config", label: "Speculative config", help: "Draft tokens.", type: "json", group: "advanced",
    unit: "", min: null, max: null, choices: [], default: null, json: bounds(overrides),
  };
}

const OPEN = { open: true, fields: [], key_pattern: "^[A-Za-z_][A-Za-z0-9_]{0,63}$", denied: ["auto_map"], max_depth: 3, max_keys: 8 };

describe("checkJSONSetting", () => {
  test("checkJSONSetting refuses text that is not JSON", () => {
    expect(checkJSONSetting(jsonSetting(), "{mode: fast}")).toEqual({ key: "serve.settings.json.notJSON" });
    expect(checkJSONSetting(jsonSetting(), "")).toEqual({ key: "serve.settings.json.notJSON" });
  });

  test("checkJSONSetting refuses a list", () => {
    expect(checkJSONSetting(jsonSetting(), "[1, 2]")).toEqual({ key: "serve.settings.json.notJSON" });
    expect(checkJSONSetting(jsonSetting(), '"text"')).toEqual({ key: "serve.settings.json.notJSON" });
    expect(checkJSONSetting(jsonSetting(), "12")).toEqual({ key: "serve.settings.json.notJSON" });
    expect(checkJSONSetting(jsonSetting(), "null")).toEqual({ key: "serve.settings.json.notJSON" });
  });

  test("checkJSONSetting refuses a value over max_bytes", () => {
    const setting = jsonSetting({ max_bytes: 16, fields: [] });
    const text = `{"label":"${"é".repeat(8)}"}`;
    expect(checkJSONSetting(setting, text)).toEqual({ key: "serve.settings.json.tooLarge", vars: { size: "16 bytes" } });
    expect(checkJSONSetting(setting, '{"a":1}')).toBeNull();
  });

  test("checkJSONSetting refuses a value deeper than max_depth", () => {
    const setting = jsonSetting({ open: true, fields: [], max_depth: 2, max_keys: 8, denied: [] });
    expect(checkJSONSetting(setting, '{"a":{"b":{}}}')).toEqual({ key: "serve.settings.json.tooDeep", vars: { depth: 2 } });
    expect(checkJSONSetting(setting, '{"a":{"b":1}}')).toBeNull();
  });

  test("checkJSONSetting refuses an unknown key of a closed object", () => {
    expect(checkJSONSetting(jsonSetting(), '{"mode":"fast","quantization":"fp8"}')).toEqual({
      key: "serve.settings.json.keyRefused",
      vars: { key: "quantization" },
    });
    expect(checkJSONSetting(jsonSetting(), '{"mode":"fast","steps":4,"label":"a","sizes":[1],"on":true}')).toBeNull();
  });

  test("checkJSONSetting refuses a field of the wrong type, range or choice", () => {
    expect(checkJSONSetting(jsonSetting(), '{"steps":17}')).toEqual({
      key: "serve.settings.json.fieldInvalid",
      vars: { key: "steps" },
    });
    expect(checkJSONSetting(jsonSetting(), '{"steps":2.5}')).toEqual({
      key: "serve.settings.json.fieldInvalid",
      vars: { key: "steps" },
    });
    expect(checkJSONSetting(jsonSetting(), '{"mode":"slow"}')).toEqual({
      key: "serve.settings.json.fieldInvalid",
      vars: { key: "mode" },
    });
    expect(checkJSONSetting(jsonSetting(), '{"on":"yes"}')).toEqual({
      key: "serve.settings.json.fieldInvalid",
      vars: { key: "on" },
    });
  });

  test("checkJSONSetting refuses a text over the length of its field", () => {
    expect(checkJSONSetting(jsonSetting(), '{"label":"ninechars"}')).toEqual({
      key: "serve.settings.json.fieldTooLong",
      vars: { key: "label", length: 8 },
    });
    expect(checkJSONSetting(jsonSetting(), '{"sizes":[1,2,3,4]}')).toEqual({
      key: "serve.settings.json.fieldTooLong",
      vars: { key: "sizes", length: 3 },
    });
  });

  test("checkJSONSetting refuses more keys than max_keys in one object", () => {
    const setting = jsonSetting({ max_keys: 2, fields: [] , open: true, denied: []});
    expect(checkJSONSetting(setting, '{"a":1,"b":2,"c":3}')).toEqual({
      key: "serve.settings.json.tooManyKeys",
      vars: { count: 2 },
    });
    expect(checkJSONSetting(setting, '{"a":1,"b":2}')).toBeNull();
  });

  test("checkJSONSetting refuses a null value", () => {
    const setting = jsonSetting(OPEN);
    expect(checkJSONSetting(setting, '{"ok":{"deep":null}}')).toEqual({
      key: "serve.settings.json.fieldInvalid",
      vars: { key: "deep" },
    });
    expect(checkJSONSetting(jsonSetting(), '{"steps":null}')).toEqual({
      key: "serve.settings.json.fieldInvalid",
      vars: { key: "steps" },
    });
  });

  test("checkJSONSetting refuses an object inside a list", () => {
    const setting = jsonSetting(OPEN);
    expect(checkJSONSetting(setting, '{"list":[{"a":1}]}')).toEqual({
      key: "serve.settings.json.fieldInvalid",
      vars: { key: "list" },
    });
    expect(checkJSONSetting(setting, '{"list":[[1,[{}]]]}')).toEqual({
      key: "serve.settings.json.fieldInvalid",
      vars: { key: "list" },
    });
    expect(checkJSONSetting(setting, '{"list":[1,2]}')).toBeNull();
  });

  test("checkJSONSetting accepts any key of an open object", () => {
    const setting = jsonSetting(OPEN);
    expect(checkJSONSetting(setting, '{"any_key":true,"other":{"nested":[1,2]}}')).toBeNull();
    expect(checkJSONSetting(setting, '{"auto_map":{}}')).toEqual({
      key: "serve.settings.json.keyRefused",
      vars: { key: "auto_map" },
    });
    expect(checkJSONSetting(setting, '{"ok":{"auto_map":1}}')).toEqual({
      key: "serve.settings.json.keyRefused",
      vars: { key: "auto_map" },
    });
  });

  test("a bound that is absent or zero is not checked", () => {
    const setting = jsonSetting({ max_bytes: 0, max_depth: 0, max_keys: 0, open: true, fields: [], denied: [] });
    expect(checkJSONSetting(setting, `{"a":${"[".repeat(3)}${"]".repeat(3)}}`)).toBeNull();
    const bare = jsonSetting();
    delete bare.json;
    expect(checkJSONSetting(bare, '{"any":1}')).toBeNull();
  });

  test("a pattern of the wire is never run", () => {
    // A pattern that no JavaScript regular expression reads. The check must neither throw nor refuse.
    const broken = CLOSED_FIELDS.map((field) => ({ ...field, pattern: "(?<=broken" }));
    const setting = jsonSetting({ fields: broken, max_keys: 8 });
    const label = '{"label":"a"}';
    expect(() => checkJSONSetting(setting, label)).not.toThrow();
    expect(checkJSONSetting(setting, label)).toBeNull();
    expect(checkJSONSetting(jsonSetting({ open: true, fields: [], key_pattern: "(?<=x", denied: [] }), '{"k":"v"}')).toBeNull();
  });
});

describe("jsonHint", () => {
  test("names the allowed keys of a closed object", () => {
    const setting = jsonSetting();
    expect(t(jsonHint(setting), jsonHintVars(setting))).toBe(
      "A JSON object. Allowed keys: mode, steps, label, sizes, on.",
    );
  });

  test("gives the count of keys of an open object", () => {
    const setting = jsonSetting(OPEN);
    expect(t(jsonHint(setting), jsonHintVars(setting))).toBe("A JSON object with up to 8 keys.");
  });
});
