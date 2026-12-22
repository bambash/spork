// The releases of an engine and its install jobs, as the Engines tab reads
// and starts them.

import { notifyManager, useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";
import { useCallback, useSyncExternalStore } from "react";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeEngineInstallUnconfirmed,
  CodeEngineRepositoryChanged,
  EngineInstallCancelled,
  EngineInstallDone,
  EngineInstallRunning,
  EngineInstallStepDoctor,
  EngineInstallStepDownload,
  EngineInstallStepEnvironment,
  EngineInstallStepLibraries,
  EngineInstallStepMakeDefault,
  EngineInstallStepPlace,
  EngineInstallStepPreflight,
  EngineInstallStepRegister,
  EngineInstallStepRelease,
  EngineInstallStepUnpack,
  EngineInstallStepUV,
  EngineReleaseBlockedNotAccepted,
  EngineStepDone,
  EngineStepFailed,
  EngineStepRunning,
  EngineStepSkipped,
  InstallFailureRequirementsRefused,
  type Engine,
  type EngineInstall,
  type EngineInstallList,
  type EngineInstallRequest,
  type EngineRelease,
  type EngineReleases,
  type EngineRepository,
} from "../../api/types.gen";
import type { StringKey } from "../../strings";
import { notInstalledHere, useEngineRepository } from "./repoData";

/** The name of the install routes in the features of the meta. */
export const ENGINE_INSTALL_FEATURE = "engine_install";

/** The most other releases that the page offers. */
const MAX_OTHER_RELEASES = 5;

/** Returns the path of the routes of one engine, under /api/v1. */
function enginePath(engineId: string): string {
  return `/engines/${encodeURIComponent(engineId)}`;
}

/**
 * Reports whether the repository answer says that the daemon has a channel for the engine. Without the answer, nothing is asked:
 * a daemon without a channel answers 404 to the releases and the installs.
 */
function hasChannel(repo: EngineRepository | undefined): boolean {
  return repo?.has_channel === true;
}

/**
 * Reads GET /api/v1/engines/{engine}/releases while signed in. The daemon answers from its cache and asks nobody.
 * A caller that shows no releases passes false, so the page does not ask for them. The read waits until the
 * repository answers that the engine has a channel: an engine without one has no releases to read.
 */
export function useEngineReleases(engineId: string, enabled = true): UseQueryResult<EngineReleases> {
  const client = useApiClient();
  const state = useSessionState();
  const repo = useEngineRepository(engineId, enabled);
  return useQuery({
    queryKey: [...queryKeys.engineReleases, engineId],
    queryFn: ({ signal }) => client.request<EngineReleases>("GET", `${enginePath(engineId)}/releases`, { signal }),
    enabled: enabled && state.kind === "signedIn" && hasChannel(repo.data),
    // A window that gets focus reads the cache again: the repository may have changed elsewhere.
    refetchOnWindowFocus: "always",
  });
}

/** GET /api/v1/engines/{engine}/releases?refresh=true: the daemon asks the publisher. The answer replaces the list in the cache. */
export function useCheckReleases(engineId: string): UseMutationResult<EngineReleases, unknown, void> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      client.request<EngineReleases>("GET", `${enginePath(engineId)}/releases`, { query: { refresh: "true" } }),
    onSuccess: (data) => {
      queryClient.setQueryData([...queryKeys.engineReleases, engineId], data);
    },
  });
}

/** Reads GET /api/v1/engines/{engine}/installs while signed in. The event stream says when it changes. The read waits for the repository answer that the engine has a channel. */
export function useEngineInstalls(engineId: string, enabled = true): UseQueryResult<EngineInstallList> {
  const client = useApiClient();
  const state = useSessionState();
  const repo = useEngineRepository(engineId, enabled);
  return useQuery({
    queryKey: [...queryKeys.engineInstalls, engineId],
    queryFn: ({ signal }) => client.request<EngineInstallList>("GET", `${enginePath(engineId)}/installs`, { signal }),
    enabled: enabled && state.kind === "signedIn" && hasChannel(repo.data),
  });
}

