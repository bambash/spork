// The load of a model from a row of the Models page. Spork keeps one model
// loaded. A load of another model names the loaded instance in `replace`, and
// the daemon does the rest: it waits for the replies, unloads the loaded model,
// and loads the new one. The page reads that state from the instance list, so a
// reload, a closed tab or a second browser shows the same wait.

import { useRef, useState } from "react";

import { useMutation, useMutationState, useQueryClient } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeModelPinned,
  InstanceLoading,
  InstanceQueued,
  InstanceReady,
  InstanceStarting,
  InstanceStopping,
  InstanceStopWhileParameter,
  ReplaceUnloadDone,
  ReplaceUnloadNotStarted,
  ReplaceUnloadStarted,
  type FleetResponse,
  type Instance,
  type InstanceReplaces,
  type Model,
} from "../../api/types.gen";
import type { Translate } from "../../strings";
import { isActive } from "./fleet";
import type { StartOptions } from "./settings";

/** The key of the mutation of a load. The page reads the sent load by it. */
export const LOAD_KEY = ["fleet.load"] as const;

/** The key of the mutation of a cancel. */
export const CANCEL_KEY = ["fleet.cancelLoad"] as const;

/** The model that a load replaces: the ready instance of another model. */
export interface Replaced {
  readonly id: string;
  readonly name: string;
}

/** One load of a model from a row. */
export interface LoadInput {
  readonly model: string;
  readonly name: string;
  readonly options?: StartOptions;
  /** The recipe of the model that the load uses. A load with a recipe names no options. */
  readonly recipe?: string;
  readonly replaces: Replaced | null;
  /** True when the person confirmed that the loaded model is pinned. */
  readonly replacePinned: boolean;
}

/** The body of the start that the page sends: the fields of StartInstanceRequest that a load sets. */
export interface StartBody {
  model: string;
  options?: StartOptions;
  recipe?: string;
  replace?: string;
  replace_pinned?: boolean;
}

/** The body of the start for a load. The options are left out when the load names none, and a load with a recipe sends no options. */
export function startBody(input: LoadInput): StartBody {
  const body: StartBody = { model: input.model };
  if (input.recipe !== undefined) {
    body.recipe = input.recipe;
  } else if (input.options !== undefined) {
    body.options = input.options;
  }
  if (input.replaces !== null) {
    body.replace = input.replaces.id;
    if (input.replacePinned) {
      body.replace_pinned = true;
    }
  }
  return body;
}

/**
 * The ready instance that a load replaces, or null. It is the ready instance of another model. With
 * sameModel, a load of the same model with a recipe replaces the ready instance of that model too,
 * because its launch settings may differ.
 */
export function replacedBy(instances: readonly Instance[], model: string, sameModel = false): Replaced | null {
  const ready = instances.find(
    (instance) => instance.state === InstanceReady && (sameModel || instance.model !== model),
  );
  return ready === undefined ? null : { id: ready.id, name: ready.model_name };
}

/**
 * The note on the model that a load replaced, read from the instance list as
 * it is now. The answer of the load says what that load did. The list says
 * what is true now, so a note goes when the list no longer supports it.
 * Returns null when no note is true.
 */
export function replacedNoteOf(t: Translate, replaces: InstanceReplaces, instances: readonly Instance[]): string | null {
  const old = instances.find((instance) => instance.id === replaces.instance);
  if (replaces.unload === ReplaceUnloadNotStarted) {
    return old?.state === InstanceReady ? t("models.load.stillLoaded", { model: replaces.model_name }) : null;
  }
  if (replaces.unload === ReplaceUnloadStarted) {
    return old !== undefined && old.state === InstanceStopping ? t("models.load.unloadBegun", { model: replaces.model_name }) : null;
  }
  if (replaces.unload === ReplaceUnloadDone) {
    return instances.some(isActive) ? null : t("models.load.unloadedFirst", { model: replaces.model_name });
  }
  return null;
}

