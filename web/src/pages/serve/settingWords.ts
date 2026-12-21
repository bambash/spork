// The plain labels of the launch settings. A person reads the plain label;
// the engine's own name of the setting stays visible beside it.

import { SettingGroupSimple, type Setting } from "../../api/types.gen";
import type { StringKey, Translate } from "../../strings";

/** The plain label of each simple setting, by the engine's name of the setting. */
export const PLAIN_LABELS: Readonly<Record<string, StringKey>> = {
  "max-context": "setting.label.context",
  "ctx-size": "setting.label.context",
  "max-model-len": "setting.label.context",
  context: "setting.label.context",
  "max-running": "setting.label.requests",
  parallel: "setting.label.requests",
  "max-num-seqs": "setting.label.requests",
  kv: "setting.label.cacheFormat",
  "kv-cache-dtype": "setting.label.cacheFormat",
  "kv-cache-memory-bytes": "setting.label.cacheMemory",
  vision: "setting.label.imageInput",
  "reasoning-effort": "setting.label.reasoningEffort",
  drafter: "setting.label.draftMethod",
  "n-gpu-layers": "setting.label.gpuLayers",
  "flash-attn": "setting.label.flashAttention",
  jinja: "setting.label.chatTemplate",
  reasoning: "setting.label.reasoning",
  temp: "setting.label.temperature",
  "top-p": "setting.label.topP",
  "top-k": "setting.label.topK",
  "min-p": "setting.label.minP",
  "cpu-moe": "setting.label.cpuExperts",
  "spork-moe-cache-reserve-mib": "setting.label.expertCacheReserve",
  "enable-prefix-caching": "setting.label.prefixCache",
  "language-model-only": "setting.label.textOnly",
  "enable-auto-tool-choice": "setting.label.autoToolCalls",
  "tool-call-parser": "setting.label.toolCallFormat",
  "reasoning-parser": "setting.label.reasoningFormat",
};

/** The part of a model's settings that names the labels: which key sets the context. */
export interface LabelContext {
  readonly context_key: string;
}

/**
 * Returns the label that people read for a setting. The context setting is
 * "Context length" whatever its key, found by context_key. Another simple
 * setting gets its plain label when the table has one. An advanced setting,
 * or a key that the table does not know, keeps the label of the daemon.
 */
export function plainLabel(
  t: Translate,
  settings: LabelContext,
  setting: Pick<Setting, "key" | "label" | "group">,
): string {
  if (settings.context_key !== "" && setting.key === settings.context_key) {
    return t("setting.label.context");
  }
  if (setting.group !== SettingGroupSimple) {
    return setting.label;
  }
  const key = PLAIN_LABELS[setting.key];
  return key === undefined ? setting.label : t(key);
}
