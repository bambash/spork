import { describe, expect, test } from "vitest";

import { ApiError, UnexpectedAnswerError } from "../../../api/errors";
import {
  CodePrepConverterMissing,
  CodePrepJobEnded,
  CodePrepJobNotFound,
  CodePrepJobRunning,
  CodePrepModelLoaded,
  CodePrepNameReserved,
  CodePrepNoEngine,
  CodePrepNoHardLink,
  CodePrepNoModelsFolder,
  CodePrepNoSpace,
  CodePrepOutputExists,
  CodePrepRAMLow,
  CodePrepRecipeNotFound,
  CodePrepRecipeNotForSource,
  CodePrepSourceDraftHeadUnused,
  CodePrepSourceFileMissing,
  CodePrepSourceNotFound,
  CodePrepSourceNotNVFP4,
  CodePrepSourcePreprocessorInvalid,
  CodePrepSourceShapeUnsupported,
  CodePrepSourceUnreadable,
  CodePrepSourceVisionMissing,
  CodePrepSourceVisionTensor,
  CodePrepSourceVisionUnsupported,
  PrepFailureConverter,
  PrepFailureConverterDownload,
  PrepFailureConverterMissing,
  PrepFailureConverterVerify,
  PrepFailureInternal,
  PrepFailureOutputExists,
  PrepFailurePublish,
  PrepFailureVerify,
  PrepFoundGGUF,
  PrepFoundNone,
  PrepFoundOther,
  PrepJobDone,
  PrepJobFailed,
  PrepFileShardPattern,
  PrepJobRunning,
  PrepNeedFile,
  PrepNeedNumberedShards,
  PrepNeedNVFP4,
  PrepNeedNVFP4ModelOptMixed,
  PrepNoticeNoDrafter,
  PrepNoticeRAMFloorUnmeasured,
  PrepNoticeRAMUnknown,
  PrepNoticeSpaceUnknown,
  PrepNoticeUnmeasuredRecipe,
  PrepPhaseConvert,
  PrepPhaseVerify,
  PrepTensorMissing,
  PrepTensorShape,
  PrepTensorType,
  PrepWarningSlowerPack,
  type PrepJob,
  type PrepOverview,
  type PrepRecipe,
} from "../../../api/types.gen";
import { translate, type StringKey, type StringVars } from "../../../strings";
import {
  PHASES,
  blockerText,
  commandText,
  durationText,
  elapsedText,
  failureKey,
  foundKey,
  isPrepMissing,
  lastEndedJob,
  noticeKey,
  phaseKey,
  progressPercent,
  recipeKey,
  recipeLabel,
  runningJob,
  shownDoneBytes,
  recipeVersions,
  sourcesWithRecipes,
  stateKey,
  versionWithoutRecipe,
  warningKeys,
  withJob,
} from "./prepData";

const GB = 1_073_741_824;

/** The English text of a key, as a reader with plain speech sees it. */
const t = (key: StringKey, vars?: StringVars): string => translate(key, true, vars);

/** A job of the fake daemon. Invented values. */
function job(overrides: Partial<PrepJob> = {}): PrepJob {
  return {
    id: "p-0a1b2c3d4e5f",
    model_id: "gguf-tern-9b-0a1b2c3d",
    source_title: "Tern 9B",
    recipe_id: "gguf-deepseek41",
    engine_version: "0.10.0",
    output_name: "tern-9b-basalt",
    output_path: "/models/main/tern-9b-basalt.basalt",
    state: PrepJobRunning,
    phase: PrepPhaseConvert,
    done_bytes: 0,
    total_bytes: 0,
    section: "",
    log_tail: [],
    warnings: [],
    code: "",
    message: "",
    detail: "",
    pack_bytes: 0,
    started_at: "2026-12-20T10:00:00Z",
    ended_at: null,
    ...overrides,
  };
}

