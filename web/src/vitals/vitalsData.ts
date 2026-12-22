// The vitals of the machine as the workbench reads them: the samples of the
// last ten minutes, kept current from the event stream while the page is
// shown, and the rules that turn a sample into the numbers of a reading.

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";

import { type ApiClient } from "../api/client";
import { useApiClient, useSessionState, useTopic } from "../api/provider";
import { queryKeys } from "../api/queries";
import { MemorySystemLinux, TopicVitals, type Vitals, type VitalsHistoryResponse } from "../api/types.gen";
import type { SparkPoint } from "../ui/spark/sparkLine";

/** The span of the history, in milliseconds: ten minutes, as the daemon keeps. */
export const VITALS_WINDOW_MS = 10 * 60 * 1000;

/** The period of the sampler, in milliseconds. */
export const VITALS_SAMPLE_MS = 2_000;

/**
 * The sampler takes a sample every two seconds. Two samples further apart
 * than three periods are not joined on a history line, and a newest sample
 * older than this gap is not a current reading.
 */
export const VITALS_MAX_GAP_MS = 6_000;

const NO_SAMPLES: readonly Vitals[] = [];

/**
 * The clock that the age of a reading is read on. It is the browser's own
 * monotonic clock: it never runs backwards, and the clock of the daemon, which
 * writes the time of each sample, plays no part. A test gives another one.
 */
export interface Clock {
  readonly now: () => number;
}

/** The clock of the browser, in milliseconds. */
export const browserClock: Clock = { now: () => performance.now() };

/** The clock that the age of a reading is read on. */
export const ClockContext = createContext<Clock>(browserClock);

/**
 * Returns true when no newer sample has arrived for longer than the gap. Both
 * times are read on the browser's clock, so a daemon whose clock runs ahead
 * or behind changes nothing.
 */
export function isStaleSince(arrived: number, now: number): boolean {
  return !(now - arrived <= VITALS_MAX_GAP_MS);
}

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

/** The samples of the history, and when a read or an event last changed them. */
export interface VitalsHistory {
  /** The samples of the last ten minutes, oldest first. */
  readonly samples: readonly Vitals[];
  /** The time of the last read that settled, or of the last change. Only a change of it matters. */
  readonly updatedAt: number;
}

/** The query of the history route. The masthead and useOnLinux share it, so one request serves both. */
function historyQuery(client: ApiClient) {
  return {
    queryKey: queryKeys.vitalsHistory,
    queryFn: ({ signal }: { signal: AbortSignal }) =>
      client.request<VitalsHistoryResponse>("GET", "/vitals/history", { signal }),
  };
}

/**
 * Returns the vitals samples of the last ten minutes, oldest first: the
 * history route, then each vitals.sample event. While the document is
 * hidden, the page reads nothing and drops the events. When it shows again,
 * it reads the history again, which holds the samples of the hidden time.
 */
export function useVitalsHistory(): VitalsHistory {
  const client = useApiClient();
  const queryClient = useQueryClient();
  const state = useSessionState();
  const visible = usePageVisible();
  const history = useQuery({
    ...historyQuery(client),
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

  return {
    samples: history.data?.samples ?? NO_SAMPLES,
    updatedAt: Math.max(history.dataUpdatedAt, history.errorUpdatedAt),
  };
}

/**
 * Returns true when any sample names Linux as the system of its memory. A
 * sample whose memory was not read names no system, so it changes no word.
 */
export function onLinux(samples: readonly Vitals[]): boolean {
  return samples.some((sample) => sample.memory.system === MemorySystemLinux);
}

/**
 * Returns true when the history or a live sample names Linux. It shares the
 * history query of the masthead, so one request serves both. It reads the
 * session, so a page that mounts it on a direct load, or after a sign-in,
 * reads the history itself. The select returns a boolean, so a new sample
 * renders the caller again only when the answer changes.
 *
 * A failed history read leaves the cache without data, and the events of the
 * stream are then dropped. A live sample that names Linux still answers, so
 * the words follow the daemon. The answer lives in the hook, so a caller that
 * unmounts forgets it.
 */
export function useOnLinux(): boolean {
  const client = useApiClient();
  const signedIn = useSessionState().kind === "signedIn";
  const [liveLinux, setLiveLinux] = useState(false);
  useTopic(TopicVitals, (event) => {
    if (onLinux([event.data as Vitals])) {
      setLiveLinux(true);
    }
  });
  const query = useQuery({
    ...historyQuery(client),
    enabled: signedIn,
    select: (data: VitalsHistoryResponse) => onLinux(data.samples),
  });
  return (query.data ?? false) || liveLinux;
}

/** The samples of the last ten minutes, oldest first. See useVitalsHistory. */
export function useVitals(): readonly Vitals[] {
  return useVitalsHistory().samples;
}

interface Arrival {
  /** The time of the newest sample that the page has seen. */
  readonly at: string | null;
  /** The browser's clock when the page first saw that time. */
  readonly time: number;
  readonly stale: boolean;
}

/**
 * Returns the newest sample while it is a current reading, or null. A reading
 * is current while a newer sample has arrived within the gap, on the browser's
 * clock. The arrival is the moment the page first sees a new time: an event,
 * or the history read that brings it. The daemon's clock plays no part.
 *
 * A read that has not settled yet leaves the last answer as it was. The
 * timer that judges the age waits for the read, and it is paused while the
 * document is hidden. A read that fails also settles, so a daemon that is
 * down does not keep a reading alive.
 */
export function useCurrentSample(latest: Vitals | null, updatedAt: number): Vitals | null {
  const clock = useContext(ClockContext);
  const visible = usePageVisible();
  const at = latest?.at ?? null;
  const [arrival, setArrival] = useState<Arrival>({ at: null, time: 0, stale: true });
  const awaitingRead = useRef(false);

  // A change of the data settles the read, and judges the answer at once,
  // before the first paint.
  useLayoutEffect(() => {
    awaitingRead.current = false;
    const observe = (): void => {
      const now = clock.now();
      setArrival((prev) => {
        const time = at !== prev.at ? now : prev.time;
        return { at, time, stale: at === null || isStaleSince(time, now) };
      });
    };
    observe();
  }, [at, updatedAt, clock]);

  // While the page is shown, the answer is judged on each sampler period, and
  // it renders again only when the answer changes.
  useEffect(() => {
    if (!visible) {
      return;
    }
    awaitingRead.current = true;
    const timer = setInterval(() => {
      if (awaitingRead.current) {
        return;
      }
      const now = clock.now();
      setArrival((prev) => {
        const stale = prev.at === null || isStaleSince(prev.time, now);
        return prev.stale === stale ? prev : { ...prev, stale };
      });
    }, VITALS_SAMPLE_MS);
    return () => clearInterval(timer);
  }, [visible, clock]);

  return arrival.stale ? null : latest;
}
