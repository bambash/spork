// The days of Home's usage: the local days of a range, the output tokens of
// each day, and the two reads that feed them. Today is read on the timer
// while the page is shown. The past days do not change, so they are read
// once for each range and again only after a while.

import { useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  UsageFromParameter,
  UsageToParameter,
  type UsageHistoryResponse,
  type UsageHour,
} from "../../api/types.gen";
import { usePageVisible } from "../../vitals/vitalsData";
import { isNotAvailable } from "../serve/fleet";
import { HISTORY_EVERY_MS, usageClearedKey } from "./usageData";

/** The ranges of Home's usage, in days. Today is the last day of each range. */
export type UsageRange = "7" | "30" | "90";

/** How long the past days stay fresh before a new visit reads them again, in milliseconds. */
export const PAST_STALE_MS = 10 * 60 * 1000;

const HOUR_MS = 3_600_000;

/** The start of the UTC hour that holds a time. The stored hours begin there. */
export function floorToHour(ms: number): number {
  return Math.floor(ms / HOUR_MS) * HOUR_MS;
}

/**
 * The local date of a day start. The start is local midnight cut to its hour,
 * so the hour after it is on that date, in every zone.
 */
export function dayDate(start: number): Date {
  return new Date(start + HOUR_MS);
}

/**
 * The starts of the last count days, oldest first, today last. Each start is
 * a local midnight, cut to its hour. Each day is built from its date, so a
 * change to summer time does not shift a day.
 */
export function dayStarts(now: Date, count: number): number[] {
  const starts: number[] = [];
  for (let back = count - 1; back >= 0; back--) {
    const midnight = new Date(now.getFullYear(), now.getMonth(), now.getDate() - back);
    starts.push(floorToHour(midnight.getTime()));
  }
  return starts;
}

/** The output tokens of one day. */
export interface UsageDay {
  readonly start: number;
  readonly output: number;
}

/**
 * The output tokens of each day. An hour belongs to the last day that starts
 * at or before it, so an hour before the first day is left out. Each model
 * adds to the same day.
 */
export function outputByDay(hours: readonly UsageHour[], starts: readonly number[]): UsageDay[] {
  const days = starts.map((start) => ({ start, output: 0 }));
  for (const hour of hours) {
    const at = Date.parse(hour.hour);
    let index = -1;
    starts.forEach((start, i) => {
      if (start <= at) {
        index = i;
      }
    });
    const day = days[index];
    if (day !== undefined) {
      day.output += hour.output_tokens;
    }
  }
  return days;
}

/** The reply speed of some hours, and how many streamed replies it covers. */
export interface ReplySpeed {
  /** Output tokens per second, after the first token of each reply. */
  readonly speed: number;
  /** The streamed replies with a time that the speed is made of. */
  readonly replies: number;
}

/**
 * A field of an hour as a number, or null when the hour does not hold it. An
 * hour that an older build wrote has no decode fields, and a missing or
 * non-finite value is not a measure. Neither adds to a total.
 */
function measured(value: number | null | undefined): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

/**
 * The reply speed of some hours: the sum of the decode tokens over the sum of
 * the decode seconds. A mean of the hour speeds would weigh a short hour as
 * much as a long one, so the sums are divided once. An hour with a missing or
 * non-finite decode field adds nothing. Null when no streamed reply has a
 * time, so the page shows None and never a zero, NaN or Infinity.
 */
export function replySpeed(hours: readonly UsageHour[]): ReplySpeed | null {
  let tokens = 0;
  let seconds = 0;
  let replies = 0;
  for (const hour of hours) {
    const count = measured(hour.decode_requests);
    const decodeTokens = measured(hour.decode_tokens);
    const decodeSeconds = measured(hour.decode_seconds);
    if (count === null || decodeTokens === null || decodeSeconds === null) {
      continue;
    }
    tokens += decodeTokens;
    seconds += decodeSeconds;
    replies += count;
  }
  if (replies <= 0 || seconds <= 0) {
    return null;
  }
  return { speed: tokens / seconds, replies };
}

