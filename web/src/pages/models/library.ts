// The Models page as code: the filter of the list, the storage summary, the
// model folders (the query, the save, and the field of a refusal), the delete of a model, and the storage view.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useMeta, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeModelDeleteIncomplete,
  CodeModelDeleteStale,
  CodeModelDeleteTooLarge,
  CodeModelDownloading,
  CodeModelHoldsAnother,
  CodeModelInUse,
  CodeModelNotFound,
  CodeModelNotManaged,
  CodeModelPathLink,
  CodeModelPathOutside,
  ModelDeleteDetailRemaining,
  ModelFoldersFieldDir,
  ModelFoldersFieldExtraDirs,
  UnlistedChanging,
  type Instance,
  type LibraryNotes,
  type LibraryStorage,
  type Model,
  type ModelDeletePreview,
  type ModelDeleteRequest,
  type ModelDeleteResult,
  type ModelFolders,
  type ModelFoldersRequest,
} from "../../api/types.gen";
import type { StringKey } from "../../strings";
import { isActive } from "../serve/fleet";

/**
 * Returns the models that match the search. Every word of the search must be
 * in the name, the ID, the path, the engine or the format, without regard to
 * case. An empty search matches every model.
 */
export function filterModels(
  models: readonly Model[],
  search: string,
  engineName: (id: string) => string = (id) => id,
): Model[] {
  const words = search
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .filter((word) => word !== "");
  return models.filter((model) => {
    // The engine counts by the name that the row shows, and by its identifier.
    const text = `${model.name} ${model.id} ${model.path} ${model.engine} ${engineName(model.engine)} ${model.format}`.toLowerCase();
    return words.every((word) => text.includes(word));
  });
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
      void queryClient.invalidateQueries({ queryKey: queryKeys.libraryStorage });
    },
  });
}

/** Returns a path in one form for a comparison: forward slashes, no slash at the end, lower case. */
function comparablePath(path: string): string {
  return path.trim().replace(/\\/g, "/").replace(/\/+/g, "/").replace(/\/$/, "").toLowerCase();
}

/**
 * Reports whether a model lies inside the main models folder, so the page
 * offers its delete. Case does not count, as on Windows. The daemon checks
 * again and refuses a model of another folder.
 */
export function inManagedFolder(model: Model, dir: string): boolean {
  if (model.demo || model.path === "") {
    return false;
  }
  const root = comparablePath(dir);
  return root !== "" && comparablePath(model.path).startsWith(`${root}/`);
}

/** Reports whether an instance that holds the engine serves the model. Its files cannot be deleted then. */
export function isLoaded(instances: readonly Instance[], modelId: string): boolean {
  return instances.some((instance) => instance.model === modelId && isActive(instance));
}

/** Why the page offers no Delete for a model: no main models folder is set, or the model lies outside it. */
export type NoDeleteReason = "noMainFolder" | "notInMainFolder";

/**
 * Returns why the models list offers no Delete for a model, or null. It is
 * null for a model of the main models folder, and for a demo model or a model
 * without a path: they have no files to delete. The wire gives no other
 * reason. A loaded model has its own text beside its Delete button.
 */
export function noDeleteReason(model: Model, dir: string): NoDeleteReason | null {
  if (model.demo || model.path === "" || inManagedFolder(model, dir)) {
    return null;
  }
  return comparablePath(dir) === "" ? "noMainFolder" : "notInMainFolder";
}

/** The title of each refusal of a delete, by its code. */
const DELETE_REFUSALS: Readonly<Record<string, StringKey>> = {
  [CodeModelNotManaged]: "models.delete.refused.notManaged",
  [CodeModelInUse]: "models.delete.refused.inUse",
  [CodeModelDownloading]: "models.delete.refused.downloading",
  [CodeModelPathLink]: "models.delete.refused.link",
  [CodeModelPathOutside]: "models.delete.refused.outside",
  [CodeModelDeleteStale]: "models.delete.refused.stale",
  [CodeModelDeleteTooLarge]: "models.delete.refused.tooLarge",
  [CodeModelDeleteIncomplete]: "models.delete.refused.incomplete",
  [CodeModelNotFound]: "models.delete.refused.notFound",
  [CodeModelHoldsAnother]: "models.delete.refused.holdsAnother",
};

