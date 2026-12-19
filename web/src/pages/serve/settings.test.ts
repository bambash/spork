import { afterEach, describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { translate } from "../../strings";
import { fakeModelSettings } from "../../test/fakeDaemon";
import {
  LAST_SETTINGS_KEY,
  fieldErrors,
  hintOf,
  initialDraft,
  optionsOf,
  readLastSettings,
  writeLastSettings,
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

afterEach(() => window.localStorage.clear());

describe("launch settings", () => {
  test("fills the fields with the last values and the defaults", () => {
    expect(initialDraft(settings, { context: 4096 })).toEqual({
      context: "4096",
      "load-time": "2",
      "warm-start": false,
      fail: "none",
      "chat-template": "",
    });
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

  test("keeps the last settings of each model", () => {
    const storage = window.localStorage;
    writeLastSettings(storage, "demo-chat", { context: 4096 });
    writeLastSettings(storage, "demo-other", { fail: "load" });
    expect(readLastSettings(storage, "demo-chat")).toEqual({ context: 4096 });
    expect(readLastSettings(storage, "demo-other")).toEqual({ fail: "load" });

    storage.setItem(LAST_SETTINGS_KEY, "not json");
    expect(readLastSettings(storage, "demo-chat")).toEqual({});

    storage.setItem(LAST_SETTINGS_KEY, JSON.stringify({ "demo-chat": [1, 2] }));
    expect(readLastSettings(storage, "demo-chat")).toEqual({});

    expect(readLastSettings(null, "demo-chat")).toEqual({});
    writeLastSettings(null, "demo-chat", { context: 1 });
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
    expect(context).toContain("The model states a context of 8,192 tokens.");
    expect(context).toContain(
      t("serve.settings.range", {
        min: t("amount.unit", { amount: "256", unit: "tokens" }),
        max: t("amount.unit", { amount: "1,048,576", unit: "tokens" }),
      }),
    );

    const loadTime = hintOf(t, fakeModelSettings, byKey("load-time"));
    expect(loadTime).toContain(t("serve.settings.default", { value: t("amount.unit", { amount: "2", unit: "s" }) }));
  });
});