describe("progressPercent", () => {
  test("is 0 for a job without a total", () => {
    expect(progressPercent(job({ done_bytes: 5, total_bytes: 0 }))).toBe(0);
  });

  test("is at most 99 while the job runs", () => {
    expect(progressPercent(job({ done_bytes: 100, total_bytes: 100 }))).toBe(99);
    expect(progressPercent(job({ done_bytes: 250, total_bytes: 100 }))).toBe(99);
  });

  test("is part of the total while the job runs", () => {
    expect(progressPercent(job({ done_bytes: 29, total_bytes: 100 }))).toBe(29);
  });

  test("is 100 when the job is done", () => {
    expect(progressPercent(job({ state: PrepJobDone, done_bytes: 100, total_bytes: 100 }))).toBe(100);
  });

  test("is 0 for a job that failed", () => {
    expect(progressPercent(job({ state: PrepJobFailed, done_bytes: 50, total_bytes: 100 }))).toBe(0);
  });
});

describe("shownDoneBytes", () => {
  test("shows the done bytes that are part of the total", () => {
    expect(shownDoneBytes(job({ done_bytes: 29, total_bytes: 100 }))).toBe(29);
  });

  test("shows the total, not more, when the done bytes pass an estimate of the total", () => {
    expect(shownDoneBytes(job({ done_bytes: 250, total_bytes: 100 }))).toBe(100);
  });

  test("shows the done bytes as they are without a total", () => {
    expect(shownDoneBytes(job({ done_bytes: 5, total_bytes: 0 }))).toBe(5);
  });
});

describe("elapsedText", () => {
  const start = "2026-12-20T10:00:00Z";
  const at = (seconds: number): number => Date.parse(start) + seconds * 1000;

  test.each([
    [0, "0:00"],
    [3, "0:03"],
    [65, "1:05"],
    [3599, "59:59"],
    [3600 + 2 * 60 + 5, "1:02:05"],
  ])("shows %i seconds since the start as %s", (seconds, text) => {
    expect(elapsedText(start, at(seconds))).toBe(text);
  });

  test("shows 0:00 for a moment before the start", () => {
    expect(elapsedText(start, at(-5))).toBe("0:00");
  });

  test("shows nothing for a start time that cannot be read", () => {
    expect(elapsedText("not a time", at(5))).toBeNull();
  });

  test("shows nothing for a start before the year 2000, such as a zero time from the daemon", () => {
    expect(elapsedText("0001-01-01T00:00:00Z", at(5))).toBeNull();
    expect(elapsedText("1999-12-31T23:59:59Z", at(5))).toBeNull();
  });

  test("shows the time for a start in the year 2000", () => {
    expect(elapsedText("2000-01-01T00:00:00Z", Date.parse("2000-01-01T00:00:07Z"))).toBe("0:07");
  });
});

