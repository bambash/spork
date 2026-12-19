// The state of the fleet as the pages read it: the queries of the models, the
// instances and the engine log, the two changes (load and unload), and the
// rules that decide what a page shows of an instance.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeNotAvailable,
  FailureStopFailed,
  InstanceLoading,
  InstanceLogLinesParameter,
  InstanceQueued,
  InstanceReady,
  InstanceStarting,
  InstanceStopped,
  InstanceStopping,
  type FleetResponse,
  type Instance,
  type InstanceLogResponse,
  type ModelsResponse,
  type StartInstanceRequest,
} from "../../api/types.gen";

/** The number of lines of the engine log that a page asks for. */
export const LOG_LINES = 40;

// The states in which an instance holds the engine.
const ACTIVE: readonly string[] = [
  InstanceQueued,
  InstanceStarting,
  InstanceLoading,
  InstanceReady,
  InstanceStopping,
];

/** The states in which an instance holds the engine: it hangs on the pass and blocks another load. */
export function isActive(instance: Instance): boolean {
  return ACTIVE.includes(instance.state);
}

/** The instance that Serve shows: the newest, unless it ended cleanly. */
export function currentInstance(instances: readonly Instance[]): Instance | null {
  const newest = instances[0];
  if (!newest) {
    return null;
  }
  if (newest.state === InstanceStopped && newest.failure === null) {
    return null;
  }
  return newest;
}

/** The first instance in the state ready, or null. */
export function readyInstance(instances: readonly Instance[]): Instance | null {
  return instances.find((instance) => instance.state === InstanceReady) ?? null;
}

/** The first active instance that is not ready, or null: a load the Chat page can wait for. */
export function loadingInstance(instances: readonly Instance[]): Instance | null {
  return (
    instances.find(
      (instance) =>
        instance.state === InstanceQueued || instance.state === InstanceStarting || instance.state === InstanceLoading,
    ) ?? null
  );
}

/** Reports whether the error is the answer of a daemon without the service of the route. */
export function isNotAvailable(error: unknown): boolean {
  return error instanceof ApiError && error.status === 503 && error.code === CodeNotAvailable;
}

/** Reports whether an unload of the instance is possible now. */
export function canUnload(instance: Instance): boolean {
  switch (instance.state) {
    case InstanceQueued:
    case InstanceStarting:
    case InstanceLoading:
    case InstanceReady:
    case InstanceStopping:
      return true;
    case InstanceStopped:
      return instance.failure?.code === FailureStopFailed;
    default:
      return false;
  }
}

/** Reads GET /api/v1/models while signed in. */
export function useModels(): UseQueryResult<ModelsResponse> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.models,
    queryFn: ({ signal }) => client.request<ModelsResponse>("GET", "/models", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/** Reads GET /api/v1/fleet while signed in. */
export function useFleet(): UseQueryResult<FleetResponse> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.fleet,
    queryFn: ({ signal }) => client.request<FleetResponse>("GET", "/fleet", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/** Reads the last lines of the log of an instance while signed in and while id is not null. */
export function useInstanceLog(id: string | null): UseQueryResult<InstanceLogResponse> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.fleetLog, id ?? ""],
    queryFn: ({ signal }) =>
      client.request<InstanceLogResponse>("GET", `/fleet/instances/${encodeURIComponent(id ?? "")}/log`, {
        signal,
        query: { [InstanceLogLinesParameter]: String(LOG_LINES) },
      }),
    enabled: state.kind === "signedIn" && id !== null,
  });
}

/** POST /api/v1/fleet/instances. The variable is the model ID. */
export function useLoadModel(): UseMutationResult<Instance, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (model: string) =>
      client.request<Instance>("POST", "/fleet/instances", {
        body: { model } satisfies Pick<StartInstanceRequest, "model">,
      }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.fleet }),
  });
}

/** DELETE /api/v1/fleet/instances/{id}. The variable is the instance ID. */
export function useUnloadInstance(): UseMutationResult<Instance, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => client.request<Instance>("DELETE", `/fleet/instances/${encodeURIComponent(id)}`),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.fleet }),
  });
}
