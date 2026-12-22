// The load of a model from a row of the Models page. Spork keeps one model
// loaded, so a load of another model first unloads the loaded one. The daemon
// refuses a load while an instance runs, and its unload does not wait for the
// replies. So the workbench waits for the replies itself, then unloads, then
// loads. runLoad holds the order of these steps; useModelLoad keeps the load
// in the query cache, so a page that is left and opened again still shows it.

import { useState } from "react";

import { useMutation, useMutationState, useQueryClient, type QueryClient } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeInstanceNotFound,
  FailureStopFailed,
  InstanceLoading,
  InstanceQueued,
  InstanceReady,
  InstanceStarting,
  InstanceStopping,
  type FleetResponse,
  type Instance,
  type Model,
} from "../../api/types.gen";
import type { StartOptions } from "./settings";

/** The key of the mutation of a load. The page reads the running load by it. */
export const LOAD_KEY = ["fleet.load"] as const;

/** The pause between two reads of the replies of the loaded model, in milliseconds. */
export const SWAP_POLL_MS = 1000;

/** The model that a load unloads first. */
export interface Replaced {
  readonly id: string;
  readonly name: string;
}

/** One load of a model from a row. The cancel controller stops the wait before the unload. */
export interface LoadInput {
  readonly model: string;
  readonly name: string;
  readonly options?: StartOptions;
  readonly replaces: Replaced | null;
  readonly cancel: AbortController;
}

/** The wait ended because the person cancelled it. Nothing was unloaded. */
export class LoadCancelled extends Error {}

/** The load failed after the loaded model was unloaded for it. */
export class LoadAfterUnload extends Error {
  override readonly cause: unknown;
  readonly unloaded: string;

  constructor(cause: unknown, unloaded: string) {
    super();
    this.cause = cause;
    this.unloaded = unloaded;
  }
}

/** The calls that runLoad makes. A test passes fakes. */
export interface LoadSteps {
  readFleet(): Promise<FleetResponse>;
  stop(id: string): Promise<unknown>;
  start(body: { model: string; options?: StartOptions }): Promise<Instance>;
  wait(ms: number, signal: AbortSignal): Promise<void>;
}

// The states in which an instance holds the engine.
const HOLDS: readonly string[] = [InstanceQueued, InstanceStarting, InstanceLoading, InstanceReady, InstanceStopping];

/** The reads of the fleet that a run makes again after a failed read, once the stop was sent. */
export const SWAP_READ_RETRIES = 3;

/**
 * Runs one load. It waits until the replaced model has no reply in flight,
 * stops it once, then starts the new model. A cancel before the stop sends
 * nothing. After the stop the start still goes out, even when a read fails.
 */
export async function runLoad(input: LoadInput, steps: LoadSteps): Promise<Instance> {
  const body = input.options === undefined ? { model: input.model } : { model: input.model, options: input.options };
  if (input.replaces === null) {
    return steps.start(body);
  }
  const replaced = input.replaces;
  // After the stop the cancel no longer counts: the load goes on once the unload has ended.
  const afterStop = new AbortController().signal;
  let stopped = false;
  let failedReads = 0;
  for (;;) {
    let fleet: FleetResponse;
    try {
      fleet = await steps.readFleet();
    } catch (error) {
      if (!stopped) {
        if (input.cancel.signal.aborted) {
          throw new LoadCancelled();
        }
        throw error;
      }
      // The unload was sent: a read that fails is read again, and then the start goes on.
      failedReads += 1;
      if (failedReads > SWAP_READ_RETRIES) {
        break;
      }
      await steps.wait(SWAP_POLL_MS, afterStop);
      continue;
    }
    failedReads = 0;
    // A cancel that came during the read counts too, before the instance is looked at.
    if (!stopped && input.cancel.signal.aborted) {
      throw new LoadCancelled();
    }
    const current = fleet.instances.find((instance) => instance.id === replaced.id);
    if (current === undefined || !HOLDS.includes(current.state)) {
      if (current !== undefined && stopped && current.failure?.code === FailureStopFailed) {
        // The engine did not stop: the daemon refuses a start, and nothing was unloaded.
        throw new ApiError(409, FailureStopFailed, current.failure.message, {});
      }
      break;
    }
    if (!stopped && current.state === InstanceReady && current.in_flight === 0) {
      stopped = true;
      try {
        await steps.stop(current.id);
      } catch (error) {
        // The instance is gone already: the read below sees it, and the loop ends.
        if (!(error instanceof ApiError && error.code === CodeInstanceNotFound)) {
          throw error;
        }
      }
      continue;
    }
    try {
      await steps.wait(SWAP_POLL_MS, stopped ? afterStop : input.cancel.signal);
    } catch (error) {
      if (!stopped && input.cancel.signal.aborted) {
        throw new LoadCancelled();
      }
      throw error;
    }
  }
  try {
    return await steps.start(body);
  } catch (error) {
    if (stopped) {
      throw new LoadAfterUnload(error, replaced.name);
    }
    throw error;
  }
}