describe("blockerText", () => {
  test.each([
    [CodePrepNoEngine, {}, "Install Basalt on the Engines tab first."],
    [CodePrepRecipeNotFound, {}, "Spork has no recipe with this ID."],
    [CodePrepSourceNotFound, {}, "This model is not in the library any more. Look again."],
    [CodePrepRecipeNotForSource, {}, "This recipe does not apply to this model."],
    [CodePrepConverterMissing, { version: "0.11.0" }, "Spork has no converter for Basalt 0.11.0."],
    [CodePrepJobRunning, { job: "p-1" }, "Another prep job runs. One job runs at a time."],
    [CodePrepJobNotFound, {}, "Spork has no prep job with this ID."],
    [CodePrepJobEnded, {}, "This prep job has already ended."],
    [CodePrepModelLoaded, { instances: 1 }, "A model is loaded. Unload it on the Models page first."],
    [CodePrepNoModelsFolder, {}, "Choose a models folder under Folders first."],
    [CodePrepOutputExists, { name: "tern-9b-basalt" }, "The models folder already holds a pack named tern-9b-basalt. Spork never replaces a pack."],
    [CodePrepSourceUnreadable, { file: "tern-9b.gguf" }, "Spork cannot read the file tern-9b.gguf of this model."],
    [CodePrepNameReserved, { name: "CON" }, "Windows reserves the name CON. Spork cannot write a pack with it."],
    [CodePrepNoHardLink, {}, "The models folder cannot hold a pack that Spork publishes safely. Choose another folder under Folders."],
  ])("names the refusal %s", (code, detail, text) => {
    expect(blockerText(t, { code, detail })).toBe(text);
  });

  test("gives the sizes of a memory refusal with their units", () => {
    const text = blockerText(t, {
      code: CodePrepRAMLow,
      detail: { available_bytes: 2 * GB, need_bytes: 9 * GB },
    });
    expect(text).toBe("Windows has 2\u00a0GB of free memory. Prep needs 9\u00a0GB.");
  });

  test("gives the sizes of a space refusal with their units", () => {
    const text = blockerText(t, { code: CodePrepNoSpace, detail: { free_bytes: 1 * GB, need_bytes: 40 * GB } });
    expect(text).toBe("The models folder has 1\u00a0GB free. Prep needs 40\u00a0GB.");
  });

  test("shows a size that is missing as not known", () => {
    expect(blockerText(t, { code: CodePrepRAMLow, detail: {} })).toBe(
      "Windows has Not known of free memory. Prep needs Not known.",
    );
  });

  test("gives the general text for a code that this workbench does not know", () => {
    expect(blockerText(t, { code: "prep_from_a_newer_daemon", detail: { anything: 1 } })).toBe(
      "Spork cannot start prep now. The daemon log has the cause.",
    );
  });

  test.each([
    [PrepFoundGGUF, "This recipe converts only an NVFP4 checkpoint. This model is a GGUF file."],
    [PrepFoundNone, "This recipe converts only an NVFP4 checkpoint. config.json of this model names no quantization."],
    [PrepFoundOther, "This recipe converts only an NVFP4 checkpoint. config.json of this model names another quantization."],
  ])("gives the NVFP4 refusal with the found value %s", (found, text) => {
    expect(blockerText(t, { code: CodePrepSourceNotNVFP4, detail: { need: PrepNeedNVFP4, found } })).toBe(text);
  });

  test("gives the Muse Glimmer refusal for the MIXED_PRECISION export", () => {
    const text = blockerText(t, {
      code: CodePrepSourceNotNVFP4,
      detail: { need: PrepNeedNVFP4ModelOptMixed, found: PrepFoundNone },
    });
    expect(text).toBe(
      "This recipe converts only an NVFP4 checkpoint that NVIDIA Model Optimizer exported with MIXED_PRECISION, as Meta's release is. config.json of this model names no quantization.",
    );
  });

  test("drops the second sentence for an unknown found value", () => {
    expect(blockerText(t, { code: CodePrepSourceNotNVFP4, detail: { need: PrepNeedNVFP4, found: "future" } })).toBe(
      "This recipe converts only an NVFP4 checkpoint.",
    );
  });

  test("gives the Qwen3.5 size refusal with the size that works", () => {
    expect(
      blockerText(t, { code: CodePrepSourceShapeUnsupported, detail: { key: "num_experts" } }, "checkpoint-qwen35"),
    ).toBe(
      "The converter takes only the 27B size of the Qwen3.5 family. Another size does not convert, in any format.",
    );
  });

  test("gives the general size refusal, with no other download that helps, for another recipe", () => {
    expect(
      blockerText(t, { code: CodePrepSourceShapeUnsupported, detail: { key: "num_experts" } }, "checkpoint-museglimmer"),
    ).toBe(
      "The converter does not take this size of the model family. Another download of the same size does not convert either.",
    );
  });

  test("gives the general size refusal when no recipe is named", () => {
    expect(blockerText(t, { code: CodePrepSourceShapeUnsupported, detail: {} })).toBe(
      "The converter does not take this size of the model family. Another download of the same size does not convert either.",
    );
  });

  test("gives the shard refusal with the pattern when the folder has no numbered shard", () => {
    expect(
      blockerText(t, {
        code: CodePrepSourceFileMissing,
        detail: { file: PrepFileShardPattern, need: PrepNeedNumberedShards },
      }),
    ).toBe(
      "The checkpoint folder has no weight files named model-00001-of-0000N.safetensors. The converter does not read a single model.safetensors file.",
    );
  });

  test("names the missing file in the refusal for a named file", () => {
    expect(
      blockerText(t, { code: CodePrepSourceFileMissing, detail: { file: "tokenizer.json", need: PrepNeedFile } }),
    ).toBe("The checkpoint folder has no tokenizer.json.");
  });

  test("gives the named-file refusal for a need that is not the shards", () => {
    expect(
      blockerText(t, { code: CodePrepSourceFileMissing, detail: { file: "model.safetensors.index.json", need: "future" } }),
    ).toBe("The checkpoint folder has no model.safetensors.index.json.");
  });

  test("names the file that holds the draft head, and what the shards must hold", () => {
    expect(
      blockerText(t, { code: CodePrepSourceDraftHeadUnused, detail: { file: "model-auxiliary.safetensors" } }),
    ).toBe(
      "The converter does not use model-auxiliary.safetensors. That file holds the draft head (the mtp.* tensors), and no numbered weight file does. Use a checkpoint whose model-00001-of-0000N.safetensors files hold these tensors.",
    );
  });

  test("says what preprocessor_config.json is for, and where to get it", () => {
    expect(
      blockerText(t, { code: CodePrepSourceFileMissing, detail: { file: "preprocessor_config.json", need: PrepNeedFile } }),
    ).toBe(
      "The checkpoint folder has no preprocessor_config.json. The converter needs it for the vision part of the model. Get the file from the repository of the model, put it in the folder, then select Check again.",
    );
  });

  test("says that the checkpoint has no vision part", () => {
    expect(blockerText(t, { code: CodePrepSourceVisionMissing, detail: {} })).toBe(
      "config.json has no vision_config, and the converter always needs the vision part, so use a checkpoint that keeps it.",
    );
  });

  test("names the key of vision_config that the converter does not take", () => {
    expect(blockerText(t, { code: CodePrepSourceVisionUnsupported, detail: { key: "hidden_act" } })).toBe(
      "vision_config.hidden_act in config.json is missing or has a value that the converter does not take, so compare vision_config with config.json of the base model.",
    );
  });

  test("names the key of preprocessor_config.json that the converter cannot use", () => {
    expect(blockerText(t, { code: CodePrepSourcePreprocessorInvalid, detail: { file: "preprocessor_config.json", key: "image_mean" } })).toBe(
      "preprocessor_config.json has no image_mean that the converter can use, so get the file from the base model, put it in the folder, then select Check again.",
    );
  });

  test("says that preprocessor_config.json is not a JSON object when the key is empty", () => {
    expect(blockerText(t, { code: CodePrepSourcePreprocessorInvalid, detail: { file: "preprocessor_config.json", key: "" } })).toBe(
      "preprocessor_config.json is not a JSON object, so get the file from the base model, put it in the folder, then select Check again.",
    );
  });

  test("says that a vision tensor is missing from the weight files", () => {
    expect(
      blockerText(t, {
        code: CodePrepSourceVisionTensor,
        detail: { tensor: "model.visual.merger.norm.weight", problem: PrepTensorMissing, file: "" },
      }),
    ).toBe(
      "The weight files do not hold the vision tensor model.visual.merger.norm.weight, so use a checkpoint that keeps the whole vision part.",
    );
  });

  test("says that the converter does not read the type of a vision tensor, and names its file", () => {
    expect(
      blockerText(t, {
        code: CodePrepSourceVisionTensor,
        detail: { tensor: "model.visual.patch_embed.proj.weight", problem: PrepTensorType, file: "model-00001-of-00001.safetensors" },
      }),
    ).toBe(
      "The converter does not read the type of the vision tensor model.visual.patch_embed.proj.weight in model-00001-of-00001.safetensors, so use a checkpoint that keeps the vision part in BF16, F32, or I64.",
    );
  });

  test("says that the converter does not take the shape of a vision tensor, and names its file", () => {
    expect(
      blockerText(t, {
        code: CodePrepSourceVisionTensor,
        detail: { tensor: "model.visual.patch_embed.proj.weight", problem: PrepTensorShape, file: "model-00001-of-00001.safetensors" },
      }),
    ).toBe(
      "The converter does not take the shape of the vision tensor model.visual.patch_embed.proj.weight in model-00001-of-00001.safetensors, so use a checkpoint that keeps the vision part of the base model.",
    );
  });

  test("gives the general vision tensor text for a problem that this workbench does not know", () => {
    expect(
      blockerText(t, {
        code: CodePrepSourceVisionTensor,
        detail: { tensor: "model.visual.pos_embed.weight", problem: "dtype_other", file: "model-00001-of-00001.safetensors" },
      }),
    ).toBe(
      "The converter cannot use the vision tensor model.visual.pos_embed.weight, so use a checkpoint that keeps the vision part of the base model.",
    );
  });

  test("never prints undefined when a vision tensor detail is missing", () => {
    expect(blockerText(t, { code: CodePrepSourceVisionTensor, detail: { problem: PrepTensorType } })).not.toContain("undefined");
    expect(blockerText(t, { code: CodePrepSourceVisionTensor, detail: {} })).not.toContain("undefined");
  });
});