/** The replies of some hours that had no token counts. An hour without the field adds nothing. */
export function uncountedOf(hours: readonly UsageHour[]): number {
  return hours.reduce((sum, hour) => sum + (measured(hour.uncounted_requests) ?? 0), 0);
}

const compact = new Intl.NumberFormat("en", { notation: "compact", maximumSignificantDigits: 3 });

/** "213K", "1.42M": three significant digits at most. */
export function formatCompact(value: number): string {
  return compact.format(value);
}

/** The reply of the read of today, with the start of its day, which the page shows. */
export interface TodayUsage {
  /** The start of today: local midnight, cut to its hour. */
  readonly from: number;
  readonly answer: UsageHistoryResponse;
}

/**
 * Reads the hours from the start of today to now, while signed in and while
 * the page is shown. It is read again every HISTORY_EVERY_MS, and a tab that
 * shows again reads it at once when its data is older than that.
 */
export function useUsageToday(): UseQueryResult<TodayUsage> {
  const client = useApiClient();
  const state = useSessionState();
  const visible = usePageVisible();
  return useQuery({
    queryKey: [...queryKeys.usageHistory, "homeToday"],
    queryFn: async ({ signal }): Promise<TodayUsage> => {
      const now = new Date();
      const from = dayStarts(now, 1)[0] ?? floorToHour(now.getTime());
      const answer = await client.request<UsageHistoryResponse>("GET", "/usage/history", {
        signal,
        query: {
          [UsageFromParameter]: new Date(from).toISOString(),
          [UsageToParameter]: now.toISOString(),
        },
      });
      return { from, answer };
    },
    // Not gated on visibility: a tab that shows again reads once, through the
    // refetch that the stream starts when it resumes. The timer runs only while shown.
    enabled: state.kind === "signedIn",
    refetchInterval: visible ? HISTORY_EVERY_MS : false,
    staleTime: HISTORY_EVERY_MS,
    // A page that opens again reads today at once. The timer alone would show the
    // numbers of up to 30 seconds ago, as the fleet and the vitals do.
    refetchOnMount: "always",
  });
}

/**
 * Reads the hours of the past days of a range: from the start of the range up
 * to the start of today, which is excluded, so no hour counts twice. It waits
 * while today's start is not known. The past does not change, so it is not
 * polled.
 */
export function useUsagePast(range: UsageRange, todayStart: number | null): UseQueryResult<UsageHistoryResponse> {
  const client = useApiClient();
  const state = useSessionState();
  const queryClient = useQueryClient();
  const days = Number(range);
  const key = [...queryKeys.usageHistory, "homePast", range, todayStart];
  return useQuery({
    queryKey: key,
    queryFn: ({ signal }) => {
      // The past is final, so a copy under ten minutes old still holds. The stream
      // refetches every query when a tab shows again, and that must not read the past
      // again. A clear after the copy is the one exception: the copy then is no longer true.
      const copy = queryClient.getQueryState<UsageHistoryResponse>(key);
      const cleared = queryClient.getQueryData<number>(usageClearedKey) ?? 0;
      if (copy?.data !== undefined && copy.dataUpdatedAt > cleared && Date.now() - copy.dataUpdatedAt < PAST_STALE_MS) {
        return copy.data;
      }
      const noon = new Date((todayStart ?? 0) + 12 * HOUR_MS);
      const from = dayStarts(noon, days)[0] ?? 0;
      return client.request<UsageHistoryResponse>("GET", "/usage/history", {
        signal,
        query: {
          [UsageFromParameter]: new Date(from).toISOString(),
          [UsageToParameter]: new Date(todayStart ?? 0).toISOString(),
        },
      });
    },
    enabled: state.kind === "signedIn" && todayStart !== null,
    // No placeholder: a range that is not read yet must not show the hours of another range.
    staleTime: PAST_STALE_MS,
  });
}

/**
 * Reports whether the page has no usage to show: the history is off, or the
 * daemon has no usage service. Both hide the numbers and the chart.
 */
export function historyOff(today: { readonly data?: TodayUsage | undefined; readonly error: unknown; readonly isError: boolean }): boolean {
  return today.data?.answer.enabled === false || (today.isError && isNotAvailable(today.error));
}
