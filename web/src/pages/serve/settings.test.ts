import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import {
  ProposalProposed,
  ProposalRuleResidentBudget30,
  ProposalRuleResidentBudget46,
  ReplacesDefault,
  ReplacesSaved,
  SettingSourceDefaultContext,
  SettingSourceProposal,
  SettingSourceSaved,
  type ModelSettingsResponse,
  type Setting,
} from "../../api/types.gen";
import { translate } from "../../strings";
import { fakeModelSettings } from "../../test/fakeDaemon";
import {
  fieldErrors,
  hintOf,
  initialDraft,
  loadSummary,
  optionsOf,
  placeholderOf,
  recipeOf,
  plannedValues,
  proposalHint,
  sameDraft,
  savedOptions,
  sourcedText,
  withProposal,
  type Draft,
} from "./settings";

const t = (key: Parameters<typeof translate>[0], vars?: Parameters<typeof translate>[2]) => translate(key, false, vars);

const settings = fakeModelSettings.settings;
const byKey = (key: string) => {
  const found = settings.find((s) => s.key === key);
  if (!found) {
    throw new Error(`no setting ${key}`);
  }
  return found;
};

describe("launch settings", () => {
  test("fills the fields with the saved values and the defaults", () => {
    expect(initialDraft(settings, { context: 4096 }, "context")).toEqual({
      context: "4096",
      "load-time": "2",
      "warm-start": false,
      fail: "none",
      "chat-template": "",
    });
  });

  test("leaves the context field empty unless a context is saved", () => {
    expect(initialDraft(settings, {}, "context").context).toBe("");
    expect(initialDraft(settings, { context: 4096 }, "context").context).toBe("4096");
    expect(initialDraft(settings, {}).context).toBe("8192");
  });

  test("sends only the values that differ from the defaults", () => {
    const draft: Draft = {
      context: "4096",
      "load-time": "2",
      "warm-start": true,
      fail: "none",
      "chat-template": "",
    };
    expect(optionsOf(settings, draft)).toEqual({
      options: { context: 4096, "warm-start": true },
      notNumbers: [],
    });
  });

  test("reports a field whose text is no number", () => {
    const draft = initialDraft(settings, {});
    draft.context = "lots";
    const read = optionsOf(settings, draft);
    expect(read.notNumbers).toEqual(["context"]);
    expect(read.options).not.toHaveProperty("context");
  });

  test("sends the context length even when it equals the default", () => {
    const loadTime = byKey("load-time");
    const draft: Draft = { "load-time": "2" };
    expect(optionsOf([loadTime], draft).options).toEqual({});
    expect(optionsOf([loadTime], draft, "load-time").options).toEqual({ "load-time": 2 });
  });

  test("reads the saved settings of a model", () => {
    expect(savedOptions({ ...fakeModelSettings, saved: { context: 4096, fail: "crash" } })).toEqual({
      context: 4096,
      fail: "crash",
    });
  });

  const withSaved = {
    ...fakeModelSettings,
    saved: { "load-time": 1 },
    effective: [
      { key: "load-time", value: 1, source: SettingSourceSaved },
      { key: "context", value: 8192, source: SettingSourceDefaultContext },
    ],
  };

  test("plans a load from the form with the source of each value", () => {
    expect(plannedValues(withSaved, { "load-time": 1, fail: "crash" })).toEqual([
      { key: "load-time", value: 1, source: SettingSourceSaved },
      { key: "fail", value: "crash", source: "form" },
      { key: "context", value: 8192, source: SettingSourceDefaultContext },
    ]);
  });

  test("plans a load with no values as the daemon does", () => {
    expect(plannedValues(withSaved, {})).toEqual([
      { key: "load-time", value: 1, source: SettingSourceSaved },
      { key: "context", value: 8192, source: SettingSourceDefaultContext },
    ]);
  });

  test("a load that sets the context gets no full context", () => {
    expect(plannedValues(withSaved, { context: 4096 })).toEqual([{ key: "context", value: 4096, source: "form" }]);
  });

  test("says where a value comes from", () => {
    expect(sourcedText(t, 4096, "tokens", SettingSourceSaved)).toBe(
      t("serve.launch.from", {
        value: t("amount.unit", { amount: "4,096", unit: "tokens" }),
        source: t("serve.launch.source.saved"),
      }),
    );
    expect(sourcedText(t, 4096, "", "unknown-source")).toBe("4,096");
    expect(sourcedText(t, 4096, "", undefined)).toBe("4,096");
  });

  test("maps the refusal of the daemon to fields", () => {
    const message = 'option "context" must be at least 256 tokens';
    const refusal = new ApiError(400, "option_value_invalid", "The engine cannot start.", {
      key: "context",
      problems: [{ code: "option_value_invalid", key: "context", message }],
    });
    expect(fieldErrors(refusal)).toEqual({ context: message });
    expect(fieldErrors(new Error("plain"))).toEqual({});
  });

  test("shows the context length of the model beside the context setting", () => {
    const context = hintOf(t, fakeModelSettings, byKey("context"));
    expect(context).toContain("The model states a context of 262,144 tokens.");
    const tokens = (amount: string) => t("amount.unit", { amount, unit: "tokens" });
    expect(context).toContain(t("serve.settings.emptyFull", { value: tokens("262,144") }));
    expect(placeholderOf(t, fakeModelSettings, byKey("context"))).toBe(tokens("262,144"));
    expect(placeholderOf(t, fakeModelSettings, byKey("load-time"))).toBeUndefined();
    const noFull = { ...fakeModelSettings, context_default: 0, effective: [] };
    expect(hintOf(t, noFull, byKey("context"))).toContain(t("serve.settings.emptyDefault", { value: tokens("8,192") }));
    expect(placeholderOf(t, noFull, byKey("context"))).toBe(tokens("8,192"));
    const engineDecides = { ...byKey("context"), default: null };
    expect(hintOf(t, noFull, engineDecides)).toContain("Empty: the engine decides.");
    expect(placeholderOf(t, noFull, engineDecides)).toBeUndefined();
    expect(context).toContain(
      t("serve.settings.range", {
        min: t("amount.unit", { amount: "256", unit: "tokens" }),
        max: t("amount.unit", { amount: "1,048,576", unit: "tokens" }),
      }),
    );

    const loadTime = hintOf(t, fakeModelSettings, byKey("load-time"));
    expect(loadTime).toContain(t("serve.settings.default", { value: t("amount.unit", { amount: "2", unit: "s" }) }));
  });

  test("says the full context of the model for an empty context field with a saved context", () => {
    const saved = {
      ...fakeModelSettings,
      saved: { context: 4096 },
      effective: [{ key: "context", value: 4096, source: SettingSourceSaved }],
    };
    const tokens = (amount: string) => t("amount.unit", { amount, unit: "tokens" });
    expect(hintOf(t, saved, byKey("context"))).toContain(t("serve.settings.emptyFull", { value: tokens("262,144") }));
    expect(hintOf(t, saved, byKey("context"))).not.toContain(t("serve.settings.emptyDefault", { value: tokens("8,192") }));
    expect(placeholderOf(t, saved, byKey("context"))).toBe(tokens("262,144"));
  });

  test("says the default of the engine when the engine does not grow its context", () => {
    const fixed = { ...fakeModelSettings, context_default: 0 };
    expect(hintOf(t, fixed, byKey("context"))).toContain(
      t("serve.settings.emptyDefault", { value: t("amount.unit", { amount: "8,192", unit: "tokens" }) }),
    );
    expect(placeholderOf(t, fixed, byKey("context"))).toBe(t("amount.unit", { amount: "8,192", unit: "tokens" }));
  });

  test("says the engine decides when neither a context default nor an engine default exists", () => {
    const decides = { ...fakeModelSettings, context_default: 0 };
    const engineDecides = { ...byKey("context"), default: null };
    expect(hintOf(t, decides, engineDecides)).toContain("Empty: the engine decides.");
    expect(placeholderOf(t, decides, engineDecides)).toBeUndefined();
  });
});

