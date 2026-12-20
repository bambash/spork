// The daily check for engine updates as the Settings page reads and sets it.

import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";

import { useApiClient, useMeta, useSessionState } from "../../api/provider";
import type { UpdateSettings, UpdateSettingsRequest } from "../../api/types.gen";

/** The name of the check in the features of the daemon. */
export const UPDATE_CHECK_FEATURE = "update_check";
/** The query key of GET /api/v1/settings/updates. */
export const UPDATE_SETTINGS_KEY = ["settings.updates"] as const;

/** Reports whether the daemon has the check. */
export function useUpdateCheckEnabled(): boolean {
  return useMeta().data?.features.includes(UPDATE_CHECK_FEATURE) ?? false;
}

/** Reads GET /api/v1/settings/updates. */
export function useUpdateSettings(): UseQueryResult<UpdateSettings> {
  const client = useApiClient();
  const state = useSessionState();
  const enabled = useUpdateCheckEnabled();
  return useQuery({
    queryKey: UPDATE_SETTINGS_KEY,
    queryFn: ({ signal }) => client.request<UpdateSettings>("GET", "/settings/updates", { signal }),
    enabled: state.kind === "signedIn" && enabled,
  });
}

/** PUT /api/v1/settings/updates. The answer replaces the settings in the cache. */
export function useSaveUpdates(): UseMutationResult<UpdateSettings, unknown, UpdateSettingsRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: UpdateSettingsRequest) => client.request<UpdateSettings>("PUT", "/settings/updates", { body }),
    onSuccess: (data) => {
      queryClient.setQueryData(UPDATE_SETTINGS_KEY, data);
    },
  });
}
