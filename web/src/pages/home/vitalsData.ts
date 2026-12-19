// The vitals of the machine as Home reads them: the samples of the last ten
// minutes, kept current from the event stream while the page is shown, and
// the rules that turn a sample into the numbers of the plate.

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useSyncExternalStore } from "react";

import { useApiClient, useSessionState, useTopic } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import { TopicVitals, type Vitals, type VitalsHistoryResponse } from "../../api/types.gen";
import type { SparkPoint } from "../../ui/spark/sparkLine";

/** The span of the history, in milliseconds: ten minutes, as the daemon keeps. */
export const VITALS_WINDOW_MS = 10 * 60 * 1000;

/**
 * The sampler takes a sample every two seconds. Two samples further apart
 * than three periods are not joined on a history line.
 */
export const VITALS_MAX_GAP_MS = 6_000;

const NO_SAMPLES: readonly Vitals[] = [];

/**
 * Returns the history with the sample added at its end, without the samples
 * older than the window before it. A sample that is not newer than the last
 * one, or whose time cannot be read, changes nothing: the same array comes
 * back. The history already holds an event that came before it was read.
 */
export function appendSample(
  samples: readonly Vitals[],
  sample: Vitals,
  windowMs: number = VITALS_WINDOW_MS,
): readonly Vitals[] {
  const at = Date.parse(sample.at);
  const last = samples[samples.length - 1];
  if (!Number.isFinite(at) || (last !== undefined && !(Date.parse(last.at) < at))) {
    return samples;
  }
  const from = at - windowMs;
  return [...samples.filter((kept) => Date.parse(kept.at) >= from), sample];
}

/** Returns the points of one history line: the time of each sample and the value that pick reads. */
export function seriesOf(samples: readonly Vitals[], pick: (sample: Vitals) => number | null): SparkPoint[] {
  return samples.map((sample) => ({ at: Date.parse(sample.at), value: pick(sample) }));
}

/** An amount in use against its total, in bytes. */
export interface UsedOfTotal {
  readonly used: number;
  readonly total: number;
}

/**
 * Returns the amount in use against the total, or null when either is
 * missing or cannot be right: a value that is not finite, a negative use, or
 * a total that is not above zero. The page then says that there is no
 * reading, and never shows zero.
 */
export function usedOf(used: number | null, total: number | null): UsedOfTotal | null {
  if (used === null || total === null || !Number.isFinite(used) || !Number.isFinite(total)) {
    return null;
  }
  if (used < 0 || total <= 0) {
    return null;
  }
  return { used, total };
}

/** Returns the GPU memory in use against its total, or null. */
export function gpuMemory(sample: Vitals | null): UsedOfTotal | null {
  return sample ? usedOf(sample.gpu.memory_used_bytes, sample.gpu.memory_total_bytes) : null;
}

/**
 * Returns the Windows RAM in use against its total, or null. In use is the
 * total less what is available. More available than the total cannot be
 * right.
 */
export function windowsRam(sample: Vitals | null): UsedOfTotal | null {
  if (!sample) {
    return null;
  }
  const { available_bytes: available, total_bytes: total } = sample.memory;
  if (available === null || total === null || available > total) {
    return null;
  }
  return usedOf(total - available, total);
}

/** Returns the commit charge against the commit limit, or null. */
export function commitCharge(sample: Vitals | null): UsedOfTotal | null {
  return sample ? usedOf(sample.memory.commit_charge_bytes, sample.memory.commit_limit_bytes) : null;
}

function subscribeVisibility(listener: () => void): () => void {
  document.addEventListener("visibilitychange", listener);
  return () => document.removeEventListener("visibilitychange", listener);
}

/** Returns true while the document is shown, and renders again when that changes. */
export function usePageVisible(): boolean {
  return useSyncExternalStore(subscribeVisibility, () => document.visibilityState !== "hidden");
}

/**
 * Returns the vitals samples of the last ten minutes, oldest first: the
 * history route, then each vitals.sample event. While the document is
 * hidden, the page reads nothing and drops the events. When it shows again,
 * it reads the history again, which holds the samples of the hidden time.
 */
export function useVitals(): readonly Vitals[] {
  const client = useApiClient();
  const queryClient = useQueryClient();
  const state = useSessionState();
  const visible = usePageVisible();
  const history = useQuery({
    queryKey: queryKeys.vitalsHistory,
    queryFn: ({ signal }) => client.request<VitalsHistoryResponse>("GET", "/vitals/history", { signal }),
    enabled: state.kind === "signedIn" && visible,
  });

  const wasHidden = useRef(false);
  useEffect(() => {
    if (!visible) {
      wasHidden.current = true;
      return;
    }
    if (wasHidden.current) {
      wasHidden.current = false;
      void queryClient.invalidateQueries({ queryKey: queryKeys.vitalsHistory });
    }
  }, [visible, queryClient]);

  useTopic(TopicVitals, (event) => {
    if (!visible) {
      return;
    }
    queryClient.setQueryData<VitalsHistoryResponse>(queryKeys.vitalsHistory, (old) =>
      // Before the first read there is nothing to add to: the read brings the sample.
      old === undefined ? undefined : { samples: [...appendSample(old.samples, event.data as Vitals)] },
    );
  });

  return history.data?.samples ?? NO_SAMPLES;
}
