import { describe, expect, test } from "vitest";

import type { Instance, Model } from "../../api/types.gen";
import { ModelKindDraft } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { fakeInstance, fakeModel } from "../../test/fakeDaemon";
import { activeInstanceOf, factParts, matchesModel, orderModels } from "./list";

// Invented models. Each one shares the fields of the demo model.
function modelOf(overrides: Partial<Model>): Model {
  return { ...fakeModel, ...overrides };
}

const tern = modelOf({ id: "tern-9b", name: "Tern 9B", engine: "basalt", format: "gguf", demo: false });
const heron = modelOf({ id: "heron-4b", name: "Heron 4B", engine: "llamacpp", format: "safetensors", demo: false });
const plover = modelOf({ id: "plover-12b", name: "Plover 12B", engine: "vllm", format: "safetensors", demo: false });

describe("list helpers", () => {
  test("orderModels puts the model with an active instance first and keeps the daemon order", () => {
    const instances: Instance[] = [fakeInstance({ id: "i-1", model: "plover-12b", state: "ready" })];
    expect(orderModels([tern, heron, plover], instances).map((m) => m.id)).toEqual([
      "plover-12b",
      "tern-9b",
      "heron-4b",
    ]);
    expect(orderModels([tern, heron], []).map((m) => m.id)).toEqual(["tern-9b", "heron-4b"]);
  });

  test("orderModels puts the drafts last, also a draft with an active instance", () => {
    const draft = modelOf({ id: "kestrel-draft", name: "Kestrel Draft 0.5B", kind: ModelKindDraft, demo: false });
    const instances: Instance[] = [fakeInstance({ id: "i-1", model: "kestrel-draft", state: "ready" })];
    expect(orderModels([draft, tern, heron], instances).map((m) => m.id)).toEqual(["tern-9b", "heron-4b", "kestrel-draft"]);
  });

  test("orderModels ignores a stopped or failed instance", () => {
    const instances: Instance[] = [
      fakeInstance({ id: "i-1", model: "heron-4b", state: "stopped" }),
      fakeInstance({ id: "i-2", model: "plover-12b", state: "failed" }),
    ];
    expect(orderModels([tern, heron, plover], instances).map((m) => m.id)).toEqual([
      "tern-9b",
      "heron-4b",
      "plover-12b",
    ]);
    expect(activeInstanceOf(instances, "heron-4b")).toBeNull();
  });

  test.each([
    ["tern", true],
    ["BASALT", true],
    ["gguf", true],
    ["  ", true],
    ["zzz", false],
  ])("matchesModel matches the name, the engine and the format in any case: %j", (text, matches) => {
    expect(matchesModel(tern, text)).toBe(matches);
  });

  test("factParts leaves out an unknown size and a context of 0", () => {
    const t: Translate = (key, vars) => translate(key, false, vars);
    expect(factParts(t, tern)).toEqual(["basalt", "GGUF", "700\u00a0MB", "8,192 tokens"]);
    // A size the daemon does not know reaches the list as null.
    const bare = modelOf({ size_bytes: null as unknown as number, context_length: 0 });
    expect(factParts(t, bare)).toEqual(["fake", "GGUF"]);
  });
});