/** Returns the key of the title for an error of a delete or of its preview. */
export function deleteRefusalKey(error: unknown): StringKey {
  return (error instanceof ApiError ? DELETE_REFUSALS[error.code] : undefined) ?? "models.delete.failed";
}

/** Reports whether a delete was refused because the paths changed since the preview. */
export function isStaleDelete(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeModelDeleteStale;
}

/** Reports whether a delete stopped part way: it removed some paths and left the others on the disk. */
export function isIncompleteDelete(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeModelDeleteIncomplete;
}

/** Returns the paths that a delete left on the disk, from its error, or an empty list. */
export function remainingPaths(error: unknown): string[] {
  if (!(error instanceof ApiError) || error.code !== CodeModelDeleteIncomplete) {
    return [];
  }
  const value = error.detail[ModelDeleteDetailRemaining];
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];
}

/** POST /api/v1/library/{id}/delete/preview: every path of the delete, the size and the token. It changes nothing. */
export function useDeletePreview(): UseMutationResult<ModelDeletePreview, unknown, string> {
  const client = useApiClient();
  return useMutation({
    mutationFn: (id: string) =>
      client.request<ModelDeletePreview>("POST", `/library/${encodeURIComponent(id)}/delete/preview`),
  });
}

/** What a delete sends: the model and the token of its preview. */
export interface DeleteRequest {
  readonly id: string;
  readonly token: string;
}

/**
 * POST /api/v1/library/{id}/delete. The list of models is read again after
 * it, also after a refusal: a delete that stopped part way removed files.
 */
export function useDeleteModel(): UseMutationResult<ModelDeleteResult, unknown, DeleteRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, token }: DeleteRequest) => {
      const body: ModelDeleteRequest = { token };
      return client.request<ModelDeleteResult>("POST", `/library/${encodeURIComponent(id)}/delete`, { body });
    },
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.models }),
        queryClient.invalidateQueries({ queryKey: queryKeys.libraryStorage }),
      ]),
  });
}

/** Reads GET /api/v1/library/storage while signed in: the space of each model folder, its models and their last use. */
export function useLibraryStorage(): UseQueryResult<LibraryStorage> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.libraryStorage,
    queryFn: ({ signal }) => client.request<LibraryStorage>("GET", "/library/storage", { signal }),
    enabled: state.kind === "signedIn",
    // The page shows the last use of each model, which changes without an
    // event that this query follows. Each visit of the page reads it again;
    // the daemon keeps its measure for 30 seconds, so the read is cheap.
    staleTime: 0,
    refetchOnMount: "always",
  });
}

/** The name of the notes of the model folders in the features of the meta. */
export const NOTES_FEATURE = "model_notes";

/** How often the notes are read while a file is still being written, in milliseconds. */
export const NOTES_POLL_MS = 10_000;

/**
 * Reports whether the notes count an item that a program still writes, or that
 * changed a moment ago. It reads the count of all the items, not the names: the
 * names stop at the cut of the route, and a changing item past the cut still counts.
 */
export function hasChanging(notes: LibraryNotes | undefined): boolean {
  return (notes?.counts[UnlistedChanging] ?? 0) > 0;
}

/** Returns the interval of the notes query: 10 seconds while an item is still being written, and none otherwise. */
export function notesPollMs(notes: LibraryNotes | undefined): number | false {
  return hasChanging(notes) ? NOTES_POLL_MS : false;
}

/**
 * Reads GET /api/v1/library/notes while signed in, and while the meta lists
 * the notes. A daemon without the route or the feature gives no query. The
 * query shares the key of the models, so every change of the list marks it
 * stale too. When an item that is still being written is gone, the list of
 * models is read again, so the finished model shows without a click.
 */
export function useLibraryNotes(): UseQueryResult<LibraryNotes> {
  const client = useApiClient();
  const state = useSessionState();
  const meta = useMeta();
  const queryClient = useQueryClient();
  const enabled = state.kind === "signedIn" && meta.data?.features.includes(NOTES_FEATURE) === true;
  return useQuery({
    queryKey: queryKeys.libraryNotes,
    queryFn: async ({ signal }) => {
      const before = queryClient.getQueryData<LibraryNotes>(queryKeys.libraryNotes);
      const next = await client.request<LibraryNotes>("GET", "/library/notes", { signal });
      if (hasChanging(before) && !hasChanging(next)) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.models, exact: true });
      }
      return next;
    },
    enabled,
    refetchInterval: (query) => notesPollMs(query.state.data),
  });
}