describe("foundKey", () => {
  test.each([
    [PrepFoundGGUF, "prep.source.found.gguf"],
    [PrepFoundNone, "prep.source.found.none"],
    [PrepFoundOther, "prep.source.found.other"],
  ])("names the found value %s", (found, key) => {
    expect(foundKey(found)).toBe(key);
  });

  test("gives no text for a value that this workbench does not know", () => {
    expect(foundKey("future")).toBeNull();
    expect(foundKey(undefined)).toBeNull();
  });
});

describe("failureKey", () => {
  test.each([
    [PrepFailureConverter, "prep.job.failure.converter_failed"],
    [PrepFailureVerify, "prep.job.failure.verify_failed"],
    [PrepFailureConverterDownload, "prep.job.failure.converter_download_failed"],
    [PrepFailureConverterVerify, "prep.job.failure.converter_verify_failed"],
    [PrepFailureConverterMissing, "prep.job.failure.converter_missing"],
    [PrepFailurePublish, "prep.job.failure.publish_failed"],
    [PrepFailureOutputExists, "prep.job.failure.output_exists"],
    [CodePrepModelLoaded, "prep.job.failure.model_loaded"],
    [PrepFailureInternal, "prep.job.failure.internal_error"],
  ])("names the failure %s", (code, key) => {
    expect(failureKey(code)).toBe(key);
  });

  test("gives the general text for a code that this workbench does not know", () => {
    expect(failureKey("disk_on_fire")).toBe("prep.job.failure.unknown");
  });

  test("points at the line below for a converter failure with a line", () => {
    expect(failureKey(PrepFailureConverter, "bad input")).toBe("prep.job.failure.converter_failed.reason");
  });

  test("keeps the converter text for a converter failure with no line", () => {
    expect(failureKey(PrepFailureConverter, "")).toBe("prep.job.failure.converter_failed");
  });
});