/**
 * Reports whether the repository, the releases and the installs of every
 * given engine have answered or failed. It only looks at the cache and asks
 * for nothing: the rows and the card make the reads. A read that is absent or
 * pending holds the report, so nothing settles before it was asked and
 * answered. The releases and the installs of an engine are read only after its
 * repository answers that it has a channel. So an engine whose repository
 * answers no channel, or whose repository read failed, has no read of those
 * two kinds to wait for: the repository answer settles it. A found copy
 * without a channel keeps its row, and its row makes no such read.
 */
export function useEngineReadsAnswered(engineIds: readonly string[]): boolean {
  const queryClient = useQueryClient();
  const cache = queryClient.getQueryCache();
  // The batch puts this change in the same render as the rows that show the read.
  const subscribe = useCallback((onChange: () => void) => cache.subscribe(notifyManager.batchCalls(onChange)), [cache]);
  return useSyncExternalStore(subscribe, () =>
    engineIds.every((id) => {
      const status = (key: readonly string[]): string | undefined => queryClient.getQueryState([...key, id])?.status;
      // A read that answered once counts as answered, also while a new read of it is out: its status goes back to pending.
      const answered = (key: readonly string[]): boolean => {
        const state = queryClient.getQueryState([...key, id]);
        return (
          state !== undefined &&
          (state.status === "success" || state.status === "error" || state.dataUpdatedAt > 0 || state.errorUpdatedAt > 0)
        );
      };
      if (!answered(queryKeys.engineRepository)) {
        return false;
      }
      // A disabled read of the releases and the installs never answers: it is not waited for.
      if (status(queryKeys.engineRepository) === "error") {
        return true;
      }
      return (
        notInstalledHere(queryClient.getQueryData<EngineRepository>([...queryKeys.engineRepository, id])) ||
        (answered(queryKeys.engineReleases) && answered(queryKeys.engineInstalls))
      );
    }),
  );
}

/**
 * What a start of an install sends. The repository is required: it is the
 * one that the page showed, and the daemon refuses the start when another
 * one is in effect.
 */
export type InstallStart = EngineInstallRequest & { readonly repository: string };

/** POST /api/v1/engines/{engine}/installs. The list of the jobs is read again. */
export function useStartInstall(engineId: string): UseMutationResult<EngineInstall, unknown, InstallStart> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: InstallStart) =>
      client.request<EngineInstall>("POST", `${enginePath(engineId)}/installs`, { body }),
    onError: (error) => {
      // A refusal for a missing confirmation means the page held stale facts: the next read brings the current ones.
      if (error instanceof ApiError && error.code === CodeEngineInstallUnconfirmed) {
        void queryClient.invalidateQueries({ queryKey: [...queryKeys.engineReleases, engineId] });
      }
      // A repository that changed since the page read it: the page reads the repository and its releases again.
      // Nothing installs until the owner clicks again.
      if (error instanceof ApiError && error.code === CodeEngineRepositoryChanged) {
        void queryClient.invalidateQueries({ queryKey: [...queryKeys.engineRepository, engineId] });
        void queryClient.invalidateQueries({ queryKey: [...queryKeys.engineReleases, engineId] });
      }
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: [...queryKeys.engineInstalls, engineId] });
    },
  });
}

/** DELETE /api/v1/engines/{engine}/installs/{job}. The list of the jobs is read again. */
export function useCancelInstall(engineId: string): UseMutationResult<EngineInstall, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (jobId: string) =>
      client.request<EngineInstall>("DELETE", `${enginePath(engineId)}/installs/${encodeURIComponent(jobId)}`),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: [...queryKeys.engineInstalls, engineId] });
    },
  });
}

/**
 * Reports whether the page offers an install button for a release. A release
 * with an empty checksum label cannot be installed, whatever the daemon says
 * about the rest.
 */
export function releaseInstallable(release: EngineRelease): boolean {
  return release.installable && release.checksum !== "";
}

/** Reports whether the page offers a release first: Spork can install it now, or once the repository is accepted. */
function isOffered(release: EngineRelease): boolean {
  return release.installable || release.blocked === EngineReleaseBlockedNotAccepted;
}

/**
 * Returns the release that the page offers first: the release that the
 * daemon names as the latest, or else the first release that is not a
 * pre-release and that Spork can install now or once the repository is
 * accepted. The list comes latest first.
 */