// The states in which a cancel stopped nothing, because the load was past its wait.
const PAST_WAIT: readonly string[] = [InstanceStarting, InstanceLoading, InstanceReady];

/**
 * Reports whether a cancel stopped nothing: the load was past its wait, or the
 * unload of the replaced model had started. A queued load past its unload is
 * the answer of a cancel that the daemon did not run.
 */
function wentOn(answer: Instance): boolean {
  if (answer.state === InstanceQueued) {
    return answer.replaces !== undefined && answer.replaces.unload !== ReplaceUnloadNotStarted;
  }
  return PAST_WAIT.includes(answer.state);
}

/**
 * The note on a cancel, from its answer and from the instance list as it is
 * now, or null when no note is true. An answer in which the cancel stopped
 * nothing gets a note that says so. Any other answer leaves the note on the
 * replaced model.
 */
export function cancelNoteOf(t: Translate, answer: Instance, instances: readonly Instance[]): string | null {
  const live = instances.find((instance) => instance.id === answer.id);
  if (wentOn(answer)) {
    if (live?.state === InstanceReady) {
      return t("models.load.notCanceled.loaded", { model: live.model_name });
    }
    if (live?.state === InstanceStarting || live?.state === InstanceLoading) {
      return t("models.load.notCanceled.loading", { model: live.model_name });
    }
    if (answer.state === InstanceQueued && live?.state === InstanceQueued) {
      return t("models.load.notCanceled.unloading", { model: live.model_name, replaced: answer.replaces?.model_name ?? "" });
    }
    return null;
  }
  const replaces = live?.replaces ?? answer.replaces;
  return replaces === undefined ? null : replacedNoteOf(t, replaces, instances);
}

/** The failure of the newest load that the person has not dismissed. */
export interface LoadFailure {
  readonly model: string;
  readonly error: unknown;
  readonly sentOptions: boolean;
  /** True when the request named a loaded model to replace. */
  readonly replaced: boolean;
}

/** The load of a row: the request on its way, the refusal, the pin question, and the cancel. */
export interface ModelLoad {
  /** The request that is on its way, or null. */
  readonly pending: LoadInput | null;
  /** The refusal of the newest request that the person has not dismissed, or null. */
  readonly failed: LoadFailure | null;
  /** The load that needs the confirmation of a pinned model, or null. */
  readonly pinned: LoadInput | null;
  /** The answer of the newest cancel, or null. */
  readonly cancelled: Instance | null;
  /** The error of the newest cancel, or null. */
  readonly cancelFailed: unknown;
  start(
    model: Model,
    options: StartOptions | undefined,
    instances: readonly Instance[],
    onStarted?: (instance: Instance) => void,
    recipe?: string,
  ): void;
  /** Sends the load of the pinned model again, with the confirmation. It runs the same onStarted as the first press. */
  confirmPinned(): void;
  /**
   * Cancels a load that is still queued and whose unload has not started. The daemon leaves a load that
   * has started, a load whose unload has started, and a model that is ready, as they are. `cancelled`
   * then holds the instance in that state.
   */
  cancel(id: string): void;
  /** Ends the note of the newest refusal. A refusal that is ended does not come back, also after a remount. */
  dismiss(): void;
  dismissCancel(): void;
}

// The states of a load that the daemon has accepted and that has no answer yet.
const TAKEN: readonly string[] = [InstanceQueued, InstanceStarting, InstanceLoading];