describe("recipeKey", () => {
  test.each([
    ["gguf-deepseek41", "prep.recipe.gguf-deepseek41"],
    ["gguf-glm5next", "prep.recipe.gguf-glm5next"],
    ["checkpoint-qwen4moe", "prep.recipe.checkpoint-qwen4moe"],
    ["checkpoint-deepseek41", "prep.recipe.checkpoint-deepseek41"],
    ["checkpoint-qwen35", "prep.recipe.checkpoint-qwen35"],
    ["checkpoint-museglimmer", "prep.recipe.checkpoint-museglimmer"],
  ])("names the recipe %s", (id, key) => {
    expect(recipeKey(id)).toBe(key);
  });

  test("gives the general label for an unknown recipe", () => {
    expect(recipeKey("gguf-future")).toBe("prep.recipe.unknown");
  });

  test("marks a recipe that is not tested", () => {
    const recipes: PrepRecipe[] = [
      { id: "gguf-deepseek41", source: "gguf", architectures: [], engine_versions: [], measured: false, field_notes: [] },
    ];
    expect(recipeLabel(t, "gguf-deepseek41", recipes)).toBe(
      "DeepSeek V4.1 GGUF to a Basalt pack (not tested on an RTX Spark)",
    );
    expect(recipeLabel(t, "gguf-deepseek41", [])).toBe("DeepSeek V4.1 GGUF to a Basalt pack");
  });
});

