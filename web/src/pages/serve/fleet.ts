// The state of the fleet as the pages read it: the queries of the models, the
// instances and the engine log, the two changes (load and unload), and the
// rules that decide what a page shows of an instance.

import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeNotAvailable,
  CodeRecipeNotFound,
  FailureLeftRunning,
  InstanceFailed,
  InstanceLoading,
  InstanceLogLinesParameter,
  InstanceQueued,
  InstanceReady,
  InstanceStarting,
  InstanceStopped,
  InstanceStopping,
  ModelKindDraft,
  ModelKindModel,
  ModelKindOther,
  StartReasonOnDemand,
  StartReasonSwapFailed,
  type FleetPolicy,
  type FleetResponse,
  type Instance,
  type InstanceLogResponse,
  type Model,
  type ModelFacts,
  type ModelFactsRequest,
  type ModelSettingsRequest,
  type ModelSettingsResponse,
  type ModelsResponse,
  type ProposalRequest,
  type RecipeRequest,
  type StartInstanceRequest,
} from "../../api/types.gen";
import { FIT_LIST_KEY, FIT_MODEL_KEY } from "./fit";
import type { StartOptions } from "./settings";

/**
 * A change of the launch settings of a model makes its verdicts and the list
 * of labels out of date: the form may send the same options, with other values
 * saved. The page asks again for each verdict that is still in use.
 */
function invalidateFit(queryClient: QueryClient, model: string): void {
  void queryClient.invalidateQueries({ queryKey: [FIT_MODEL_KEY, model] });
  void queryClient.invalidateQueries({ queryKey: [FIT_LIST_KEY] });
}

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

/**
 * Reports whether the model is a draft model for speculative decoding. A draft
 * runs only beside another model, so no page offers it for a load. A model
 * without a kind, from an older daemon or a fixture, is not a draft.
 */
export function isDraft(model: Pick<Model, "kind">): boolean {
  return model.kind === ModelKindDraft;
}

/**
 * Reports whether the model is a GGUF file of a type that Spork does not know.
 * No page offers it for a load.
 */
export function isOther(model: Pick<Model, "kind">): boolean {
  return model.kind === ModelKindOther;
}

/**
 * Reports whether the model can load alone. A model without a kind, from an
 * older daemon or a fixture, can.
 */
export function canLoad(model: Pick<Model, "kind">): boolean {
  return model.kind === undefined || model.kind === "" || model.kind === ModelKindModel;
}

/**
 * Returns the models that can load alone, in their order. It leaves out the
 * drafts and the files of an unknown type.
 */
export function withoutDrafts(models: readonly Model[]): Model[] {
  return models.filter(canLoad);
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

/** The instances whose engine process Spork left running. Such a process can still hold memory, also while another model runs. */
export function leftRunning(instances: readonly Instance[]): Instance[] {
  return instances.filter(
    (instance) => instance.state === InstanceStopped && instance.failure?.code === FailureLeftRunning,
  );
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

/**
 * The instance whose unload is not confirmed, or null. The field is set on the
 * instance itself, so the instance counts in any state and at any place in the list.
 */
export function unconfirmedOf(instances: readonly Instance[]): Instance | null {
  return instances.find((instance) => instance.stop_unconfirmed !== undefined) ?? null;
}

/** Reports whether an unload of the instance is possible now. */
export function canUnload(instance: Instance): boolean {
  // A stop that Spork cannot confirm is retried by Unload, in any state the instance has.
  if (instance.stop_unconfirmed !== undefined) {
    return true;
  }
  switch (instance.state) {
    case InstanceQueued:
    case InstanceStarting:
    case InstanceLoading:
    case InstanceReady:
    case InstanceStopping:
      return true;
    default:
      return false;
  }
}

/** Reads GET /api/v1/models while signed in and while enabled. A page that needs the list only in some states passes false in the others. */
export function useModels(enabled = true): UseQueryResult<ModelsResponse> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.models,
    queryFn: ({ signal }) => client.request<ModelsResponse>("GET", "/models", { signal }),
    enabled: state.kind === "signedIn" && enabled,
  });
}

/** Reads GET /api/v1/models/{id}/settings while signed in and while id is not null. The first read for an engine waits for the daemon to find its copy. */
export function useModelSettings(id: string | null): UseQueryResult<ModelSettingsResponse> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.modelSettings, id ?? ""],
    queryFn: ({ signal }) =>
      client.request<ModelSettingsResponse>("GET", `/models/${encodeURIComponent(id ?? "")}/settings`, { signal }),
    enabled: state.kind === "signedIn" && id !== null,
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

/** The variables of a load: the model ID, and the launch settings that differ from the defaults. */
export interface LoadRequest {
  readonly model: string;
  readonly options?: StartOptions;
}