/** The instance that a load must replace: another model that is ready, or null. */
export function replacedBy(instances: readonly Instance[], model: string): Replaced | null {
  const ready = instances.find((instance) => instance.state === InstanceReady && instance.model !== model);
  return ready === undefined ? null : { id: ready.id, name: ready.model_name };
}

/** True while an instance is queued, starting, loading or stopping. Another load waits for it. */
export function fleetIsBusy(instances: readonly Instance[]): boolean {
  return instances.some((instance) => instance.state !== InstanceReady && HOLDS.includes(instance.state));
}

/** Where a load is: it waits for the replies, it unloads, or it sends the new model. */
export type LoadPhase = "waiting" | "unloading" | "sending";

/** The phase of a load, from the instances that the page reads now. */
export function phaseOf(input: LoadInput, instances: readonly Instance[]): LoadPhase {
  if (input.replaces === null) {
    return "sending";
  }
  const replaced = instances.find((instance) => instance.id === input.replaces?.id);
  if (replaced === undefined || !HOLDS.includes(replaced.state)) {
    return "sending";
  }
  return replaced.state === InstanceStopping ? "unloading" : "waiting";
}

/** The failure of the newest load that the person has not dismissed. */
export interface LoadFailure {
  readonly model: string;
  readonly error: unknown;
  readonly unloaded: string | null;
  readonly sentOptions: boolean;
}

/** The load of a row: the running one, the failure of the newest, and the calls of the page. */
export interface ModelLoad {
  readonly pending: LoadInput | null;
  readonly failed: LoadFailure | null;
  start(model: Model, options: StartOptions | undefined, instances: readonly Instance[], onStarted?: (instance: Instance) => void): void;
  /** Cancels the wait of the running load. It does nothing after the unload. */
  cancel(): void;
  dismiss(): void;
}

/** The steps of runLoad that read and change the daemon. */
function stepsOf(client: ReturnType<typeof useApiClient>, queryClient: QueryClient): LoadSteps {
  return {
    readFleet: () =>
      queryClient.fetchQuery({
        queryKey: queryKeys.fleet,
        staleTime: 0,
        queryFn: ({ signal }) => client.request<FleetResponse>("GET", "/fleet", { signal }),
      }),
    stop: (id) => client.request<Instance>("DELETE", `/fleet/instances/${encodeURIComponent(id)}`),
    start: (body) => client.request<Instance>("POST", "/fleet/instances", { body }),
    wait: pause,
  };
}

/**
 * Waits for the time, or rejects at once with LoadCancelled when the signal
 * is aborted, also when it was aborted before the call.
 */
export function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    if (signal.aborted) {
      reject(new LoadCancelled());
      return;
    }
    const onAbort = (): void => {
      clearTimeout(timer);
      reject(new LoadCancelled());
    };
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

/** The load of a row: one mutation, shared by every row, that outlives the page that started it. */
export function useModelLoad(): ModelLoad {
  const client = useApiClient();
  const queryClient = useQueryClient();
  const mutation = useMutation<Instance, unknown, LoadInput>({
    mutationKey: LOAD_KEY,
    mutationFn: (input) => runLoad(input, stepsOf(client, queryClient)),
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
  const failed =
    last !== undefined && last.status === "error" && last.submittedAt !== dismissedAt && !(last.error instanceof LoadCancelled)
      ? {
          model: last.variables.model,
          // The cause is the answer of the daemon: its message and its advice are what the page shows.
          error: last.error instanceof LoadAfterUnload ? last.error.cause : last.error,
          unloaded: last.error instanceof LoadAfterUnload ? last.error.unloaded : null,
          sentOptions: last.variables.options !== undefined,
        }
      : null;

  return {
    pending,
    failed,
    start: (model, options, instances, onStarted) => {
      if (pending !== null || mutation.isPending) {
        return;
      }
      const input: LoadInput = {
        model: model.id,
        name: model.name,
        ...(options === undefined ? {} : { options }),
        replaces: replacedBy(instances, model.id),
        cancel: new AbortController(),
      };
      mutation.mutate(input, { onSuccess: (instance) => onStarted?.(instance) });
    },
    cancel: () => {
      if (pending !== null && phaseOf(pending, queryClient.getQueryData<FleetResponse>(queryKeys.fleet)?.instances ?? []) === "waiting") {
        pending.cancel.abort();
      }
    },
    dismiss: () => setDismissed(last?.submittedAt ?? null),
  };
}
