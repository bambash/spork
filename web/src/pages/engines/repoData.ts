// The repository that an engine follows, as the Engines tab reads and saves
// it, and the words of its trust and of the reasons why a release cannot be
// installed.

import {
  queryOptions,
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";

import type { ApiClient } from "../../api/client";
import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeEngineChannelNotFound,
  EngineChecksumForge,
  EngineChecksumPublisher,
  EngineChecksumSigned,
  EngineReleaseBlockedNoArchive,
  EngineReleaseBlockedNoChecksum,
  EngineReleaseBlockedNotAccepted,
  EngineRepoAccepted,
  EngineRepositoryFieldRepo,
  EngineRepoVerified,
  type EngineChannelChoice,
  type EngineRepository,
  type EngineRepositoryRequest,
  type EngineRelease,
} from "../../api/types.gen";
import type { StringKey, Translate } from "../../strings";
import type { StatusTone } from "../../ui/Badge";
import { isLocalRefusal } from "../settings/workbench";

/** The code of the config file for an address that is not HTTPS. The wire types do not carry the codes of the config file. */
const CODE_REPO_NOT_HTTPS = "repo_not_https";

/** The IDs of the two builds of llama.cpp. Spork sets them; the wire types carry no constants for them. */
const SOURCE_UPSTREAM = "upstream";
const SOURCE_UNSLOTH = "unsloth";

/** Returns the key of the choice of a build, which names the build and its repository. An ID that Spork does not know has no key. */
export function sourceChoiceKey(id: string): StringKey | undefined {
  switch (id) {
    case SOURCE_UPSTREAM:
      return "engines.repo.source.upstream";
    case SOURCE_UNSLOTH:
      return "engines.repo.source.unsloth";
    default:
      return undefined;
  }
}

/** Returns the key of the name of a build, such as "Upstream". An ID that Spork does not know has no key. */
export function sourceNameKey(id: string): StringKey | undefined {
  switch (id) {
    case SOURCE_UPSTREAM:
      return "engines.source.upstream";
    case SOURCE_UNSLOTH:
      return "engines.source.unsloth";
    default:
      return undefined;
  }
}

/** Returns the label of a choice of build. A choice that Spork does not know shows its repository only. */
export function sourceChoiceLabel(t: Translate, choice: EngineChannelChoice): string {
  const key = sourceChoiceKey(choice.id);
  return key === undefined ? choice.repository : t(key, { repository: choice.repository });
}

/**
 * Returns the ID of the build that the form names, or "" when no listed
 * build has that repository. Empty text names the default repository, unless
 * a saved problem leaves the form empty: then no build is marked.
 */
export function chosenSource(repo: EngineRepository, typed: string): string {
  const text = typed.trim();
  if (text === "" && repo.problem !== "") {
    return "";
  }
  const name = (text === "" ? repo.default : text).toLowerCase();
  return repo.channels.find((choice) => choice.repository.toLowerCase() === name)?.id ?? "";
}

/**
 * Returns the key of the sentence that says where the checksum of a release
 * comes from. A signed release keeps the words of its own confirmation, so it
 * has none here. A label that this page does not know gets one plain line,
 * and an empty label has none, because the release cannot be installed.
 */
export function checksumKey(checksum: string): StringKey | undefined {
  switch (checksum) {
    case EngineChecksumForge:
      return "engines.release.checksum.forgeDigest";
    case EngineChecksumPublisher:
      return "engines.release.checksum.publisher";
    case EngineChecksumSigned:
    case "":
      return undefined;
    default:
      return "engines.release.checksum.other";
  }
}

/** Returns the key of the reason why Spork cannot install a release that the page shows. An empty checksum label is a reason of its own. */
export function unavailableKey(release: EngineRelease): StringKey {
  if (release.blocked !== "") {
    return blockedKey(release.blocked);
  }
  return release.checksum === "" ? "engines.release.blocked.noChecksum" : "engines.release.blocked.other";
}

/** Returns the path of the repository route of one engine, under /api/v1. */
function repositoryPath(engineId: string): string {
  return `/engines/${encodeURIComponent(engineId)}/repository`;
}

/** The one description of the read, so the hook of one engine and the hook of several share the cache. */
function repositoryQuery(client: ApiClient, engineId: string, enabled: boolean) {
  return queryOptions({
    queryKey: [...queryKeys.engineRepository, engineId],
    queryFn: ({ signal }) => client.request<EngineRepository>("GET", repositoryPath(engineId), { signal }),
    enabled,
    // A window that gets focus reads the saved repository again: it may have changed on another device.
    refetchOnWindowFocus: "always",
  });
}

/** Reads GET /api/v1/engines/{engine}/repository while signed in. The daemon reads its config file and asks nobody. */
export function useEngineRepository(engineId: string, enabled = true): UseQueryResult<EngineRepository> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery(repositoryQuery(client, engineId, enabled && state.kind === "signedIn"));
}

/**
 * Reports whether the engine has releases to offer: its repository has a
 * channel, and the repository has no problem. A problem hides the releases,
 * and the page shows the problem instead.
 */
export function offersReleases(repo: EngineRepository | undefined): boolean {
  return repo !== undefined && repo.has_channel && repo.problem === "";
}

/**
 * Returns the IDs of the engines that have releases to offer. A read that is
 * out or has failed leaves its engine out.
 */
export function useReleaseChannels(engineIds: readonly string[]): ReadonlySet<string> {
  const client = useApiClient();
  const state = useSessionState();
  const reads = useQueries({
    queries: engineIds.map((id) => repositoryQuery(client, id, state.kind === "signedIn")),
  });
  return new Set(engineIds.filter((_, index) => offersReleases(reads[index]?.data)));
}

/** Reports whether the daemon has answered that it cannot install the engine on its system. A repository that is not read yet reports false. */
export function notInstalledHere(repo: EngineRepository | undefined): boolean {
  return repo !== undefined && !repo.has_channel;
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
