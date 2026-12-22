// The load of a model from a row of the Models page. Spork keeps one model
// loaded. A load of another model names the loaded instance in `replace`, and
// the daemon does the rest: it waits for the replies, unloads the loaded model,
// and loads the new one. The page reads that state from the instance list, so a
// reload, a closed tab or a second browser shows the same wait.

import { useState } from "react";

import { useMutation, useMutationState, useQueryClient } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeModelPinned,
  InstanceReady,
  ReplaceUnloadNotStarted,
  type Instance,
  type InstanceReplaces,
  type Model,
} from "../../api/types.gen";
import type { Translate } from "../../strings";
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
  readonly replaces: Replaced | null;
  /** True when the person confirmed that the loaded model is pinned. */
  readonly replacePinned: boolean;
}

/** The body of the start that the page sends: the fields of StartInstanceRequest that a load sets. */
export interface StartBody {
  model: string;
  options?: StartOptions;
  replace?: string;
  replace_pinned?: boolean;
}

/** The body of the start for a load. The options are left out when the load names none. */
export function startBody(input: LoadInput): StartBody {
  const body: StartBody = { model: input.model };
  if (input.options !== undefined) {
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

/** The ready instance of another model, which a load replaces, or null. */
export function replacedBy(instances: readonly Instance[], model: string): Replaced | null {
  const ready = instances.find((instance) => instance.state === InstanceReady && instance.model !== model);
  return ready === undefined ? null : { id: ready.id, name: ready.model_name };
}

/**
 * The note on the model that a load replaced. The daemon says whether it
 * unloaded that model. Only a load that did not unload it leaves it loaded.
 */
export function replacedNote(t: Translate, replaces: InstanceReplaces): string {
  return replaces.unload === ReplaceUnloadNotStarted
    ? t("models.load.stillLoaded", { model: replaces.model_name })
    : t("models.load.unloadedFirst", { model: replaces.model_name });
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
  start(model: Model, options: StartOptions | undefined, instances: readonly Instance[], onStarted?: (instance: Instance) => void): void;
  /** Sends the load of the pinned model again, with the confirmation. */
  confirmPinned(): void;
  /** Cancels a queued load. The daemon unloads nothing that a cancel stops. */
  cancel(id: string): void;
  dismiss(): void;
  dismissCancel(): void;
}

/** The load of a row: one mutation, shared by every row, that outlives the page that started it. */
export function useModelLoad(): ModelLoad {
  const client = useApiClient();
  const queryClient = useQueryClient();
  const mutation = useMutation<Instance, unknown, LoadInput>({
    mutationKey: LOAD_KEY,
    mutationFn: (input) => client.request<Instance>("POST", "/fleet/instances", { body: startBody(input) }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.fleet }),
  });
  const cancelMutation = useMutation<Instance, unknown, string>({
    mutationKey: CANCEL_KEY,
    mutationFn: (id) => client.request<Instance>("DELETE", `/fleet/instances/${encodeURIComponent(id)}`),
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
    start: (model, options, instances, onStarted) => {
      if (pending !== null || mutation.isPending) {
        return;
      }
      // A new load ends the note of the last cancel: that note is about the load before.
      cancelMutation.reset();
      const input: LoadInput = {
        model: model.id,
        name: model.name,
        ...(options === undefined ? {} : { options }),
        replaces: replacedBy(instances, model.id),
        replacePinned: false,
      };
      mutation.mutate(input, { onSuccess: (instance) => onStarted?.(instance) });
    },
    confirmPinned: () => {
      if (last === undefined || !pinnedRefusal || mutation.isPending) {
        return;
      }
      mutation.mutate({ ...last.variables, replacePinned: true });
    },
    cancel: (id) => {
      if (!cancelMutation.isPending) {
        cancelMutation.mutate(id);
      }
    },
    dismiss: () => setDismissed(last?.submittedAt ?? null),
    dismissCancel: () => cancelMutation.reset(),
  };
}
