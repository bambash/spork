// The Engines tab as code: the queries of the engines and of the engine
// folders, the save of the folders, and the helpers of the engine cards.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  EngineFoldersFieldDirs,
  EngineHealthDegraded,
  EngineHealthOK,
  EngineStateFailed,
  EngineStateWorking,
  type EngineDefaultRequest,
  type EngineFolders,
  type EngineFoldersRequest,
  type EngineInstallation,
  type EnginesResponse,
  type Model,
} from "../../api/types.gen";
import type { StringKey } from "../../strings";
import type { StatusTone } from "../../ui/Badge";
import { isDraft } from "../serve/fleet";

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

/** Returns the number of models that the engine would serve. A draft model does not load alone, so it does not count. */
export function modelCount(models: readonly Model[], engineId: string): number {
  return models.filter((model) => model.engine === engineId && !isDraft(model)).length;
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

/** Reads GET /api/v1/engines while signed in. A read probes only an engine folder that Spork has no record of yet. */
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
 * PUT /api/v1/settings/engines. The daemon probes each new folder and
 * refuses one that holds no engine. The answer replaces the folders in the
 * cache, and the engine list is read again.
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

/** The name of the routes of the engine copies in the features of the meta. */
export const ENGINE_COPIES_FEATURE = "engine_copies";

/** Names one copy of one engine for the routes of the copies. */
export interface CopyRef {
  readonly engineId: string;
  readonly copyId: string;
}

/** Returns the words and the tone of the health of a copy. */
export function healthLabel(health: string): { readonly key: StringKey; readonly tone: StatusTone } {
  switch (health) {
    case EngineHealthOK:
      return { key: "engines.copy.health.ok", tone: "good" };
    case EngineHealthDegraded:
      return { key: "engines.copy.health.degraded", tone: "caution" };
    default:
      return { key: "engines.copy.health.broken", tone: "failure" };
  }
}

/** Reports whether a copy can run at its last check. A health that this page does not know counts as one that cannot run. */
export function canRun(copy: EngineInstallation): boolean {
  return copy.health === EngineHealthOK || copy.health === EngineHealthDegraded;
}

/**
 * Reports whether the daemon refuses to remove the copy because a start uses it: a copy that Spork installed, that is
 * the default and that can run (D1642). The daemon holds the rule. This only keeps a button that cannot work off the page.
 */
export function keptAsDefault(copy: EngineInstallation): boolean {
  return !copy.adopted && copy.default && canRun(copy);
}

/** Returns the path of the routes of one copy, under /api/v1. */
function copyPath({ engineId, copyId }: CopyRef): string {
  return `/engines/${encodeURIComponent(engineId)}/installations/${encodeURIComponent(copyId)}`;
}

/** POST /api/v1/engines/{engine}/default. The engine list is read again. */
export function useMakeDefault(): UseMutationResult<void, unknown, CopyRef> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ engineId, copyId }: CopyRef) => {
      const body: EngineDefaultRequest = { id: copyId };
      return client.request<void>("POST", `/engines/${encodeURIComponent(engineId)}/default`, { body });
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.engines });
    },
  });
}

/**
 * POST /api/v1/engines/{engine}/installations/{id}/check. The daemon answers
 * when the probe ends, so the request can take some seconds. The engine list
 * is read again.
 */
export function useCheckCopy(): UseMutationResult<EngineInstallation, unknown, CopyRef> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (ref: CopyRef) => client.request<EngineInstallation>("POST", `${copyPath(ref)}/check`),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.engines });
    },
  });
}

/**
 * DELETE /api/v1/engines/{engine}/installations/{id}. The folder of the copy
 * leaves the engine folders, and the daemon deletes it when Spork installed
 * the copy. The engines, the folders and the releases are read again: the
 * release list says which releases are installed.
 */
export function useRemoveCopy(): UseMutationResult<void, unknown, CopyRef> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (ref: CopyRef) => client.request<void>("DELETE", copyPath(ref)),
    onSettled: (_data, _error, { engineId }) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.engines });
      void queryClient.invalidateQueries({ queryKey: queryKeys.engineFolders });
      void queryClient.invalidateQueries({ queryKey: [...queryKeys.engineReleases, engineId] });
    },
  });
}