export function newestRelease(answer: EngineReleases): EngineRelease | null {
  if (answer.latest !== "") {
    const named = answer.releases.find((release) => release.version === answer.latest);
    if (named !== undefined) {
      return named;
    }
  }
  return answer.releases.find((release) => !release.prerelease && isOffered(release)) ?? null;
}

/**
 * Returns the other releases: not installed and not the newest, at most
 * five. A release that Spork cannot install stays in the list, so the page
 * can say why.
 */
export function otherReleases(releases: readonly EngineRelease[], newest: EngineRelease | null): EngineRelease[] {
  return releases
    .filter((release) => !release.installed && release.version !== newest?.version)
    .slice(0, MAX_OTHER_RELEASES);
}

/** What the button of a release does. */
export interface InstallPlan {
  /** "update" installs and makes the copy the default; "install" only installs. */
  readonly kind: "update" | "install";
  readonly request: EngineInstallRequest;
}

/**
 * Returns what the button of a release does. The newest release, when it is
 * newer than an existing default copy, is an update: one click installs it
 * and makes it the default. Any other release is a plain install.
 */
export function installPlan(engine: Engine, release: EngineRelease, isNewest: boolean): InstallPlan {
  const hasDefault = engine.installations.some((copy) => copy.default);
  if (isNewest && hasDefault && release.newer) {
    return { kind: "update", request: { version: release.version, make_default: true } };
  }
  return { kind: "install", request: { version: release.version, make_default: false } };
}

/** Returns the job that runs now, or null. */
export function currentInstall(installs: readonly EngineInstall[]): EngineInstall | null {
  return installs.find((job) => job.state === EngineInstallRunning) ?? null;
}

/** Returns the job that ended last, or null. The list comes oldest first. */
export function lastEnded(installs: readonly EngineInstall[]): EngineInstall | null {
  const ended = installs.filter((job) => job.state !== EngineInstallRunning);
  return ended[ended.length - 1] ?? null;
}

/** Reports whether a job ended well. */
export function isDone(job: EngineInstall): boolean {
  return job.state === EngineInstallDone;
}

/** Reports whether a job was cancelled. */
export function isCancelled(job: EngineInstall): boolean {
  return job.state === EngineInstallCancelled;
}

/** Returns the key of the label of a step. */
export function stepKey(name: string): StringKey {
  switch (name) {
    case EngineInstallStepRelease:
      return "engines.install.step.release";
    case EngineInstallStepPreflight:
      return "engines.install.step.preflight";
    case EngineInstallStepDownload:
      return "engines.install.step.download";
    case EngineInstallStepUnpack:
      return "engines.install.step.unpack";
    case EngineInstallStepLibraries:
      return "engines.install.step.libraries";
    case EngineInstallStepUV:
      return "engines.install.step.uv";
    case EngineInstallStepPlace:
      return "engines.install.step.place";
    case EngineInstallStepEnvironment:
      return "engines.install.step.environment";
    case EngineInstallStepDoctor:
      return "engines.install.step.doctor";
    case EngineInstallStepRegister:
      return "engines.install.step.register";
    case EngineInstallStepMakeDefault:
      return "engines.install.step.makeDefault";
    default:
      return "engines.install.step.other";
  }
}

/** Returns the key of the state of a step. */
export function stepStateKey(state: string): StringKey {
  switch (state) {
    case EngineStepRunning:
      return "engines.install.stepState.running";
    case EngineStepDone:
      return "engines.install.stepState.done";
    case EngineStepFailed:
      return "engines.install.stepState.failed";
    case EngineStepSkipped:
      return "engines.install.stepState.skipped";
    default:
      return "engines.install.stepState.waiting";
  }
}

/** Returns the key of the plain text of a refusal or a failure code, or null when the daemon's own message shows. */
export function failureKey(code: string): StringKey | null {
  switch (code) {
    case CodeEngineInstallUnconfirmed:
      return "engines.install.failure.engine_install_unconfirmed";
    case CodeEngineRepositoryChanged:
      return "engines.install.failure.repository_changed";
    case InstallFailureRequirementsRefused:
      return "engines.install.failure.requirements_refused";
    default:
      return null;
  }
}

/** Reports whether the check at the end of a job was skipped, which is a note and not a failure. */
export function checkSkipped(job: EngineInstall): boolean {
  return job.steps.some((step) => step.name === EngineInstallStepDoctor && step.state === EngineStepSkipped);
}