/** POST /api/v1/fleet/instances. A load without options sends the model alone. */
export function useLoadModel(): UseMutationResult<Instance, unknown, LoadRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ model, options }: LoadRequest) =>
      client.request<Instance>("POST", "/fleet/instances", {
        body: (options === undefined ? { model } : { model, options }) satisfies Partial<StartInstanceRequest>,
      }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.fleet }),
  });
}

/** The variables of a save of the launch settings of a model. */
export interface SaveSettingsRequest {
  readonly model: string;
  readonly options: StartOptions;
}

/** PUT /api/v1/models/{id}/settings. The answer replaces the settings of the model in the cache. */
export function useSaveModelSettings(): UseMutationResult<ModelSettingsResponse, unknown, SaveSettingsRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ model, options }: SaveSettingsRequest) =>
      client.request<ModelSettingsResponse>("PUT", `/models/${encodeURIComponent(model)}/settings`, {
        body: { options } satisfies ModelSettingsRequest,
      }),
    onSuccess: (answer) => {
      queryClient.setQueryData([...queryKeys.modelSettings, answer.model], answer);
      // A saved context changes the context that the model list states.
      void queryClient.invalidateQueries({ queryKey: [...queryKeys.modelFacts, answer.model] });
      invalidateFit(queryClient, answer.model);
    },
  });
}

/** DELETE /api/v1/models/{id}/settings. The variable is the model ID. The answer replaces the settings of the model in the cache. */
export function useClearModelSettings(): UseMutationResult<ModelSettingsResponse, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (model: string) =>
      client.request<ModelSettingsResponse>("DELETE", `/models/${encodeURIComponent(model)}/settings`),
    onSuccess: (answer) => {
      queryClient.setQueryData([...queryKeys.modelSettings, answer.model], answer);
      // A saved context changes the context that the model list states.
      void queryClient.invalidateQueries({ queryKey: [...queryKeys.modelFacts, answer.model] });
      invalidateFit(queryClient, answer.model);
    },
  });
}

/** The variables of a save or a delete of a recipe of a model. */
export interface RecipeChange {
  readonly model: string;
  readonly name: string;
}

/** The variables of a save of a recipe: its name and its launch settings. */
export interface SaveRecipeRequest extends RecipeChange {
  readonly options: StartOptions;
}

/**
 * PUT /api/v1/models/{id}/recipes/{name}. The answer replaces the settings of the model in the cache.
 * A recipe changes no label, so no verdict of the fit goes out of date.
 */
export function useSaveRecipe(): UseMutationResult<ModelSettingsResponse, unknown, SaveRecipeRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ model, name, options }: SaveRecipeRequest) =>
      client.request<ModelSettingsResponse>(
        "PUT",
        `/models/${encodeURIComponent(model)}/recipes/${encodeURIComponent(name)}`,
        { body: { options } satisfies RecipeRequest },
      ),
    onSuccess: (answer) => queryClient.setQueryData([...queryKeys.modelSettings, answer.model], answer),
  });
}

/** Reports whether a delete failed because the model has no recipe with the name: another tab or program deleted it. */
export function isRecipeGone(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeRecipeNotFound;
}

/**
 * DELETE /api/v1/models/{id}/recipes/{name}. The answer replaces the settings of the model in the cache.
 * A recipe that is gone already leaves the cache too, and the settings are read again.
 */
export function useDeleteRecipe(): UseMutationResult<ModelSettingsResponse, unknown, RecipeChange> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ model, name }: RecipeChange) =>
      client.request<ModelSettingsResponse>(
        "DELETE",
        `/models/${encodeURIComponent(model)}/recipes/${encodeURIComponent(name)}`,
      ),
    onSuccess: (answer) => queryClient.setQueryData([...queryKeys.modelSettings, answer.model], answer),
    onError: (error, { model, name }) => {
      if (!isRecipeGone(error)) {
        return;
      }
      // The daemon has no such recipe, so the row goes now, also when the read below fails.
      const key = [...queryKeys.modelSettings, model];
      queryClient.setQueryData<ModelSettingsResponse>(key, (old) =>
        old === undefined ? old : { ...old, recipes: (old.recipes ?? []).filter((recipe) => recipe.name !== name) },
      );
      // The other tab may have changed more than this recipe.
      void queryClient.invalidateQueries({ queryKey: key });
    },
  });
}

/** The variables of a change of the choice about the proposal of a model. */
export interface ProposalChoice {
  readonly model: string;
  readonly ignored: boolean;
}

/** PUT /api/v1/models/{id}/settings/proposal. The answer replaces the settings of the model in the cache. */
export function useIgnoreProposal(): UseMutationResult<ModelSettingsResponse, unknown, ProposalChoice> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ model, ignored }: ProposalChoice) =>
      client.request<ModelSettingsResponse>("PUT", `/models/${encodeURIComponent(model)}/settings/proposal`, {
        body: { ignored } satisfies ProposalRequest,
      }),
    onSuccess: (answer) => {
      queryClient.setQueryData([...queryKeys.modelSettings, answer.model], answer);
      invalidateFit(queryClient, answer.model);
    },
  });
}

