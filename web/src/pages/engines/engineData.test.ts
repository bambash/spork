import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import type { EngineInstallation, Model } from "../../api/types.gen";
import { ModelKindDraft } from "../../api/types.gen";
import {
  canRun,
  healthLabel,
  keptAsDefault,
  isFolderRefusal,
  modelCount,
  purposeKey,
  stateLabel,
  withEngineFolder,
  withoutEngineFolder,
} from "./engineData";

/** A copy with invented values. */
function copy(extra: Partial<EngineInstallation>): EngineInstallation {
  return {
    id: "c-0a0b0c0d0e0f1011", folder: "/engines/basalt", program: "/engines/basalt/bin/basalt", version: "0.8.0",
    adopted: false, health: "ok", problems: [], default: true,
    added_at: "2026-01-01T00:00:00Z", checked_at: "2026-01-01T00:00:00Z", ...extra,
  };
}

/** A model with invented values. */
function model(id: string, engine: string): Model {
  return {
    id, name: id, engine, format: "gguf", size_bytes: 1_048_576, context_length: 4096,
    vision: false, demo: false, path: `/models/main/${id}`,
  };
}

describe("the Engines tab helpers", () => {
  test("purposeKey has a sentence for each engine and one for an engine it does not know", () => {
    expect(purposeKey("basalt")).toBe("engines.purpose.basalt");
    expect(purposeKey("llamacpp")).toBe("engines.purpose.llamacpp");
    expect(purposeKey("vllm")).toBe("engines.purpose.vllm");
    expect(purposeKey("fake")).toBe("engines.purpose.fake");
    expect(purposeKey("other")).toBe("engines.purpose.other");
  });

  test("stateLabel gives each state its words and tone", () => {
    expect(stateLabel("working")).toEqual({ key: "engines.state.working", tone: "good" });
    expect(stateLabel("failed")).toEqual({ key: "engines.state.failed", tone: "failure" });
    expect(stateLabel("not_found")).toEqual({ key: "engines.state.notFound", tone: "neutral" });
  });

  test("healthLabel gives each health its words and tone, and a broken tone for an unknown one", () => {
    expect(healthLabel("ok")).toEqual({ key: "engines.copy.health.ok", tone: "good" });
    expect(healthLabel("degraded")).toEqual({ key: "engines.copy.health.degraded", tone: "caution" });
    expect(healthLabel("broken")).toEqual({ key: "engines.copy.health.broken", tone: "failure" });
    expect(healthLabel("other")).toEqual({ key: "engines.copy.health.broken", tone: "failure" });
  });

  test("canRun is true for a copy that is ok or degraded, and false for any other health", () => {
    expect(canRun(copy({ health: "ok" }))).toBe(true);
    expect(canRun(copy({ health: "degraded" }))).toBe(true);
    expect(canRun(copy({ health: "broken" }))).toBe(false);
    expect(canRun(copy({ health: "other" }))).toBe(false);
  });

  test("keptAsDefault is true only for an installed default copy that can run", () => {
    expect(keptAsDefault(copy({ health: "ok" }))).toBe(true);
    expect(keptAsDefault(copy({ health: "degraded" }))).toBe(true);
    expect(keptAsDefault(copy({ health: "broken" }))).toBe(false);
    expect(keptAsDefault(copy({ adopted: true }))).toBe(false);
    expect(keptAsDefault(copy({ default: false }))).toBe(false);
  });

  test("modelCount counts the models of one engine", () => {
    const models = [model("tern", "llamacpp"), model("plover", "basalt"), model("gull", "llamacpp")];
    expect(modelCount(models, "llamacpp")).toBe(2);
    expect(modelCount(models, "vllm")).toBe(0);
  });

  test("modelCount leaves out draft models", () => {
    const models = [model("tern", "llamacpp"), { ...model("kestrel-draft", "llamacpp"), kind: ModelKindDraft }];
    expect(modelCount(models, "llamacpp")).toBe(1);
  });

  test("the folder requests keep the rest of the list and trim the typed path", () => {
    const saved = { dirs: ["/engines/basalt", "/engines/llama"] };
    expect(withEngineFolder(saved, " /engines/vllm ")).toEqual({ dirs: ["/engines/basalt", "/engines/llama", "/engines/vllm"] });
    expect(withoutEngineFolder(saved, 0)).toEqual({ dirs: ["/engines/llama"] });
  });

  test("isFolderRefusal is true for a refusal about a folder only", () => {
    expect(isFolderRefusal(new ApiError(400, "folder_not_found", "m", { field: "dirs" }))).toBe(true);
    expect(isFolderRefusal(new ApiError(500, "file_unwritable", "m", {}))).toBe(false);
    expect(isFolderRefusal(new Error("x"))).toBe(false);
  });
});