// The demo model with a proposed load time, in place of the default of the engine. Invented values.
const proposed: ModelSettingsResponse = {
  ...fakeModelSettings,
  proposal: {
    status: ProposalProposed,
    reason: "",
    ignored: false,
    applies: true,
    values: [
      {
        key: "load-time", value: 0.5, rule: ProposalRuleResidentBudget30, note: "FN-46", verified: true,
        reason: "A sample reason.", replaces: 2, replaces_source: ReplacesDefault,
      },
    ],
  },
};

describe("proposed launch settings", () => {
  test("a field says its proposed value, what it replaces, why, and its field note", () => {
    const hint = hintOf(t, proposed, byKey("load-time"));
    expect(hint).toContain("Proposed for this machine: 0.5\u00a0s, in place of the engine default, 2\u00a0s.");
    expect(hint).toContain("Measured on the reference machine with 96 GB given to the GPU:");
    expect(hint).toContain("Field note FN-46.");
  });

  test("the rule of the 80 GB split says what it was measured with", () => {
    const [value] = proposed.proposal.values;
    const settings = {
      ...proposed,
      proposal: { ...proposed.proposal, values: value ? [{ ...value, rule: ProposalRuleResidentBudget46 }] : [] },
    };
    expect(proposalHint(t, settings, byKey("load-time"))).toContain(
      "Measured on the reference machine with 80 GB given to the GPU: a model larger than the GPU share",
    );
  });

  test("names the saved value that a proposal replaces", () => {
    const [value] = proposed.proposal.values;
    const settings = {
      ...proposed,
      proposal: { ...proposed.proposal, values: value ? [{ ...value, replaces: 1, replaces_source: ReplacesSaved }] : [] },
    };
    expect(proposalHint(t, settings, byKey("load-time"))).toContain("in place of the saved value, 1\u00a0s.");
  });

  test("an unknown rule gets a general reason, and a rule not measured on hardware says so", () => {
    const [value] = proposed.proposal.values;
    const settings = {
      ...proposed,
      proposal: { ...proposed.proposal, values: value ? [{ ...value, rule: "future-rule", verified: false }] : [] },
    };
    const hint = proposalHint(t, settings, byKey("load-time"));
    expect(hint).toContain("A rule of Spork proposes this value.");
    expect(hint).toContain("Field note FN-46, not measured on hardware yet.");
  });

  test("a field without a proposed value, or an ignored proposal, adds nothing", () => {
    expect(proposalHint(t, proposed, byKey("context"))).toBeNull();
    const ignored = { ...proposed, proposal: { ...proposed.proposal, ignored: true } };
    expect(proposalHint(t, ignored, byKey("load-time"))).toBeNull();
  });

  test("puts the proposed values into the fields and keeps the others", () => {
    const draft = initialDraft(settings, {}, "context");
    const next = withProposal(proposed, draft);
    expect(next["load-time"]).toBe("0.5");
    expect(next["context"]).toBe("");
    expect(draft["load-time"]).toBe("2");
    const ignored = { ...proposed, proposal: { ...proposed.proposal, ignored: true } };
    expect(withProposal(ignored, draft)).toEqual(draft);
  });

  test("says where a proposed value of a load comes from", () => {
    expect(sourcedText(t, 0.5, "s", SettingSourceProposal)).toBe("0.5\u00a0s, proposed for this machine");
  });
});

