// The usage as the Usage page reads it: the request log and the hourly
// totals of a span, read again on a timer while the page is shown, and the
// rules that turn the hours into the totals and the rows of the page.

import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  UsageAPIAnthropicMessages,
  UsageAPIOpenAIChat,
  UsageAPIOpenAICompletions,
  UsageFromParameter,
  UsageToParameter,
  type UsageAPI,
  type UsageHistoryResponse,
  type UsageHour,
  type UsageRequestsResponse,
} from "../../api/types.gen";
import type { StringKey } from "../../strings";
import { usePageVisible } from "../../vitals/vitalsData";

/** The spans that the page offers. */
export type Span = "today" | "week" | "month";

/** How often the page reads the request log again while it is shown, in milliseconds. */
export const REQUESTS_EVERY_MS = 5_000;

/** How often the page reads the hourly totals again while it is shown, in milliseconds. */
export const HISTORY_EVERY_MS = 30_000;

/** The command that turns the usage history on. The daemon reads the setting at its start. */
export const HISTORY_ON_COMMAND = "spork config set history.enabled true";

/** Returns the start of a span in local time: midnight today, six days before it, or 29 days before it. */
export function spanStart(span: Span, now: Date): Date {
  const start = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const days = span === "today" ? 0 : span === "week" ? 6 : 29;
  start.setDate(start.getDate() - days);
  return start;
}

/** The totals of a span. */
export interface UsageTotals {
  readonly requests: number;
  readonly errors: number;
  readonly prompt: number;
  readonly cached: number;
  readonly output: number;
}

/** Returns the sums of the hours. */
export function totalsOf(hours: readonly UsageHour[]): UsageTotals {
  return hours.reduce<UsageTotals>(
    (sum, hour) => ({
      requests: sum.requests + hour.requests,
      errors: sum.errors + hour.errors,
      prompt: sum.prompt + hour.prompt_tokens,
      cached: sum.cached + hour.cached_tokens,
      output: sum.output + hour.output_tokens,
    }),
    { requests: 0, errors: 0, prompt: 0, cached: 0, output: 0 },
  );
}

/** One row of the tokens by model. */
export interface ModelRow extends UsageTotals {
  readonly model: string;
}

/** Returns one row for each model: the model with the most tokens first, and models with equal tokens by name. */
export function byModel(hours: readonly UsageHour[]): ModelRow[] {
  const groups = new Map<string, UsageHour[]>();
  for (const hour of hours) {
    groups.set(hour.model, [...(groups.get(hour.model) ?? []), hour]);
  }
  return [...groups.entries()]
    .map(([model, list]) => ({ model, ...totalsOf(list) }))
    .sort((a, b) => b.prompt + b.output - (a.prompt + a.output) || a.model.localeCompare(b.model));
}

const speedTenth = new Intl.NumberFormat("en", { maximumFractionDigits: 1 });
const speedWhole = new Intl.NumberFormat("en", { maximumFractionDigits: 0 });

/**
 * A speed in tokens per second, as the page shows it: one decimal below 10,
 * and a whole number from 10 up, so the unit fits beside it. 9.96 shows as
 * "10", not "10.0". A speed above zero that rounds to zero shows as "<0.1".
 */
export function formatSpeed(value: number): string {
  if (value > 0 && value < 0.05) {
    return "<0.1";
  }
  return value < 9.95 ? speedTenth.format(value) : speedWhole.format(value);
}

/** Returns the share of prompt tokens that came from the cache, from 0 to 1, or null when there is no prompt token. */
export function cacheShare(cached: number, prompt: number): number | null {
  return prompt > 0 ? Math.min(1, Math.max(0, cached / prompt)) : null;
}

/** Returns the share of a part in a whole, from 0 to 1, or 0 when the whole is 0. */
export function shareOf(part: number, whole: number): number {
  return whole > 0 ? part / whole : 0;
}

/** Returns the key of the name of an API. */
export function apiKey(api: UsageAPI): StringKey {
  switch (api) {
    case UsageAPIOpenAIChat:
      return "usage.api.openaiChat";
    case UsageAPIOpenAICompletions:
      return "usage.api.openaiCompletions";
    case UsageAPIAnthropicMessages:
      return "usage.api.anthropicMessages";
    default:
      return "usage.api.other";
  }
}

const requestTime = new Intl.DateTimeFormat("en", {
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

/** Formats the time of a request in local time: "Jan 1, 00:09:00". It returns null for a time that cannot be read. */
export function formatRequestTime(iso: string): string | null {
  const at = new Date(iso);
  return Number.isNaN(at.getTime()) ? null : requestTime.format(at);
}

/** Reads the request log while signed in and while the page is shown, and again every REQUESTS_EVERY_MS. */
export function useUsageRequests(): UseQueryResult<UsageRequestsResponse> {
  const client = useApiClient();
  const state = useSessionState();
  const visible = usePageVisible();
  return useQuery({
    queryKey: queryKeys.usageRequests,
    queryFn: ({ signal }) => client.request<UsageRequestsResponse>("GET", "/usage/requests", { signal }),
    enabled: state.kind === "signedIn" && visible,
    refetchInterval: visible ? REQUESTS_EVERY_MS : false,
  });
}

/** Reads the hourly totals from the start of the span to now, as useUsageRequests reads the log, every HISTORY_EVERY_MS. */
export function useUsageHistory(span: Span): UseQueryResult<UsageHistoryResponse> {
  const client = useApiClient();
  const state = useSessionState();
  const visible = usePageVisible();
  return useQuery({
    queryKey: [...queryKeys.usageHistory, span],
    queryFn: ({ signal }) => {
      const now = new Date();
      return client.request<UsageHistoryResponse>("GET", "/usage/history", {
        signal,
        query: {
          [UsageFromParameter]: spanStart(span, now).toISOString(),
          [UsageToParameter]: now.toISOString(),
        },
      });
    },
    enabled: state.kind === "signedIn" && visible,
    refetchInterval: visible ? HISTORY_EVERY_MS : false,
  });
}

/** POST /api/v1/usage/clear. The log and the totals are read again after it. */
/** The time of the last clear, in the cache. A copy of the past read before it is no longer true. */
export const usageClearedKey = [...queryKeys.usageHistory, "cleared"] as const;

export function useClearUsage(): UseMutationResult<void, unknown, void> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => client.request<void>("POST", "/usage/clear"),
    onSettled: () => {
      queryClient.setQueryData(usageClearedKey, Date.now());
      void queryClient.invalidateQueries({ queryKey: queryKeys.usageRequests });
      void queryClient.invalidateQueries({ queryKey: queryKeys.usageHistory });
    },
  });
}