describe("durationText", () => {
  test("shows a short time in minutes, rounded up", () => {
    expect(durationText(t, 59)).toBe("About 1 min");
    expect(durationText(t, 0)).toBe("About 1 min");
  });

  test("shows a long time in hours and minutes", () => {
    expect(durationText(t, 3700)).toBe("About 1 h 2 min");
    expect(durationText(t, 36000)).toBe("About 10 h 0 min");
  });

  test("shows nothing for a time that is not known or cannot be right", () => {
    expect(durationText(t, null)).toBeNull();
    expect(durationText(t, -1)).toBeNull();
    expect(durationText(t, Number.NaN)).toBeNull();
  });
});

describe("commandText", () => {
  test("quotes an argument with a space and keeps the others", () => {
    expect(commandText(["python", "tools/convert/convert.py", "--out", "/models dir/x.basalt"])).toBe(
      'python tools/convert/convert.py --out "/models dir/x.basalt"',
    );
  });
});

describe("notices, warnings and states", () => {
  test("names the notices that the page shows", () => {
    expect(noticeKey(PrepNoticeNoDrafter)).toBe("prep.notice.noDrafter");
    expect(noticeKey(PrepNoticeUnmeasuredRecipe)).toBe("prep.notice.unmeasured");
    expect(noticeKey(PrepNoticeRAMUnknown)).toBe("prep.notice.ramUnknown");
    expect(noticeKey(PrepNoticeRAMFloorUnmeasured)).toBe("prep.notice.ramFloorUnmeasured");
    expect(noticeKey(PrepNoticeSpaceUnknown)).toBe("prep.notice.spaceUnknown");
    expect(noticeKey("from_a_newer_daemon")).toBeNull();
  });

  test("shows the slower pack warning as the drafter notice", () => {
    expect(warningKeys([PrepWarningSlowerPack])).toEqual(["prep.notice.noDrafter"]);
    expect(warningKeys(["from_a_newer_daemon"])).toEqual(["prep.job.warning.unknown"]);
  });

  test("names every state and phase of a job", () => {
    expect(stateKey(PrepJobRunning)).toBe("prep.state.running");
    expect(stateKey(PrepJobDone)).toBe("prep.state.done");
    expect(stateKey("cancelled")).toBe("prep.state.cancelled");
    expect(stateKey("interrupted")).toBe("prep.state.interrupted");
    expect(stateKey(PrepJobFailed)).toBe("prep.state.failed");
    expect(PHASES.map((phase) => phaseKey(phase))).toEqual([
      "prep.job.phase.preflight",
      "prep.job.phase.converter",
      "prep.job.phase.convert",
      "prep.job.phase.verify",
      "prep.job.phase.publish",
    ]);
    expect(phaseKey(PrepPhaseVerify)).toBe("prep.job.phase.verify");
    expect(phaseKey("from_a_newer_daemon")).toBeNull();
  });
});