describe("sameDraft", () => {
  test("sameDraft compares every field", () => {
    const base: Draft = { context: "", warm: true };
    expect(sameDraft(base, { context: "", warm: true })).toBe(true);
    expect(sameDraft(base, { context: "4096", warm: true })).toBe(false);
    expect(sameDraft(base, { context: "" })).toBe(false);
    expect(sameDraft({ context: "" }, base)).toBe(false);
    expect(sameDraft({ fail: false }, { fail: "" })).toBe(false);
  });
});

describe("JSON launch settings", () => {
  const kernel: Setting = {
    key: "kernel-config", label: "Kernel config", help: "Kernel choices.", type: "json", group: "advanced", unit: "",
    min: null, max: null, choices: [], default: null,
    json: {
      max_bytes: 1024, max_depth: 1, max_keys: 8, open: false, key_pattern: "", denied: [], scalars: false,
      value_pattern: "", value_no_double_dot: false, fields: [],
    },
  };

  test("optionsOf keeps a JSON text as typed and leaves out an empty one", () => {
    const text = '  {"moe_backend": "triton"}\n';
    expect(optionsOf([kernel], { "kernel-config": text }).options).toEqual({ "kernel-config": text });
    expect(optionsOf([kernel], { "kernel-config": "" }).options).toEqual({});
    expect(optionsOf([kernel], { "kernel-config": " \n\t " }).options).toEqual({});
  });

  test("sameDraft compares a JSON text by its exact text", () => {
    expect(sameDraft({ "kernel-config": '{"a":1}' }, { "kernel-config": '{"a":1}' })).toBe(true);
    expect(sameDraft({ "kernel-config": '{"a":1}' }, { "kernel-config": '{ "a": 1 }' })).toBe(false);
  });
});

