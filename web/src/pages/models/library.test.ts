import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import type { Model } from "../../api/types.gen";
import { fakeInstance } from "../../test/fakeDaemon";
import {
  ALL,
  NO_FILTER,
  deleteRefusalKey,
  distinct,
  filterModels,
  folderFieldOf,
  inManagedFolder,
  isIncompleteDelete,
  isLoaded,
  noDeleteReason,
  remainingPaths,
  storageByFormat,
  withFolder,
  withMainFolder,
  withoutFolder,
} from "./library";

/** A model with invented values. */
function model(overrides: Partial<Model>): Model {
  return {
    id: "gguf-tern-9b-0a1b2c3d", name: "Tern 9B", engine: "llamacpp", format: "gguf",
    size_bytes: 1_048_576, context_length: 4096, vision: false, demo: false,
    path: "/models/main/tern-9b.gguf", ...overrides,
  };
}

const tern = model({});
const plover = model({
  id: "basalt-plover-3b-1a2b3c4d", name: "Plover 3B", engine: "basalt", format: "basalt_pack",
  size_bytes: 2_097_152, path: "/models/more/plover-3b.basalt",
});
const gull = model({ id: "gguf-gull-1b-2b3c4d5e", name: "Gull 1B", size_bytes: -1, path: "/models/more/gull-1b.gguf" });

describe("the Models page helpers", () => {
  test("filterModels matches every word in the name, the ID or the path, without regard to case", () => {
    const all = [tern, plover, gull];
    expect(filterModels(all, NO_FILTER)).toEqual(all);
    expect(filterModels(all, { ...NO_FILTER, search: "  TERN " })).toEqual([tern]);
    expect(filterModels(all, { ...NO_FILTER, search: "more gull" })).toEqual([gull]);
    expect(filterModels(all, { ...NO_FILTER, search: "basalt-plover" })).toEqual([plover]);
    expect(filterModels(all, { ...NO_FILTER, search: "nothing" })).toEqual([]);
  });

  test("filterModels filters by format and by engine", () => {
    const all = [tern, plover, gull];
    expect(filterModels(all, { search: "", format: "gguf", engine: ALL })).toEqual([tern, gull]);
    expect(filterModels(all, { search: "", format: ALL, engine: "basalt" })).toEqual([plover]);
    expect(filterModels(all, { search: "gull", format: "gguf", engine: "basalt" })).toEqual([]);
  });

  test("distinct lists each value once, sorted", () => {
    expect(distinct([tern, plover, gull], "format")).toEqual(["basalt_pack", "gguf"]);
    expect(distinct([tern, plover, gull], "engine")).toEqual(["basalt", "llamacpp"]);
  });

  test("distinct leaves out an empty engine, as a file of an unknown type has none", () => {
    const file = { ...gull, id: "gguf-invented-stats-9e8d7c6b", name: "invented-stats.gguf", engine: "" };
    expect(distinct([tern, plover, gull, file], "engine")).toEqual(["basalt", "llamacpp"]);
  });

  test("storageByFormat counts the models and adds up the sizes that can be right", () => {
    expect(storageByFormat([tern, plover, gull])).toEqual({
      rows: [
        { format: "basalt_pack", count: 1, bytes: 2_097_152 },
        { format: "gguf", count: 2, bytes: 1_048_576 },
      ],
      count: 3,
      bytes: 3_145_728,
    });
    expect(storageByFormat([])).toEqual({ rows: [], count: 0, bytes: 0 });
  });

  test("the folder requests keep the rest of the list and trim the typed path", () => {
    const saved = { dir: "/models/main", extra_dirs: ["/models/more", "/models/old"] };
    expect(withMainFolder(saved, " /models/other ")).toEqual({ dir: "/models/other", extra_dirs: ["/models/more", "/models/old"] });
    expect(withFolder(saved, " /models/new ")).toEqual({ dir: "/models/main", extra_dirs: ["/models/more", "/models/old", "/models/new"] });
    expect(withoutFolder(saved, 0)).toEqual({ dir: "/models/main", extra_dirs: ["/models/old"] });
  });

  test("folderFieldOf names the field of a refusal", () => {
    expect(folderFieldOf(new ApiError(400, "path_not_absolute", "m", { field: "dir" }))).toBe("dir");
    expect(folderFieldOf(new ApiError(400, "folder_not_found", "m", { field: "extra_dirs" }))).toBe("extra");
    expect(folderFieldOf(new ApiError(500, "file_unwritable", "m", {}))).toBeNull();
    expect(folderFieldOf(new Error("x"))).toBeNull();
  });
});