describe("the list of jobs", () => {
  test("finds the job that runs and the job that ended last", () => {
    const running = job({ id: "p-run" });
    const done = job({ id: "p-done", state: PrepJobDone });
    const older = job({ id: "p-old", state: PrepJobFailed });
    expect(runningJob([running, done, older])?.id).toBe("p-run");
    expect(runningJob([done])).toBeNull();
    expect(lastEndedJob([running, done, older])?.id).toBe("p-done");
    expect(lastEndedJob([running])).toBeNull();
  });

  test("replaces a job that the list holds, and puts a new one first", () => {
    const overview: PrepOverview = {
      engine: { version: "0.10.0", converter: "ready" },
      recipes: [],
      sources: [],
      jobs: [job({ id: "p-1", done_bytes: 1 })],
    };
    const changed = withJob(overview, job({ id: "p-1", done_bytes: 9 }));
    expect(changed.jobs.map((entry) => entry.done_bytes)).toEqual([9]);
    const added = withJob(overview, job({ id: "p-2" }));
    expect(added.jobs.map((entry) => entry.id)).toEqual(["p-2", "p-1"]);
    expect(overview.jobs[0]?.done_bytes).toBe(1);
  });

  test("offers only the sources that a recipe covers", () => {
    const overview: PrepOverview = {
      engine: { version: "", converter: "no_engine" },
      recipes: [],
      sources: [
        { model_id: "a", title: "A", source: "gguf", size_bytes: 1, architecture: "x", recipes: ["gguf-glm5next"] },
        { model_id: "b", title: "B", source: "gguf", size_bytes: 1, architecture: "y", recipes: [] },
        { model_id: "c", title: "C", source: "gguf", size_bytes: 1, architecture: "qwen35", recipes: ["checkpoint-qwen35"] },
      ],
      jobs: [],
    };
    expect(sourcesWithRecipes(overview).map((source) => source.model_id)).toEqual(["a", "c"]);
  });

  test("lists each version that the recipes support once", () => {
    const overview: PrepOverview = {
      engine: { version: "99.1.0", converter: "not_supported" },
      recipes: [
        { id: "gguf-glm5next", source: "gguf", architectures: ["glm"], engine_versions: ["99.0.0", "99.2.0"], measured: false, field_notes: [] },
        { id: "checkpoint-qwen35", source: "checkpoint", architectures: ["qwen35"], engine_versions: ["99.0.0"], measured: false, field_notes: [] },
      ],
      sources: [],
      jobs: [],
    };
    expect(recipeVersions(overview)).toEqual(["99.0.0", "99.2.0"]);
  });

  test("reports a default copy whose version no recipe supports, and nothing else", () => {
    const recipes = [
      { id: "gguf-glm5next", source: "gguf" as const, architectures: ["glm"], engine_versions: ["99.0.0"], measured: false, field_notes: [] },
    ];
    const withVersion = (version: string, list: typeof recipes = recipes): PrepOverview => ({
      engine: { version, converter: "not_supported" },
      recipes: list,
      sources: [],
      jobs: [],
    });
    expect(versionWithoutRecipe(withVersion("99.1.0"))).toBe(true);
    expect(versionWithoutRecipe(withVersion("99.0.0"))).toBe(false);
    expect(versionWithoutRecipe(withVersion(""))).toBe(false);
    expect(versionWithoutRecipe(withVersion("99.1.0", []))).toBe(false);
  });
});

describe("isPrepMissing", () => {
  test("reports a daemon without a prep service", () => {
    expect(isPrepMissing(new ApiError(503, "not_available", "", {}))).toBe(true);
    expect(isPrepMissing(new ApiError(404, "not_found", "", {}))).toBe(true);
    expect(isPrepMissing(new UnexpectedAnswerError(404))).toBe(true);
  });

  test("does not report a prep error or another failure as missing", () => {
    expect(isPrepMissing(new ApiError(404, "prep_job_not_found", "", {}))).toBe(false);
    expect(isPrepMissing(new ApiError(500, "internal_error", "", {}))).toBe(false);
    expect(isPrepMissing(new UnexpectedAnswerError(500))).toBe(false);
    expect(isPrepMissing(new Error("x"))).toBe(false);
  });
});
