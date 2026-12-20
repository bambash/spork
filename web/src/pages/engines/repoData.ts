// The repository that an engine follows, as the Engines page reads and saves
// it, and the words of its trust and of the reasons why a release cannot be
// installed.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeEngineChannelNotFound,
  EngineReleaseBlockedNoArchive,
  EngineReleaseBlockedNoChecksum,
  EngineReleaseBlockedNotAccepted,
  EngineRepoAccepted,
  EngineRepositoryFieldRepo,
  EngineRepoVerified,
  type EngineRepository,
  type EngineRepositoryRequest,
} from "../../api/types.gen";
import type { StringKey, Translate } from "../../strings";
import type { StatusTone } from "../../ui/Badge";
import { isLocalRefusal } from "../settings/workbench";

/** The code of the config file for an address that is not HTTPS. The wire types do not carry the codes of the config file. */
const CODE_REPO_NOT_HTTPS = "repo_not_https";

/** Returns the path of the repository route of one engine, under /api/v1. */
function repositoryPath(engineId: string): string {
  return `/engines/${encodeURIComponent(engineId)}/repository`;
}

/** Reads GET /api/v1/engines/{engine}/repository while signed in. The daemon reads its config file and asks nobody. */
export function useEngineRepository(engineId: string): UseQueryResult<EngineRepository> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.engineRepository, engineId],
    queryFn: ({ signal }) => client.request<EngineRepository>("GET", repositoryPath(engineId), { signal }),
    enabled: state.kind === "signedIn",
  });
}

/**
 * PUT /api/v1/engines/{engine}/repository. The body replaces the repository
 * and the acceptance together. The answer replaces the repository in the
 * cache, and the releases are read again, because they come from the
 * repository. A refusal of another device reads the repository again.
 */
export function useSaveEngineRepository(
  engineId: string,
): UseMutationResult<EngineRepository, unknown, EngineRepositoryRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: EngineRepositoryRequest) =>
      client.request<EngineRepository>("PUT", repositoryPath(engineId), { body }),
    onSuccess: (data) => {
      queryClient.setQueryData([...queryKeys.engineRepository, engineId], data);
      void queryClient.invalidateQueries({ queryKey: [...queryKeys.engineReleases, engineId] });
    },
    onError: (error) => {
      if (isLocalRefusal(error)) {
        void queryClient.invalidateQueries({ queryKey: [...queryKeys.engineRepository, engineId] });
      }
    },
  });
}

/** Reports whether the daemon has no repository setting for the engine, such as the fake engine. */
export function hasNoRepository(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeEngineChannelNotFound;
}

/** Reports whether the engine follows its default repository. Forges do not tell upper and lower case apart. */
export function isDefaultRepository(repo: EngineRepository): boolean {
  return repo.effective !== "" && repo.effective.toLowerCase() === repo.default.toLowerCase();
}

/** Returns the words and the tone of the trust state of a repository. */
export function trustLabel(trust: string): { readonly key: StringKey; readonly tone: StatusTone } {
  switch (trust) {
    case EngineRepoVerified:
      return { key: "engines.repo.trust.verified", tone: "good" };
    case EngineRepoAccepted:
      return { key: "engines.repo.trust.accepted", tone: "caution" };
    default:
      return { key: "engines.repo.trust.notAccepted", tone: "neutral" };
  }
}

/** Returns the key of the sentence that says what the trust state of a repository means. */
export function trustTextKey(trust: string): StringKey {
  switch (trust) {
    case EngineRepoVerified:
      return "engines.repo.trust.verified.text";
    case EngineRepoAccepted:
      return "engines.repo.trust.accepted.text";
    default:
      return "engines.repo.trust.notAccepted.text";
  }
}

/** Returns the key of the reason why Spork cannot install a release. */
export function blockedKey(blocked: string): StringKey {
  switch (blocked) {
    case EngineReleaseBlockedNoArchive:
      return "engines.release.blocked.noArchive";
    case EngineReleaseBlockedNoChecksum:
      return "engines.release.blocked.noChecksum";
    case EngineReleaseBlockedNotAccepted:
      return "engines.release.blocked.notAccepted";
    default:
      return "engines.release.blocked.other";
  }
}

/**
 * Returns the text that shows under the repository field for a refusal of
 * the save, or undefined when the refusal is not about the field. An address
 * that is not HTTPS gets the words of the workbench. Any other refusal of the
 * field shows the daemon's message, which names the rule that the text
 * breaks and never repeats the text.
 */
export function fieldErrorOf(t: Translate, error: unknown): string | undefined {
  if (!(error instanceof ApiError) || error.detail["field"] !== EngineRepositoryFieldRepo) {
    return undefined;
  }
  return error.code === CODE_REPO_NOT_HTTPS ? t("engines.repo.error.notHttps") : error.message;
}
