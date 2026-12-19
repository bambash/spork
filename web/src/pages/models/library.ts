// The Models page as code: the filter of the list, the storage summary, and
// the model folders (the query, the save, and the field of a refusal).

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  ModelFoldersFieldDir,
  ModelFoldersFieldExtraDirs,
  type Model,
  type ModelFolders,
  type ModelFoldersRequest,
} from "../../api/types.gen";

/** The value of a filter that lets every model through. */
export const ALL = "";

/** What the list shows: a search text and a choice of format and engine. */
export interface ModelFilter {
  readonly search: string;
  readonly format: string;
  readonly engine: string;
}

/** The filter that shows every model. */
export const NO_FILTER: ModelFilter = { search: "", format: ALL, engine: ALL };

/**
 * Returns the models that pass the filter, in their order. Every word of the
 * search must be in the name, the ID or the path, without regard to case.
 */
export function filterModels(models: readonly Model[], filter: ModelFilter): Model[] {
  const words = filter.search
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .filter((word) => word !== "");
  return models.filter((model) => {
    if (filter.format !== ALL && model.format !== filter.format) {
      return false;
    }
    if (filter.engine !== ALL && model.engine !== filter.engine) {
      return false;
    }
    const text = `${model.name} ${model.id} ${model.path}`.toLowerCase();
    return words.every((word) => text.includes(word));
  });
}

/** Returns the values of a field of the models, once each, sorted. */
export function distinct(models: readonly Model[], field: "format" | "engine"): string[] {
  return [...new Set(models.map((model) => model[field]))].sort();
}

/** The label of a format, as Serve shows it. */
export function formatLabel(format: string): string {
  return format.toUpperCase();
}

/** The models of one format and their size on the disk. */
export interface FormatStorage {
  readonly format: string;
  readonly count: number;
  readonly bytes: number;
}

/** The storage summary: one row for each format, and the totals. */
export interface StorageSummary {
  readonly rows: readonly FormatStorage[];
  readonly count: number;
  readonly bytes: number;
}

/**
 * Returns the number of models and their total size for each format, sorted
 * by format, and the totals. A size that cannot be right counts as zero.
 */
export function storageByFormat(models: readonly Model[]): StorageSummary {
  const byFormat = new Map<string, { count: number; bytes: number }>();
  for (const model of models) {
    const entry = byFormat.get(model.format) ?? { count: 0, bytes: 0 };
    entry.count += 1;
    if (Number.isFinite(model.size_bytes) && model.size_bytes > 0) {
      entry.bytes += model.size_bytes;
    }
    byFormat.set(model.format, entry);
  }
  const rows = [...byFormat.entries()]
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([format, entry]) => ({ format, count: entry.count, bytes: entry.bytes }));
  return { rows, count: models.length, bytes: rows.reduce((sum, row) => sum + row.bytes, 0) };
}

/** Returns the request that sets the main folder. The typed path is trimmed. */
export function withMainFolder(saved: ModelFolders, folder: string): ModelFoldersRequest {
  return { dir: folder.trim(), extra_dirs: [...saved.extra_dirs] };
}

/** Returns the request that adds a folder to the other folders. The typed path is trimmed. */
export function withFolder(saved: ModelFolders, folder: string): ModelFoldersRequest {
  return { dir: saved.dir, extra_dirs: [...saved.extra_dirs, folder.trim()] };
}

/** Returns the request that removes one of the other folders, by its place in the list. */
export function withoutFolder(saved: ModelFolders, index: number): ModelFoldersRequest {
  return { dir: saved.dir, extra_dirs: saved.extra_dirs.filter((_, i) => i !== index) };
}

/** Returns the field that a refusal of the save names: the main folder, the other folders, or null. */
export function folderFieldOf(error: unknown): "dir" | "extra" | null {
  if (!(error instanceof ApiError)) {
    return null;
  }
  const field = error.detail["field"];
  if (field === ModelFoldersFieldDir) {
    return "dir";
  }
  return field === ModelFoldersFieldExtraDirs ? "extra" : null;
}

/** Reads GET /api/v1/settings/models while signed in. */
export function useModelFolders(): UseQueryResult<ModelFolders> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.modelFolders,
    queryFn: ({ signal }) => client.request<ModelFolders>("GET", "/settings/models", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/**
 * PUT /api/v1/settings/models. The answer replaces the folders in the cache,
 * and the list of models is read again: that read scans the new folders.
 */
export function useSaveModelFolders(): UseMutationResult<ModelFolders, unknown, ModelFoldersRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: ModelFoldersRequest) => client.request<ModelFolders>("PUT", "/settings/models", { body }),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.modelFolders, data);
      void queryClient.invalidateQueries({ queryKey: queryKeys.models });
    },
  });
}