/** The load of a row: one mutation, shared by every row, that outlives the page that started it. */
export function useModelLoad(): ModelLoad {
  const client = useApiClient();
  const queryClient = useQueryClient();
  // The callback of the first press of the newest load: the confirmed request runs it too.
  const started = useRef<((instance: Instance) => void) | undefined>(undefined);
  const mutation = useMutation<Instance, unknown, LoadInput>({
    mutationKey: LOAD_KEY,
    mutationFn: async (input) => {
      try {
        return await client.request<Instance>("POST", "/fleet/instances", { body: startBody(input) });
      } catch (error) {
        // A daemon answer is a refusal, and nothing was taken. No answer at all may still mean that the
        // daemon took the request. The list decides before the page says anything.
        if (error instanceof ApiError) {
          throw error;
        }
        const fleet = await queryClient.fetchQuery({
          queryKey: queryKeys.fleet,
          staleTime: 0,
          queryFn: ({ signal }) => client.request<FleetResponse>("GET", "/fleet", { signal }),
        });
        const taken = fleet.instances.find((instance) => instance.model === input.model && TAKEN.includes(instance.state));
        if (taken === undefined) {
          throw error;
        }
        return taken;
      }
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.fleet }),
  });
  const cancelMutation = useMutation<Instance, unknown, string>({
    mutationKey: CANCEL_KEY,
    // The stop is limited to a queued load, so a cancel never stops a model that is ready.
    mutationFn: (id) =>
      client.request<Instance>("DELETE", `/fleet/instances/${encodeURIComponent(id)}`, {
        query: { [InstanceStopWhileParameter]: InstanceQueued },
      }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.fleet }),
  });
  const running = useMutationState({
    filters: { mutationKey: LOAD_KEY, status: "pending" },
    select: (entry) => entry.state.variables as LoadInput,
  });
  const newest = useMutationState({
    filters: { mutationKey: LOAD_KEY },
    select: (entry) => ({
      status: entry.state.status,
      submittedAt: entry.state.submittedAt,
      variables: entry.state.variables as LoadInput,
      error: entry.state.error,
    }),
  });
  const last = newest[newest.length - 1];
  const pending = running[running.length - 1] ?? null;
  const [dismissedAt, setDismissed] = useState<number | null>(null);
  const refused = last !== undefined && last.status === "error" && last.submittedAt !== dismissedAt;
  const pinnedRefusal = refused && last.error instanceof ApiError && last.error.code === CodeModelPinned;

  return {
    pending,
    failed:
      refused && !pinnedRefusal
        ? {
            model: last.variables.model,
            error: last.error,
            sentOptions: last.variables.options !== undefined,
            replaced: last.variables.replaces !== null,
          }
        : null,
    pinned: pinnedRefusal ? last.variables : null,
    cancelled: cancelMutation.data ?? null,
    cancelFailed: cancelMutation.isError ? cancelMutation.error : null,
    start: (model, options, instances, onStarted, recipe) => {
      if (pending !== null || mutation.isPending) {
        return;
      }
      // A new load ends the note of the last cancel: that note is about the load before.
      cancelMutation.reset();
      const input: LoadInput = {
        model: model.id,
        name: model.name,
        ...(recipe !== undefined ? { recipe } : options === undefined ? {} : { options }),
        replaces: replacedBy(instances, model.id, recipe !== undefined),
        replacePinned: false,
      };
      started.current = onStarted;
      mutation.mutate(input, { onSuccess: (instance) => onStarted?.(instance) });
    },
    confirmPinned: () => {
      if (last === undefined || !pinnedRefusal || mutation.isPending) {
        return;
      }
      const onStarted = started.current;
      mutation.mutate(
        { ...last.variables, replacePinned: true },
        { onSuccess: (instance) => onStarted?.(instance) },
      );
    },
    cancel: (id) => {
      if (!cancelMutation.isPending) {
        cancelMutation.mutate(id);
      }
    },
    dismiss: () => {
      // The refusal lives in the mutation cache, which outlives the page. Removing it ends its question for good.
      const cache = queryClient.getMutationCache();
      for (const entry of cache.findAll({ mutationKey: LOAD_KEY })) {
        if (entry.state.status === "error") {
          cache.remove(entry);
        }
      }
      setDismissed(last?.submittedAt ?? null);
    },
    dismissCancel: () => cancelMutation.reset(),
  };
}
