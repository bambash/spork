import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import {
  ContextSourceInstance,
  ContextSourceNone,
  ContextSourceSaved,
  FactSourceDefault,
  FactSourceNone,
  FactSourceOwner,
  type ModelFacts,
} from "../../api/types.gen";
import { translate } from "../../strings";
import { fakeModelFacts } from "../../test/fakeDaemon";
import {
  contextText,
  detectedKey,
  factField,
  factsDraft,
  factsRequest,
  levelKey,
  maxOutputHint,
  maxOutputPlaceholder,
  replyText,
  toggleLevel,
  type FactsDraft,
} from "./facts";

const t = (key: Parameters<typeof translate>[0], vars?: Parameters<typeof translate>[2]) => translate(key, true, vars);

const empty: FactsDraft = { alias: "", maxOutput: "", vision: "detected", reasoning: "detected", levels: [] };

describe("facts", () => {
  test("factsDraft starts from what the owner set", () => {
    expect(factsDraft(fakeModelFacts)).toEqual(empty);
    const owned: ModelFacts = {
      ...fakeModelFacts,
      owner: { max_output_tokens: 4096, vision: false, reasoning: true, reasoning_levels: ["low"] },
    };
    expect(factsDraft(owned)).toEqual({ alias: "", maxOutput: "4096", vision: "no", reasoning: "yes", levels: ["low"] });
  });

  test("factsDraft starts with the short name that was read", () => {
    const named: ModelFacts = { ...fakeModelFacts, owner: { ...fakeModelFacts.owner, alias: "coder" } };
    expect(factsDraft(named).alias).toBe("coder");
  });

  test("factsRequest sends the short name trimmed, and leaves the key out when it is empty", () => {
    expect(factsRequest({ ...empty, alias: "  coder " })).toEqual({
      alias: "coder",
      max_output_tokens: null,
      vision: null,
      reasoning: null,
      reasoning_levels: [],
    });
    expect(factsRequest({ ...empty, alias: "   " })).not.toHaveProperty("alias");
    expect(factsRequest({ ...empty, alias: "" })).not.toHaveProperty("alias");
  });

  test("factsRequest sends null for what is left to Spork", () => {
    expect(factsRequest(empty)).toEqual({ max_output_tokens: null, vision: null, reasoning: null, reasoning_levels: [] });
  });

  test("factsRequest reads the longest reply as a whole number", () => {
    expect(factsRequest({ ...empty, maxOutput: " 1,024 " })?.max_output_tokens).toBe(1024);
    expect(factsRequest({ ...empty, maxOutput: "12.5" })).toBeNull();
    expect(factsRequest({ ...empty, maxOutput: "many" })).toBeNull();
    expect(factsRequest({ ...empty, maxOutput: "-3" })).toBeNull();
  });

  test("factsRequest refuses a number too long to send exactly", () => {
    expect(factsRequest({ ...empty, maxOutput: "12345678901234567890" })).toBeNull();
    expect(factsRequest({ ...empty, maxOutput: String(Number.MAX_SAFE_INTEGER) })?.max_output_tokens).toBe(
      Number.MAX_SAFE_INTEGER,
    );
  });

  test("an unknown source of the context gets the neutral sentence", () => {
    expect(contextText(t, { ...fakeModelFacts, context_source: "elsewhere" })).toBe(
      "262,144 tokens. Spork does not say where this comes from.",
    );
    expect(contextText(t, { ...fakeModelFacts, context_source: ContextSourceNone, context_length: 4096 })).toBe(
      "4,096 tokens. Spork does not say where this comes from.",
    );
  });

  test("replyText says the limit that the list states and where it comes from", () => {
    expect(replyText(t, { ...fakeModelFacts, max_output_tokens: 2048, max_output_source: FactSourceDefault })).toBe(
      "2,048 tokens, from the default",
    );
    expect(
      replyText(t, {
        ...fakeModelFacts,
        max_output_tokens: 1000,
        max_output_source: FactSourceOwner,
        owner: { ...fakeModelFacts.owner, max_output_tokens: 1000 },
      }),
    ).toBe("1,000 tokens, from the owner's value");
    expect(replyText(t, { ...fakeModelFacts, max_output_tokens: 0, max_output_source: FactSourceNone })).toBe("Not stated.");
  });

  test("factsRequest sends the levels of a model that reasons only, in their order", () => {
    const levels = ["high", "low"];
    expect(factsRequest({ ...empty, reasoning: "yes", levels })?.reasoning_levels).toEqual(["low", "high"]);
    expect(factsRequest({ ...empty, reasoning: "no", levels })).toEqual({
      max_output_tokens: null,
      vision: null,
      reasoning: false,
      reasoning_levels: [],
    });
    expect(factsRequest({ ...empty, reasoning: "detected", levels })?.reasoning_levels).toEqual([]);
  });

  test("toggleLevel keeps the order of the levels", () => {
    expect(toggleLevel(["high"], "low", true)).toEqual(["low", "high"]);
    expect(toggleLevel(["low", "high"], "low", false)).toEqual(["high"]);
  });

  test("factField names the field of a refusal", () => {
    expect(factField(new ApiError(400, "fact_invalid", "m", { field: "max_output_tokens" }))).toBe("max_output_tokens");
    expect(factField(new ApiError(500, "internal_error", "m", {}))).toBeNull();
    expect(factField(new Error("no"))).toBeNull();
  });

  test("contextText says where the context comes from", () => {
    expect(contextText(t, fakeModelFacts)).toBe("262,144 tokens, from the model file");
    expect(contextText(t, { ...fakeModelFacts, context_length: 8192, context_source: ContextSourceInstance })).toBe(
      "8,192 tokens, from the loaded model",
    );
    expect(contextText(t, { ...fakeModelFacts, context_length: 16384, context_source: ContextSourceSaved })).toBe(
      "16,384 tokens, from the saved context setting",
    );
    expect(contextText(t, { ...fakeModelFacts, context_length: 0, context_source: ContextSourceNone })).toBe(
      "Not stated: Spork does not know the context of this model.",
    );
  });

  test("the longest reply shows the default, or says that none is stated", () => {
    expect(maxOutputPlaceholder(fakeModelFacts)).toBe("32,768");
    expect(maxOutputHint(t, fakeModelFacts)).toBe("Empty: 32,768 tokens, a quarter of the context, up to Spork's limit.");
    const unknown = { ...fakeModelFacts, max_output_default: 0 };
    expect(maxOutputPlaceholder(unknown)).toBeUndefined();
    expect(maxOutputHint(t, unknown)).toBe("Empty: not stated, because the context is not known.");
  });

  test("detectedKey names what Spork detects", () => {
    expect(detectedKey(true)).toBe("serve.facts.detectedYes");
    expect(detectedKey(false)).toBe("serve.facts.detectedNo");
    expect(detectedKey(null)).toBe("serve.facts.detectedUnknown");
  });

  test("levelKey names the label of each reasoning level", () => {
    expect(t(levelKey("xhigh"))).toBe("xhigh");
    expect(t(levelKey("none"))).toBe("none");
  });
});