/** Reads GET /api/v1/models/{id}/facts while signed in and while id is not null. The daemon probes no engine copy for it. */
export function useModelFacts(id: string | null): UseQueryResult<ModelFacts> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [...queryKeys.modelFacts, id ?? ""],
    queryFn: ({ signal }) =>
      client.request<ModelFacts>("GET", `/models/${encodeURIComponent(id ?? "")}/facts`, { signal }),
    enabled: state.kind === "signedIn" && id !== null,
  });
}

/** The variables of a save of the facts of a model. */
export interface SaveFactsRequest {
  readonly model: string;
  readonly facts: ModelFactsRequest;
}

/** PUT /api/v1/models/{id}/facts. The answer replaces the facts of the model in the cache. */
export function useSaveModelFacts(): UseMutationResult<ModelFacts, unknown, SaveFactsRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ model, facts }: SaveFactsRequest) =>
      client.request<ModelFacts>("PUT", `/models/${encodeURIComponent(model)}/facts`, {
        body: facts satisfies ModelFactsRequest,
      }),
    onSuccess: (answer) => queryClient.setQueryData([...queryKeys.modelFacts, answer.model], answer),
  });
}

/** DELETE /api/v1/models/{id}/facts. The variable is the model ID. The answer replaces the facts of the model in the cache. */
export function useClearModelFacts(): UseMutationResult<ModelFacts, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (model: string) => client.request<ModelFacts>("DELETE", `/models/${encodeURIComponent(model)}/facts`),
    onSuccess: (answer) => queryClient.setQueryData([...queryKeys.modelFacts, answer.model], answer),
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

/** Reads GET /api/v1/fleet/policy while signed in. */
export function useFleetPolicy(): UseQueryResult<FleetPolicy> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.fleetPolicy,
    queryFn: ({ signal }) => client.request<FleetPolicy>("GET", "/fleet/policy", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/** PUT /api/v1/fleet/policy. The variable is the whole policy; the answer is the policy as the daemon keeps it. */
export function useSetFleetPolicy(): UseMutationResult<FleetPolicy, unknown, FleetPolicy> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (policy: FleetPolicy) => client.request<FleetPolicy>("PUT", "/fleet/policy", { body: policy }),
    onSuccess: (policy) => queryClient.setQueryData(queryKeys.fleetPolicy, policy),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.fleetPolicy }),
  });
}

/** The idle times that the Serve page offers, in minutes, with the one of the policy among them. 0 is off. */
export function idleChoices(current: number): number[] {
  const choices = [0, 5, 15, 30, 60, 120, 240];
  return choices.includes(current) ? choices : [...choices, current].sort((a, b) => a - b);
}

/** Reports whether the policy pins the model. */
export function isPinned(policy: FleetPolicy | undefined, model: string): boolean {
  return policy?.pinned.includes(model) ?? false;
}

/** The policy with the model pinned or unpinned. The list stays sorted. */
export function withPin(policy: FleetPolicy, model: string, pinned: boolean): FleetPolicy {
  const rest = policy.pinned.filter((id) => id !== model);
  return { ...policy, pinned: pinned ? [...rest, model].sort() : rest };
}

/** The newest instance that has ended, when Spork stopped it by itself; null otherwise. Serve says what it unloaded and why. */
export function lastAutoUnload(instances: readonly Instance[]): Instance | null {
  const ended = instances.find((instance) => !isActive(instance));
  return ended !== undefined && ended.stop_reason !== "" && ended.stopped_at !== null ? ended : null;
}

/** What Serve says about a model that Spork loaded again by itself. */
export interface Comeback {
  /** The instance that Spork started again. */
  readonly instance: Instance;
  /** The load on demand that failed and made Spork start it again, when the list still holds it. */
  readonly failed: Instance | null;
}

/** The newest instance, when Spork loaded its model again after a failed load on demand took its place; null otherwise. */
export function lastComeback(instances: readonly Instance[]): Comeback | null {
  const newest = instances[0];
  if (newest === undefined || newest.start_reason !== StartReasonSwapFailed) {
    return null;
  }
  const failed =
    instances.find((instance) => instance.state === InstanceFailed && instance.start_reason === StartReasonOnDemand) ??
    null;
  return { instance: newest, failed };
}

const clockTime = new Intl.DateTimeFormat("en", { hour: "2-digit", minute: "2-digit", hour12: false });

/** Formats the time of day of an RFC 3339 time in local time: "14:05". It returns null for no time or one that cannot be read. */
export function formatClockTime(iso: string | null): string | null {
  if (iso === null) {
    return null;
  }
  const at = new Date(iso);
  return Number.isNaN(at.getTime()) ? null : clockTime.format(at);
}