describe("loadSummary", () => {
  const plain = (key: Parameters<typeof translate>[0], vars?: Parameters<typeof translate>[2]) => translate(key, true, vars);
  const withSaved: ModelSettingsResponse = { ...fakeModelSettings, saved: { context: 4096 } };
  const withProposal: ModelSettingsResponse = {
    ...fakeModelSettings,
    proposal: {
      status: ProposalProposed, reason: "", ignored: false, applies: true,
      values: [
        { key: "load-time", value: 0.5, rule: ProposalRuleResidentBudget30, note: "FN-46", verified: true,
          reason: "A sample reason.", replaces: 2, replaces_source: ReplacesDefault },
      ],
    },
  };

  test("names the engine defaults first when nothing is changed, saved or proposed", () => {
    expect(loadSummary(plain, fakeModelSettings, false, {})).toMatch(
      /^Spork loads this model with the default settings of Fake engine\. Context length: 262,144/,
    );
  });

  test("names the saved settings, then a proposal, then changed values, in that order", () => {
    expect(loadSummary(plain, withSaved, false, {})).toMatch(/^Spork loads this model with the settings that you saved for it\./);
    expect(loadSummary(plain, withProposal, false, {})).toMatch(/^Spork loads this model with the settings it proposes/);
    expect(loadSummary(plain, withSaved, true, { context: 2048 })).toMatch(/^Spork loads this model with the values that you changed/);
    expect(loadSummary(plain, withProposal, true, { context: 2048 })).toMatch(/^Spork loads this model with the values that you changed/);
    expect(loadSummary(plain, { ...withProposal, saved: { context: 4096 } }, false, {})).toMatch(/saved for it\./);
  });

  test("gives the context length of the plan, with the value that the plan holds", () => {
    expect(loadSummary(plain, fakeModelSettings, true, { context: 4096 })).toMatch(/Context length: 4,096/);
  });

  test("gives no context length when the plan holds none", () => {
    const none: ModelSettingsResponse = { ...fakeModelSettings, effective: [], context_key: "" };
    expect(loadSummary(plain, none, false, {})).toBe("Spork loads this model with the default settings of Fake engine.");
  });
});

describe("recipeOf", () => {
  // The demo model with a proposed load time of 0.5. The daemon proposes only for a model with no saved
  // settings, so the proposal and the full-context row are set the way the daemon sends them.
  const proposedEffective = [
    { key: "context", value: 262_144, source: SettingSourceDefaultContext },
    { key: "load-time", value: 0.5, source: SettingSourceProposal },
  ];
  const proposed: ModelSettingsResponse = {
    ...fakeModelSettings,
    effective: proposedEffective,
    proposal: {
      status: ProposalProposed, reason: "", ignored: false, applies: true,
      values: [
        { key: "load-time", value: 0.5, rule: ProposalRuleResidentBudget30, note: "FN-46", verified: true,
          reason: "A sample reason.", replaces: 2, replaces_source: ReplacesDefault },
      ],
    },
  };

  test("an unchanged form with saved settings keeps the saved value, and no proposal replaces it", () => {
    const saved: ModelSettingsResponse = {
      ...proposed,
      saved: { "load-time": 1.5 },
      effective: [{ key: "load-time", value: 1.5, source: SettingSourceSaved }],
    };
    const draft = initialDraft(saved.settings, savedOptions(saved), saved.context_key);
    const recipe = recipeOf(saved, draft);
    expect(recipe.options).toEqual({ "load-time": 1.5 });
    expect(recipe.planned).toEqual([{ key: "load-time", value: 1.5, source: SettingSourceSaved }]);
  });

  test("an unchanged form with no saved settings takes the proposal, without the full-context row", () => {
    const draft = initialDraft(proposed.settings, {}, proposed.context_key);
    const recipe = recipeOf(proposed, draft);
    expect(recipe.options).toEqual({ "load-time": 0.5 });
    expect(recipe.planned).toEqual([{ key: "load-time", value: 0.5, source: SettingSourceProposal }]);
  });

  test("a changed form sends its values and no proposal, as a load of the form does", () => {
    const draft = { ...initialDraft(proposed.settings, {}, proposed.context_key), context: "4096" };
    expect(recipeOf(proposed, draft).options).toEqual({ context: 4096 });
  });

  test("a form that takes the proposed settings saves the proposed value as a value of the form", () => {
    const draft = { ...initialDraft(proposed.settings, {}, proposed.context_key), "load-time": "0.5" };
    const recipe = recipeOf(proposed, draft);
    expect(recipe.options).toEqual({ "load-time": 0.5 });
    expect(recipe.planned).toEqual([{ key: "load-time", value: 0.5, source: "form" }]);
  });

  test("keeps the value that the person typed over the proposed value", () => {
    const draft = { ...initialDraft(proposed.settings, {}, proposed.context_key), "load-time": "1.5" };
    expect(recipeOf(proposed, draft).options).toEqual({ "load-time": 1.5 });
  });

  test("names the fields that hold text which is no number, and saves nothing for them", () => {
    const draft = { ...initialDraft(proposed.settings, {}, proposed.context_key), context: "many" };
    const recipe = recipeOf(proposed, draft);
    expect(recipe.notNumbers).toEqual(["context"]);
    expect(recipe.options).toEqual({});
  });
});
