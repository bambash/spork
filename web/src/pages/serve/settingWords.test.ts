import { describe, expect, test } from "vitest";

import { SettingGroupAdvanced, SettingGroupSimple, type Setting } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { PLAIN_LABELS, plainLabel } from "./settingWords";

const plain: Translate = (key, vars) => translate(key, true, vars);

function setting(key: string, label: string, group: string = SettingGroupSimple): Pick<Setting, "key" | "label" | "group"> {
  return { key, label, group } as Pick<Setting, "key" | "label" | "group">;
}

// The simple settings of the engines that the workbench serves, by the names
// of their schemas (internal/engine). Invented values are not used here.
const simpleKeysByEngine: Readonly<Record<string, readonly string[]>> = {
  basalt: ["max-context", "kv", "max-running", "vision", "reasoning-effort", "drafter"],
  "llama.cpp": [
    "ctx-size",
    "parallel",
    "n-gpu-layers",
    "flash-attn",
    "jinja",
    "reasoning",
    "temp",
    "top-p",
    "top-k",
    "min-p",
    "cpu-moe",
    "spork-moe-cache-reserve-mib",
  ],
  vllm: [
    "max-model-len",
    "max-num-seqs",
    "kv-cache-memory-bytes",
    "kv-cache-dtype",
    "enable-prefix-caching",
    "language-model-only",
    "enable-auto-tool-choice",
    "tool-call-parser",
    "reasoning-parser",
  ],
};

describe("plainLabel", () => {
  test.each([
    ["max-context", "basalt"],
    ["ctx-size", "llama.cpp"],
    ["max-model-len", "vllm"],
  ])("the context setting is Context length whatever its key (%s, %s)", (key) => {
    const label = plainLabel(plain, { context_key: key }, setting(key, "Context"));
    expect(label).toBe("Context length");
  });

  test("the context setting is found by context_key, not by its name", () => {
    const label = plainLabel(plain, { context_key: "some-key" }, setting("some-key", "Window"));
    expect(label).toBe("Context length");
  });

  test.each(Object.entries(simpleKeysByEngine))("each simple setting of %s has a plain label", (_engine, keys) => {
    for (const key of keys) {
      const label = plainLabel(plain, { context_key: "" }, setting(key, "daemon label"));
      expect(label, key).not.toBe("daemon label");
      expect(label, key).not.toBe("");
      expect(PLAIN_LABELS[key], key).toBeDefined();
    }
  });

  test("an unknown key keeps the label of the daemon", () => {
    expect(plainLabel(plain, { context_key: "" }, setting("made-up-key", "Made up"))).toBe("Made up");
  });

  test("an advanced setting keeps the label of the daemon", () => {
    expect(plainLabel(plain, { context_key: "" }, setting("temp", "Temperature (raw)", SettingGroupAdvanced))).toBe(
      "Temperature (raw)",
    );
  });
});
