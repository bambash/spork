import { describe, expect, test } from "vitest";

import type { ConversationSettings } from "../../api/types.gen";
import { NO_SETTINGS, draftOf, readDraft, sameSettings, type SettingsDraft } from "./chatSettings";

const empty: SettingsDraft = { instructions: "", temperature: "", maxTokens: "" };
const inForce: ConversationSettings = { instructions: "Old.", temperature: 1.5, max_tokens: 40, thinking_off: false };

describe("readDraft", () => {
  test.each<[string, Partial<SettingsDraft>, ConversationSettings, Partial<Record<keyof SettingsDraft, true>>]>([
    ["empty fields send no value", {}, { instructions: "", temperature: null, max_tokens: null, thinking_off: false }, {}],
    ["spaces are no value", { instructions: "  \n ", temperature: " ", maxTokens: "\t" }, { instructions: "", temperature: null, max_tokens: null, thinking_off: false }, {}],
    ["a temperature of 0 is a value", { temperature: "0" }, { instructions: "", temperature: 0, max_tokens: null, thinking_off: false }, {}],
    ["a comma counts as a point", { temperature: "0,7" }, { instructions: "", temperature: 0.7, max_tokens: null, thinking_off: false }, {}],
    ["the top of the range is a value", { temperature: "2" }, { instructions: "", temperature: 2, max_tokens: null, thinking_off: false }, {}],
    ["one over the top is refused", { temperature: "2.1" }, { instructions: "", temperature: 1.5, max_tokens: null, thinking_off: false }, { temperature: true }],
    ["letters are refused", { temperature: "abc" }, { instructions: "", temperature: 1.5, max_tokens: null, thinking_off: false }, { temperature: true }],
    ["a sign is refused", { temperature: "-1" }, { instructions: "", temperature: 1.5, max_tokens: null, thinking_off: false }, { temperature: true }],
    ["a decimal longest reply is refused", { maxTokens: "1.5" }, { instructions: "", temperature: null, max_tokens: 40, thinking_off: false }, { maxTokens: true }],
    ["a longest reply of 0 is refused", { maxTokens: "0" }, { instructions: "", temperature: null, max_tokens: 40, thinking_off: false }, { maxTokens: true }],
    ["the longest reply of 1 is a value", { maxTokens: "1" }, { instructions: "", temperature: null, max_tokens: 1, thinking_off: false }, {}],
    ["one over the longest reply is refused", { maxTokens: "4194305" }, { instructions: "", temperature: null, max_tokens: 40, thinking_off: false }, { maxTokens: true }],
    ["the longest reply of the limit is a value", { maxTokens: "4194304" }, { instructions: "", temperature: null, max_tokens: 4194304, thinking_off: false }, {}],
    ["instructions are trimmed", { instructions: "  Two sentences.  " }, { instructions: "Two sentences.", temperature: null, max_tokens: null, thinking_off: false }, {}],
  ])("%s", (_name, change, settings, problems) => {
    const result = readDraft({ ...empty, ...change }, inForce);
    // A refused field keeps its value in force, so the case names the value it keeps.
    const expected = { ...settings };
    if (problems.temperature) {
      expected.temperature = inForce.temperature;
    }
    if (problems.maxTokens) {
      expected.max_tokens = inForce.max_tokens;
    }
    expect(result.settings).toEqual(expected);
    expect(result.problems).toEqual(problems);
  });

  test("long instructions are refused, and keep the instructions in force", () => {
    const long = "é".repeat(20001);
    const result = readDraft({ ...empty, instructions: long }, inForce);
    expect(result.problems).toEqual({ instructions: true });
    expect(result.settings.instructions).toBe("Old.");
  });

  test("the instructions of the limit are a value", () => {
    const result = readDraft({ ...empty, instructions: "é".repeat(20000) }, inForce);
    expect(result.problems).toEqual({});
    expect(Array.from(result.settings.instructions)).toHaveLength(20000);
  });

  test("a bad field keeps its value in force while the others apply", () => {
    const result = readDraft({ instructions: "Short.", temperature: "9", maxTokens: "12" }, inForce);
    expect(result.settings).toEqual({ instructions: "Short.", temperature: 1.5, max_tokens: 12, thinking_off: false });
    expect(result.problems).toEqual({ temperature: true });
  });

  test("the panel keeps the thinking switch in force, so a save does not clear it", () => {
    const off: ConversationSettings = { ...inForce, thinking_off: true };
    const result = readDraft({ instructions: "Short.", temperature: "0.5", maxTokens: "" }, off);
    expect(result.settings.thinking_off).toBe(true);
  });
});

describe("draftOf", () => {
  test("the text of each field round-trips through readDraft", () => {
    const settings: ConversationSettings = { instructions: "Be brief.", temperature: 0.7, max_tokens: 64, thinking_off: false };
    expect(draftOf(settings)).toEqual({ instructions: "Be brief.", temperature: "0.7", maxTokens: "64" });
    expect(readDraft(draftOf(settings), NO_SETTINGS).settings).toEqual(settings);
  });

  test("a very small temperature is plain decimal text that reads back", () => {
    expect(draftOf({ ...NO_SETTINGS, temperature: 0.0000001 }).temperature).toBe("0.0000001");
    expect(draftOf({ ...NO_SETTINGS, temperature: 0.00000015 }).temperature).toBe("0.00000015");
    const small = readDraft(draftOf({ ...NO_SETTINGS, temperature: 0.0000001 }), NO_SETTINGS);
    expect(small.problems).toEqual({});
    expect(small.settings.temperature).toBe(0.0000001);
    const zero = readDraft(draftOf({ ...NO_SETTINGS, temperature: 0 }), NO_SETTINGS);
    expect(zero.problems).toEqual({});
    expect(zero.settings.temperature).toBe(0);
  });

  test("no value is an empty field", () => {
    expect(draftOf(NO_SETTINGS)).toEqual(empty);
    expect(readDraft(draftOf(NO_SETTINGS), NO_SETTINGS).settings).toEqual(NO_SETTINGS);
  });
});

describe("sameSettings", () => {
  test("compares every value, and a zero is not no value", () => {
    expect(sameSettings(NO_SETTINGS, { instructions: "", temperature: null, max_tokens: null, thinking_off: false })).toBe(true);
    expect(sameSettings({ ...NO_SETTINGS, temperature: 0 }, NO_SETTINGS)).toBe(false);
    expect(sameSettings({ ...NO_SETTINGS, max_tokens: 3 }, { ...NO_SETTINGS, max_tokens: 3 })).toBe(true);
    expect(sameSettings({ ...NO_SETTINGS, thinking_off: true }, NO_SETTINGS)).toBe(false);
    expect(sameSettings({ ...NO_SETTINGS, thinking_off: true }, { ...NO_SETTINGS, thinking_off: true })).toBe(true);
  });
});
