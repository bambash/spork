// The notifications as the workbench reads and changes them, and the helpers
// that read the event of the topic "notification".

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import type { ApiClient } from "../api/client";
import { useApiClient, useMeta, useSessionState } from "../api/provider";
import { queryKeys } from "../api/queries";
import type { NotificationChange, NotificationEntry, NotificationList } from "../api/types.gen";
import type { Translate } from "../strings";
import { formatDate } from "../ui/format";

/** The name of the notifications in the features of the daemon. */
export const NOTIFICATIONS_FEATURE = "notifications";

/** Reports whether the daemon keeps notifications. */
export function useNotificationsEnabled(): boolean {
  return useMeta().data?.features.includes(NOTIFICATIONS_FEATURE) ?? false;
}

/** Reads GET /api/v1/notifications while signed in to a daemon that keeps them. */
export function useNotifications(): UseQueryResult<NotificationList> {
  const client = useApiClient();
  const state = useSessionState();
  const enabled = useNotificationsEnabled();
  return useQuery({
    queryKey: queryKeys.notifications,
    queryFn: ({ signal }) => client.request<NotificationList>("GET", "/notifications", { signal }),
    enabled: state.kind === "signedIn" && enabled,
  });
}

/** A change whose answer is the list: the answer replaces the list in the cache. */
function useListChange<V>(send: (client: ApiClient, variables: V) => Promise<NotificationList>): UseMutationResult<NotificationList, unknown, V> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (variables: V) => send(client, variables),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.notifications, data);
    },
    onError: () => {
      // A notification that is gone (another tab dismissed it) or a daemon that failed: read the list again.
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications });
    },
  });
}

/** POST /api/v1/notifications/{id}/read. */
export function useMarkRead(): UseMutationResult<NotificationList, unknown, string> {
  return useListChange<string>((client, id) =>
    client.request<NotificationList>("POST", `/notifications/${encodeURIComponent(id)}/read`),
  );
}

/** POST /api/v1/notifications/read. */
export function useMarkAllRead(): UseMutationResult<NotificationList, unknown, void> {
  return useListChange<void>((client) => client.request<NotificationList>("POST", "/notifications/read"));
}

/** DELETE /api/v1/notifications/{id}. */
export function useDismiss(): UseMutationResult<NotificationList, unknown, string> {
  return useListChange<string>((client, id) =>
    client.request<NotificationList>("DELETE", `/notifications/${encodeURIComponent(id)}`),
  );
}

/** DELETE /api/v1/notifications. */
export function useDismissAll(): UseMutationResult<NotificationList, unknown, void> {
  return useListChange<void>((client) => client.request<NotificationList>("DELETE", "/notifications"));
}

/** Reports whether a value has the form of a NotificationEntry. */
export function isEntry(value: unknown): value is NotificationEntry {
  if (typeof value !== "object" || value === null) {
    return false;
  }
  const v = value as Record<string, unknown>;
  return (
    typeof v["id"] === "string" &&
    typeof v["kind"] === "string" &&
    typeof v["severity"] === "string" &&
    typeof v["created_at"] === "string" &&
    typeof v["read"] === "boolean" &&
    typeof v["target"] === "string" &&
    typeof v["action"] === "string" &&
    typeof v["params"] === "object" &&
    v["params"] !== null &&
    Object.values(v["params"] as Record<string, unknown>).every((param) => typeof param === "string")
  );
}

/** Returns the data of an event of the topic "notification", or null for data of another form. */
export function asChange(data: unknown): NotificationChange | null {
  if (typeof data !== "object" || data === null) {
    return null;
  }
  const v = data as Record<string, unknown>;
  const change = v["change"];
  const id = v["id"];
  if (typeof change !== "string" || typeof id !== "string") {
    return null;
  }
  const entry = v["entry"];
  return { change, id, entry: isEntry(entry) ? entry : null };
}

/** Says how long ago a notification came: "Just now", "5 min ago", "3 h ago", then the date. */
export function ageText(t: Translate, createdAt: string, now: number): string {
  const at = Date.parse(createdAt);
  if (Number.isNaN(at)) {
    return "";
  }
  const minutes = Math.floor((now - at) / 60_000);
  if (minutes < 1) {
    return t("notify.age.now");
  }
  if (minutes < 60) {
    return t("notify.age.minutes", { minutes });
  }
  const hours = Math.floor(minutes / 60);
  if (hours < 24) {
    return t("notify.age.hours", { hours });
  }
  return formatDate(new Date(at)) ?? "";
}
