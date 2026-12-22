// What the model list of the gateway tells clients about a model: the
// fields of the form in the settings panel, the request that its Save
// sends, and the words for where the context comes from.

import { ApiError } from "../../api/errors";
import {
  ContextSourceInstance,
  ContextSourceModel,
  ContextSourceSaved,
  FactSourceDefault,
  FactSourceOwner,
  ReasoningLevelHigh,
  ReasoningLevelLow,
  ReasoningLevelMax,
  ReasoningLevelMedium,
  ReasoningLevelMinimal,
  ReasoningLevelNone,
  ReasoningLevelXHigh,
  type ModelFacts,
  type ModelFactsRequest,
} from "../../api/types.gen";
import type { StringKey, Translate } from "../../strings";
import { formatAmount } from "../../ui/format";
import { numberText } from "./settings";

/** A fact that the owner sets, or leaves to what Spork detects. */
export type Choice = "detected" | "yes" | "no";

/** The reasoning levels that the owner can set, in their order. */
export const REASONING_LEVELS: readonly string[] = [
  ReasoningLevelNone,
  ReasoningLevelMinimal,
  ReasoningLevelLow,
  ReasoningLevelMedium,
  ReasoningLevelHigh,
  ReasoningLevelXHigh,
  ReasoningLevelMax,
];

/** The fields of the form. */
export interface FactsDraft {
  /** The short name that clients send. Empty sets none. */
  readonly alias: string;
  /** The text of the longest reply. Empty leaves it to the default. */
  readonly maxOutput: string;
  readonly vision: Choice;
  readonly reasoning: Choice;
  /** The ticked reasoning levels. */
  readonly levels: readonly string[];
}

function choiceOf(value: boolean | null): Choice {
  if (value === null) {
    return "detected";
  }
  return value ? "yes" : "no";
}

function valueOf(choice: Choice): boolean | null {
  return choice === "detected" ? null : choice === "yes";
}

/** Returns the first fields of the form: what the owner set. */
export function factsDraft(facts: ModelFacts): FactsDraft {
  return {
    alias: facts.owner.alias ?? "",
    maxOutput: facts.owner.max_output_tokens === null ? "" : String(facts.owner.max_output_tokens),
    vision: choiceOf(facts.owner.vision),
    reasoning: choiceOf(facts.owner.reasoning),
    levels: facts.owner.reasoning_levels,
  };
}

/**
 * Returns the request that Save sends, or null when the longest reply is not
 * a whole number that the form can send. Commas between thousands are taken.
 * The levels go only with a model that reasons, in their order. The short
 * name goes when the field has one; the API clears a short name that the
 * request leaves out, so the draft holds the short name that was read.
 */
export function factsRequest(draft: FactsDraft): ModelFactsRequest | null {
  const alias = draft.alias.trim();
  const text = draft.maxOutput.trim().replaceAll(",", "");
  let maxOutput: number | null = null;
  if (text !== "") {
    if (!/^\d+$/.test(text)) {
      return null;
    }
    maxOutput = Number(text);
    // A number past 2^53 is not exact in JavaScript, so it is refused here.
    if (!Number.isSafeInteger(maxOutput)) {
      return null;
    }
  }
  const reasoning = valueOf(draft.reasoning);
  return {
    ...(alias === "" ? {} : { alias }),
    max_output_tokens: maxOutput,
    vision: valueOf(draft.vision),
    reasoning,
    reasoning_levels: reasoning === true ? REASONING_LEVELS.filter((level) => draft.levels.includes(level)) : [],
  };
}

/** Returns the levels after a tick or an untick of one box, in their order. */
export function toggleLevel(levels: readonly string[], level: string, on: boolean): string[] {
  return REASONING_LEVELS.filter((entry) => (entry === level ? on : levels.includes(entry)));
}

/** Returns the field that a refusal of the save names, or null. */
export function factField(error: unknown): string | null {
  if (!(error instanceof ApiError)) {
    return null;
  }
  const field = error.detail["field"];
  return typeof field === "string" && field !== "" ? field : null;
}

// The words for the source of the context. A source that is not in this
// list, and none, get the neutral sentence: Spork does not say where it
// comes from.
function sourceKey(source: string): StringKey | null {
  switch (source) {
    case ContextSourceInstance:
      return "serve.facts.source.instance";
    case ContextSourceSaved:
      return "serve.facts.source.saved";
    case ContextSourceModel:
      return "serve.facts.source.model";
    default:
      return null;
  }
}

/** Returns the context that the model list states, with where it comes from, for people. */
export function contextText(t: Translate, facts: ModelFacts): string {
  if (facts.context_length <= 0) {
    return t("serve.facts.contextNone");
  }
  const amount = t("serve.context.tokens", { amount: formatAmount(facts.context_length) });
  const key = sourceKey(facts.context_source);
  if (key === null) {
    return t("serve.facts.contextUnsourced", { context: amount });
  }
  return t("serve.facts.contextValue", { context: amount, source: t(key) });
}

/** Returns the reply limit that the model list states, with where it comes from, for people. */
export function replyText(t: Translate, facts: ModelFacts): string {
  if (facts.max_output_tokens <= 0) {
    return t("serve.facts.replyNone");
  }
  const source: StringKey =
    facts.max_output_source === FactSourceOwner ? "serve.facts.replySource.owner" : "serve.facts.replySource.default";
  return t("serve.facts.replyValue", {
    reply: t("serve.context.tokens", { amount: formatAmount(facts.max_output_tokens) }),
    source: t(source),
  });
}

/**
 * Reports whether the list states the default reply although the owner
 * saved a value: the saved value is not below the context.
 */
export function replyIsDefaultOverOwner(facts: ModelFacts): boolean {
  return facts.max_output_source === FactSourceDefault && facts.owner.max_output_tokens !== null;
}

/** Returns the hint of the longest reply: what the model list states while the field is empty. */
export function maxOutputHint(t: Translate, facts: ModelFacts): string {
  if (facts.max_output_default <= 0) {
    return t("serve.facts.maxOutput.none");
  }
  return t("serve.facts.maxOutput.default", {
    value: t("serve.context.tokens", { amount: formatAmount(facts.max_output_default) }),
  });
}

/** Returns the placeholder of the longest reply: the default, or nothing. */
export function maxOutputPlaceholder(facts: ModelFacts): string | undefined {
  return facts.max_output_default > 0 ? numberText(facts.max_output_default) : undefined;
}

/** Returns the label of the choice "as detected", with what Spork detects. */
export function detectedKey(value: boolean | null): StringKey {
  if (value === null) {
    return "serve.facts.detectedUnknown";
  }
  return value ? "serve.facts.detectedYes" : "serve.facts.detectedNo";
}

// The label of each reasoning level. Each key is written out, so that the
// check of the string table finds the source of each one.
const LEVEL_KEYS: Readonly<Record<string, StringKey>> = {
  none: "serve.facts.level.none",
  minimal: "serve.facts.level.minimal",
  low: "serve.facts.level.low",
  medium: "serve.facts.level.medium",
  high: "serve.facts.level.high",
  xhigh: "serve.facts.level.xhigh",
  max: "serve.facts.level.max",
};

/** Returns the string-table key of the label of a reasoning level. Every level of REASONING_LEVELS has one. */
export function levelKey(level: string): StringKey {
  return LEVEL_KEYS[level] ?? "serve.facts.level.none";
}
