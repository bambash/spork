// The setting of the conversations that the Settings page reads and sets: whether
// the daemon keeps them, and how many it keeps. The list of the Chat page is the
// same data; a change of either one marks both as stale.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useMeta, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import type { ChatSettings, ChatSettingsRequest } from "../../api/types.gen";
import { CHATS_FEATURE } from "../chat/conversations";

/** Reports whether the daemon has the conversations. */
export function useChatFeatureEnabled(): boolean {
  return useMeta().data?.features.includes(CHATS_FEATURE) ?? false;
}

/** Reads GET /api/v1/settings/chat. */
export function useChatSettings(): UseQueryResult<ChatSettings> {
  const client = useApiClient();
  const state = useSessionState();
  const enabled = useChatFeatureEnabled();
  return useQuery({
    queryKey: queryKeys.chatSettings,
    queryFn: ({ signal }) => client.request<ChatSettings>("GET", "/settings/chat", { signal }),
    enabled: state.kind === "signedIn" && enabled,
  });
}

/** PUT /api/v1/settings/chat. The answer replaces the setting in the cache, and the list is read again. */
export function useSaveChatSettings(): UseMutationResult<ChatSettings, unknown, ChatSettingsRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: ChatSettingsRequest) => client.request<ChatSettings>("PUT", "/settings/chat", { body }),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.chatSettings, data);
      void queryClient.invalidateQueries({ queryKey: queryKeys.chats });
    },
  });
}

/** DELETE /api/v1/chats: every kept conversation. Both the list and the count are read again after it. */
export function useDeleteAllConversations(): UseMutationResult<void, unknown, void> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => client.request<void>("DELETE", "/chats"),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.chats });
      void queryClient.invalidateQueries({ queryKey: queryKeys.chatSettings });
    },
  });
}
