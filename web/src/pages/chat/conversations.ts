// The list of the kept conversations, as the chat page reads it, and the delete
// of one of them. The list is the query of the daemon; the event of the chats
// topic marks it stale (queries.ts).

import { useMutation, useQuery, useQueryClient, type UseMutationResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { queryKeys } from "../../api/queries";
import { useApiClient, useMeta, useSessionState } from "../../api/provider";
import {
  CodeChatNotFound,
  type ConversationList,
  type ConversationSummary,
} from "../../api/types.gen";
import { isNotAvailable } from "../serve/fleet";

/** The name of the conversations in the features of the daemon. */
export const CHATS_FEATURE = "chats";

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
