// The releases of an engine and its install jobs, as the Engines page reads
// and starts them.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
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
  EngineStepDone,
  EngineStepFailed,
  EngineStepRunning,
  EngineStepSkipped,
  type Engine,
  type EngineInstall,
  type EngineInstallList,
  type EngineInstallRequest,
  type EngineRelease,
  type EngineReleases,
} from "../../api/types.gen";
import type { StringKey } from "../../strings";

/** The name of the install routes in the features of the meta. */
export const ENGINE_INSTALL_FEATURE = "engine_install";

/** The most other releases that the page offers. */
const MAX_OTHER_RELEASES = 5;

/** Reports whether Spork has a release channel for the engine. Only Basalt has one. */
export function hasChannel(engineId: string): boolean {
  return engineId === "basalt";
}

/** Returns the path of the routes of one engine, under /api/v1. */
function enginePath(engineId: string): string {
  return `/engines/${encodeURIComponent(engineId)}`;
}

/** Reads GET /api/v1/engines/{engine}/releases while signed in. The daemon answers from its cache and asks nobody. */
export function useEngineReleases(engineId: string): UseQueryResult<EngineReleases> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.engineReleases, engineId],
    queryFn: ({ signal }) => client.request<EngineReleases>("GET", `${enginePath(engineId)}/releases`, { signal }),
    enabled: state.kind === "signedIn",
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

/** Reads GET /api/v1/engines/{engine}/installs while signed in. The event stream says when it changes. */
export function useEngineInstalls(engineId: string): UseQueryResult<EngineInstallList> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.engineInstalls, engineId],
    queryFn: ({ signal }) => client.request<EngineInstallList>("GET", `${enginePath(engineId)}/installs`, { signal }),
    enabled: state.kind === "signedIn",
  });
}

/** POST /api/v1/engines/{engine}/installs. The list of the jobs is read again. */
export function useStartInstall(engineId: string): UseMutationResult<EngineInstall, unknown, EngineInstallRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: EngineInstallRequest) =>
      client.request<EngineInstall>("POST", `${enginePath(engineId)}/installs`, { body }),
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

/** Returns the newest release that can be installed: signed and not a pre-release. The list comes latest first. */
export function newestRelease(releases: readonly EngineRelease[]): EngineRelease | null {
  return releases.find((release) => release.signed && !release.prerelease) ?? null;
}

/** Returns the other releases that can be installed: signed, not installed, not the newest. At most five. */
export function otherReleases(releases: readonly EngineRelease[], newest: EngineRelease | null): EngineRelease[] {
  return releases
    .filter((release) => release.signed && !release.installed && release.version !== newest?.version)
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
