// The settings of a conversation as the page reads them: the text of each
// field, and the values that the daemon keeps and the requests send. A field
// that does not read as a value keeps the value that is in force.

import {
  ConversationInstructionsMax,
  ConversationTemperatureMax,
  MaxOutputMost,
  type ConversationSettings,
} from "../../api/types.gen";

/** The settings of a conversation that has none. Every field leaves the choice to the model. */
export const NO_SETTINGS: ConversationSettings = { instructions: "", temperature: null, max_tokens: null, thinking_off: false };

/** The text of the three fields of the settings panel. An empty text means no value. */
export interface SettingsDraft {
  readonly instructions: string;
  readonly temperature: string;
  readonly maxTokens: string;
}

/** The fields that do not read as a value. Each one is set to true. */
export type SettingsProblems = Readonly<Partial<Record<keyof SettingsDraft, true>>>;

// A decimal with a point or a comma. A sign is not part of it: the range check is for the limit.
const DECIMAL = /^(\d+([.,]\d*)?|[.,]\d+)$/;
const WHOLE = /^\d+$/;

// A number as plain decimal text. String() writes a very small number with an exponent, such as 1e-7,
// and the pattern of the field refuses that text.
function plainNumber(value: number): string {
  const text = String(value);
  const match = /^(\d)(?:\.(\d+))?e-(\d+)$/.exec(text);
  if (match === null) {
    return text;
  }
  const [, lead = "0", digits = "", exponent = "0"] = match;
  return `0.${"0".repeat(Number(exponent) - 1)}${lead}${digits}`;
}

/** The text of each field of the settings. */
export function draftOf(settings: ConversationSettings): SettingsDraft {
  return {
    instructions: settings.instructions,
    temperature: settings.temperature === null ? "" : plainNumber(settings.temperature),
    maxTokens: settings.max_tokens === null ? "" : String(settings.max_tokens),
  };
}

/**
 * The settings that a draft holds, and the fields that do not read as a value.
 * A field with a problem keeps its value of inForce. An empty field has no
 * value, so the request leaves it out.
 */
export function readDraft(
  draft: SettingsDraft,
  inForce: ConversationSettings,
): { readonly settings: ConversationSettings; readonly problems: SettingsProblems } {
  const problems: Partial<Record<keyof SettingsDraft, true>> = {};

  const instructions = draft.instructions.trim();
  let keptInstructions = instructions;
  if (Array.from(instructions).length > ConversationInstructionsMax) {
    problems.instructions = true;
    keptInstructions = inForce.instructions;
  }

  let temperature: number | null = null;
  const text = draft.temperature.trim();
  if (text !== "") {
    const value = DECIMAL.test(text) ? Number(text.replace(",", ".")) : Number.NaN;
    if (value >= 0 && value <= ConversationTemperatureMax) {
      temperature = value;
    } else {
      problems.temperature = true;
      temperature = inForce.temperature;
    }
  }

  let maxTokens: number | null = null;
  const tokens = draft.maxTokens.trim();
  if (tokens !== "") {
    const value = WHOLE.test(tokens) ? Number(tokens) : Number.NaN;
    if (value >= 1 && value <= MaxOutputMost) {
      maxTokens = value;
    } else {
      problems.maxTokens = true;
      maxTokens = inForce.max_tokens;
    }
  }

  return {
    // The panel does not edit thinking_off. It passes the stored value on, so a save
    // from the panel keeps it.
    settings: { instructions: keptInstructions, temperature, max_tokens: maxTokens, thinking_off: inForce.thinking_off },
    problems,
  };
}

/** Reports whether two settings hold the same values. */
export function sameSettings(a: ConversationSettings, b: ConversationSettings): boolean {
  return (
    a.instructions === b.instructions &&
    a.temperature === b.temperature &&
    a.max_tokens === b.max_tokens &&
    a.thinking_off === b.thinking_off
  );
}
