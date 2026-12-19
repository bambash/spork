// The API keys of the gateway as the Settings page reads them: the query,
// the create, the revoke, and the field of an error. The value of a new key
// stays in the state of its mutation, never in the query cache.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  GatewayKeyFieldName,
  GatewayKeyFieldScope,
  type GatewayScopeInference,
  type GatewayScopeInferenceModels,
  type GatewayKey,
  type GatewayKeyCreated,
  type GatewayKeyCreateRequest,
  type GatewayKeyList,
} from "../../api/types.gen";

/** The scope of a key, as the form chooses it. */
export type KeyScope = typeof GatewayScopeInference | typeof GatewayScopeInferenceModels;

/** Reads GET /api/v1/gateway/keys while signed in. */
export function useGatewayKeys(): UseQueryResult<GatewayKeyList> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.gatewayKeys,
    queryFn: ({ signal }) => client.request<GatewayKeyList>("GET", "/gateway/keys", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/** POST /api/v1/gateway/keys. The list is read again; the value is only in the result of the mutation. */
export function useCreateKey(): UseMutationResult<GatewayKeyCreated, unknown, GatewayKeyCreateRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: GatewayKeyCreateRequest) => client.request<GatewayKeyCreated>("POST", "/gateway/keys", { body }),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: queryKeys.gatewayKeys }),
  });
}

/** DELETE /api/v1/gateway/keys/{id}. The list is read again after a revoke and after a refusal. */
export function useRevokeKey(): UseMutationResult<GatewayKey, unknown, string> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => client.request<GatewayKey>("DELETE", `/gateway/keys/${encodeURIComponent(id)}`),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: queryKeys.gatewayKeys }),
  });
}

/** Returns the field that an error of the create names, or null. */
export function keyFieldOf(error: unknown): "name" | "scope" | null {
  if (!(error instanceof ApiError)) {
    return null;
  }
  const field = error.detail["field"];
  if (field === GatewayKeyFieldName) {
    return "name";
  }
  return field === GatewayKeyFieldScope ? "scope" : null;
}
