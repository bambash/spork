// The Engines page as code: the queries of the engines and of the engine
// folders, the save of the folders, and the helpers of the engine cards.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  EngineFoldersFieldDirs,
  EngineStateFailed,
  EngineStateWorking,
  type EngineFolders,
  type EngineFoldersRequest,
  type EnginesResponse,
  type Model,
} from "../../api/types.gen";
import type { StringKey } from "../../strings";
import type { StatusTone } from "../../ui/Badge";

/** Returns the key of the sentence that says what an engine is for. */
export function purposeKey(id: string): StringKey {
  switch (id) {
    case "basalt":
      return "engines.purpose.basalt";
    case "llamacpp":
      return "engines.purpose.llamacpp";
    case "vllm":
      return "engines.purpose.vllm";
    case "fake":
      return "engines.purpose.fake";
    default:
      return "engines.purpose.other";
  }
}

/** Reports whether the page marks the engine as advanced: it suits users who know it. */
export function isAdvanced(id: string): boolean {
  return id === "vllm";
}

/** Returns the words and the tone of the state of a copy. */
export function stateLabel(state: string): { readonly key: StringKey; readonly tone: StatusTone } {
  switch (state) {
    case EngineStateWorking:
      return { key: "engines.state.working", tone: "good" };
    case EngineStateFailed:
      return { key: "engines.state.failed", tone: "failure" };
    default:
      return { key: "engines.state.notFound", tone: "neutral" };
  }
}

/** Returns the number of models that the engine would serve. */
export function modelCount(models: readonly Model[], engineId: string): number {
  return models.filter((model) => model.engine === engineId).length;
}

/** Returns the request that adds a folder at the end of the list. The typed path is trimmed. */
export function withEngineFolder(saved: EngineFolders, folder: string): EngineFoldersRequest {
  return { dirs: [...saved.dirs, folder.trim()] };
}

/** Returns the request that removes one folder, by its place in the list. */
export function withoutEngineFolder(saved: EngineFolders, index: number): EngineFoldersRequest {
  return { dirs: saved.dirs.filter((_, i) => i !== index) };
}

/** Reports whether a refusal of the save is about a folder of the list. */
export function isFolderRefusal(error: unknown): boolean {
  return error instanceof ApiError && error.detail["field"] === EngineFoldersFieldDirs;
}

/** Reads GET /api/v1/engines while signed in. Each read probes the engine folders. */
export function useEngines(): UseQueryResult<EnginesResponse> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.engines,
    queryFn: ({ signal }) => client.request<EnginesResponse>("GET", "/engines", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/** Reads GET /api/v1/settings/engines while signed in. */
export function useEngineFolders(): UseQueryResult<EngineFolders> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.engineFolders,
    queryFn: ({ signal }) => client.request<EngineFolders>("GET", "/settings/engines", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/**
 * PUT /api/v1/settings/engines. The answer replaces the folders in the cache,
 * and the engine list is read again: that read probes the new folders.
 */
export function useSaveEngineFolders(): UseMutationResult<EngineFolders, unknown, EngineFoldersRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: EngineFoldersRequest) => client.request<EngineFolders>("PUT", "/settings/engines", { body }),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.engineFolders, data);
      void queryClient.invalidateQueries({ queryKey: queryKeys.engines });
    },
  });
}
