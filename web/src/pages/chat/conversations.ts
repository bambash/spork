// The list of the kept conversations, as the chat page reads it, and the delete
// of one of them. The list is the query of the daemon; the event of the chats
// topic marks it stale (queries.ts).

import { useMutation, useQuery, useQueryClient, type UseMutationResult } from "@tanstack/react-query";
import { useCallback } from "react";

import { ApiError } from "../../api/errors";
import { queryKeys } from "../../api/queries";
import { useApiClient, useMeta, useSessionState } from "../../api/provider";
import {
  CodeChatNotFound,
  type Conversation,
  type ConversationList,
  type ConversationSaveRequest,
  type ConversationSummary,
} from "../../api/types.gen";
import { isNotAvailable } from "../serve/fleet";

/** The name of the conversations in the features of the daemon. */
export const CHATS_FEATURE = "chats";

// A write or a read of one conversation that gets no answer must end.
const WAIT_MS = 30_000;

/**
 * What the page knows of the store.
 * - checking: not known yet.
 * - unavailable: a daemon without the store, or one that does not answer it.
 * - off and on: the setting of chat.keep_history.
 * - failed: the list could not be read, so nothing is written.
 */
export type HistoryMode = "checking" | "unavailable" | "off" | "on" | "failed";

/** The list of the conversations, and what the page knows of it. */
export interface ChatHistory {
  readonly mode: HistoryMode;
  readonly chats: readonly ConversationSummary[];
  /** When the list was read, in milliseconds. The day groups count from it. */
  readonly readAt: number;
  readonly error: unknown;
  readonly retry: () => void;
}

const NO_CHATS: readonly ConversationSummary[] = [];

/** Reads the list of the conversations, and tells what the page may do with it. */
export function useChatHistory(): ChatHistory {
  const client = useApiClient();
  const state = useSessionState();
  const meta = useMeta();
  const enabled = meta.data?.features.includes(CHATS_FEATURE) === true;
  const list = useQuery({
    queryKey: queryKeys.chats,
    queryFn: ({ signal }) => client.request<ConversationList>("GET", "/chats", { signal }),
    enabled: state.kind === "signedIn" && enabled,
  });

  let mode: HistoryMode = "checking";
  if (list.data !== undefined) {
    mode = list.data.keep_history ? "on" : "off";
  } else if (meta.isError || (meta.isSuccess && !enabled) || (list.isError && isNotAvailable(list.error))) {
    mode = "unavailable";
  } else if (list.isError) {
    mode = "failed";
  }
  return {
    mode,
    chats: list.data?.chats ?? NO_CHATS,
    readAt: list.dataUpdatedAt,
    error: list.error,
    retry: () => {
      void list.refetch();
    },
  };
}

/** DELETE /api/v1/chats/{id}. The row goes from the list at once; a conversation that is gone already counts as deleted. */
export function useDeleteConversation(): UseMutationResult<void, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) => {
      try {
        await client.request<void>("DELETE", `/chats/${encodeURIComponent(id)}`);
      } catch (error) {
        if (!(error instanceof ApiError && error.code === CodeChatNotFound)) {
          throw error;
        }
      }
    },
    onSuccess: (_data, id) => {
      queryClient.setQueryData<ConversationList>(queryKeys.chats, (list) =>
        list === undefined ? list : { ...list, chats: list.chats.filter((chat) => chat.id !== id) },
      );
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.chats });
    },
  });
}

/**
 * The conversations whose title holds the text, in the order of the list. The
 * case does not count, and the message text is never searched. Nothing is sent.
 */
export function filterChats(chats: readonly ConversationSummary[], text: string): readonly ConversationSummary[] {
  const needle = text.trim().toLowerCase();
  if (needle === "") {
    return chats;
  }
  return chats.filter((chat) => chat.title.toLowerCase().includes(needle));
}

/**
 * Renames a conversation that the page does not hold open. It reads the
 * conversation, then saves its title with the revision it read, and keeps its messages.
 * A refusal rejects the promise and changes nothing.
 */
export function useRenameConversation(): (id: string, title: string) => Promise<void> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useCallback(
    async (id: string, title: string): Promise<void> => {
      const path = `/chats/${encodeURIComponent(id)}`;
      try {
        const current = await client.request<Conversation>("GET", path, { timeoutMs: WAIT_MS });
        const request = {
          revision: current.revision,
          title,
          model: current.model,
          messages: current.messages,
        } satisfies ConversationSaveRequest;
        await client.request<ConversationSummary>("PUT", path, { body: request, timeoutMs: WAIT_MS });
      } finally {
        void queryClient.invalidateQueries({ queryKey: queryKeys.chats });
      }
    },
    [client, queryClient],
  );
}

/** A day of the list: the conversations changed on it, in the order of the list. */
export interface DayGroup {
  /** The local day as "2026-01-01", or "undated" for a time that does not read. */
  readonly key: string;
  /** "today" also holds the days after today, which the clock of this machine can show. */
  readonly day: "today" | "yesterday" | "date" | "undated";
  readonly date: Date;
  readonly chats: readonly ConversationSummary[];
}

// The local day of a time, as a key. It does not depend on the time zone of the text.
function dayKey(date: Date): string {
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return `${date.getFullYear()}-${month}-${day}`;
}

/**
 * Groups the conversations by the local day of their last change. The
 * order of the list stays, so the newest change comes first. A time that
 * does not read goes into an undated group.
 */
export function dayGroups(chats: readonly ConversationSummary[], now: number): DayGroup[] {
  const today = new Date(now);
  const yesterday = new Date(today.getFullYear(), today.getMonth(), today.getDate() - 1);
  const todayKey = dayKey(today);
  const groups = new Map<string, Pending>();
  for (const chat of chats) {
    const stamp = new Date(chat.updated_at);
    const dated = Number.isNaN(stamp.getTime());
    // A day after today counts as today, so the clock of the machine cannot split a group.
    const key = dated ? "undated" : dayKey(stamp) >= todayKey ? todayKey : dayKey(stamp);
    const group = groups.get(key);
    if (group !== undefined) {
      group.chats.push(chat);
      continue;
    }
    groups.set(key, { key, ...headingOf(key, stamp, today, yesterday), chats: [chat] });
  }
  return [...groups.values()];
}

// A group under construction. Its chats are added while the list is read.
interface Pending {
  key: string;
  day: DayGroup["day"];
  date: Date;
  chats: ConversationSummary[];
}

// The heading of a group, by its key.
function headingOf(key: string, stamp: Date, today: Date, yesterday: Date): Pick<DayGroup, "day" | "date"> {
  if (key === "undated") {
    return { day: "undated", date: stamp };
  }
  if (key === dayKey(today)) {
    return { day: "today", date: today };
  }
  if (key === dayKey(yesterday)) {
    return { day: "yesterday", date: yesterday };
  }
  return { day: "date", date: new Date(stamp.getFullYear(), stamp.getMonth(), stamp.getDate()) };
}