describe("inManagedFolder", () => {
  test.each([
    ["/models/main/tern-9b.gguf", "/models/main", true],
    ["/models/main/mapleworks/heron/heron.gguf", "/models/main/", true],
    ["\\models\\Main\\tern-9b.gguf", "\\Models\\main", true],
    ["/models/mainly/tern-9b.gguf", "/models/main", false],
    ["/models/more/tern-9b.gguf", "/models/main", false],
    ["/models/main", "/models/main", false],
    ["/models/main/tern-9b.gguf", "", false],
  ])("%s in %s is %s", (path, dir, want) => {
    expect(inManagedFolder(model({ path }), dir)).toBe(want);
  });

  test("a demo model is never in it", () => {
    expect(inManagedFolder(model({ demo: true }), "/models/main")).toBe(false);
  });
});

describe("noDeleteReason", () => {
  test.each([
    ["/models/main/tern-9b.gguf", "/models/main", null],
    ["/models/more/tern-9b.gguf", "/models/main", "notInMainFolder"],
    ["/models/main/tern-9b.gguf", "", "noMainFolder"],
    ["/models/main/tern-9b.gguf", "  ", "noMainFolder"],
  ])("%s with the main folder %j is %s", (path, dir, want) => {
    expect(noDeleteReason(model({ path }), dir)).toBe(want);
  });

  test("has no reason for a demo model or a model without a path", () => {
    expect(noDeleteReason(model({ demo: true }), "")).toBeNull();
    expect(noDeleteReason(model({ path: "" }), "/models/main")).toBeNull();
  });
});

describe("isLoaded", () => {
  test("counts only an instance that holds the engine", () => {
    const id = "gguf-tern-9b-0a1b2c3d";
    expect(isLoaded([fakeInstance({ model: id, state: "ready" })], id)).toBe(true);
    expect(isLoaded([fakeInstance({ model: id, state: "stopped" })], id)).toBe(false);
    expect(isLoaded([fakeInstance({ model: "other", state: "ready" })], id)).toBe(false);
  });
});

describe("the errors of a delete", () => {
  test("a known code has its own title, any other error the general one", () => {
    expect(deleteRefusalKey(new ApiError(409, "model_path_link", "m", {}))).toBe("models.delete.refused.link");
    expect(deleteRefusalKey(new ApiError(409, "model_holds_another", "m", {}))).toBe(
      "models.delete.refused.holdsAnother",
    );
    expect(deleteRefusalKey(new ApiError(500, "internal_error", "m", {}))).toBe("models.delete.failed");
    expect(deleteRefusalKey(new Error("m"))).toBe("models.delete.failed");
  });

  test("the remaining paths come from the detail of an incomplete delete only", () => {
    const incomplete = new ApiError(500, "model_delete_incomplete", "m", { remaining: ["/models/main/a.gguf", 3] });
    expect(remainingPaths(incomplete)).toEqual(["/models/main/a.gguf"]);
    expect(remainingPaths(new ApiError(409, "model_in_use", "m", { remaining: ["/x"] }))).toEqual([]);
    expect(remainingPaths(null)).toEqual([]);
  });

  test("knows a delete that stopped part way", () => {
    expect(isIncompleteDelete(new ApiError(500, "model_delete_incomplete", "Example.", {}))).toBe(true);
    expect(isIncompleteDelete(new ApiError(409, "model_delete_stale", "Example.", {}))).toBe(false);
    expect(isIncompleteDelete(new Error("Example."))).toBe(false);
  });
});
