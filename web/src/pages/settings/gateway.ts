// The gateway settings as the Settings page reads them: the query, the
// save, and the rules that turn the form into a request.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  GatewayFieldHost,
  GatewayFieldOnDemandEngines,
  GatewayFieldPort,
  type GatewayEngine,
  type GatewaySettings,
  type GatewaySettingsRequest,
} from "../../api/types.gen";

/** The three choices of the address. */
export type AddressMode = "local" | "all" | "address";

/** The host of the choice "this machine only". The daemon also holds ::1 with it. */
export const HOST_LOCAL = "127.0.0.1";
/** The host of the choice "every address". */
export const HOST_ALL = "0.0.0.0";

/** Whether a host listens beyond this machine. The loopback hosts do not. */
export function listensBeyond(host: string): boolean {
  return !(host === "localhost" || host === "::1" || host.startsWith("127."));
}

/** Returns the choice that a saved host belongs to. */
export function modeOf(host: string): AddressMode {
  if (host === HOST_LOCAL || host === "::1") {
    return "local";
  }
  if (host === HOST_ALL) {
    return "all";
  }
  return "address";
}

/** Returns the host that a choice sends. The typed address is trimmed. */
export function hostOf(mode: AddressMode, typed: string): string {
  switch (mode) {
    case "local":
      return HOST_LOCAL;
    case "all":
      return HOST_ALL;
    default:
      return typed.trim();
  }
}

/** Reads the port field. Returns null when the text is not a whole number of at most five digits; the daemon checks the range. */
export function parsePort(text: string): number | null {
  const trimmed = text.trim();
  return /^\d{1,5}$/.test(trimmed) ? Number(trimmed) : null;
}

/** Returns the field that an error of the save names, or null. */
export function fieldOf(error: unknown): "host" | "port" | "engines" | null {
  if (!(error instanceof ApiError)) {
    return null;
  }
  const field = error.detail["field"];
  if (field === GatewayFieldHost) {
    return "host";
  }
  if (field === GatewayFieldOnDemandEngines) {
    return "engines";
  }
  return field === GatewayFieldPort ? "port" : null;
}

/**
 * Returns the engines whose models load on demand after a tick or an untick
 * of one box. The ticked engines keep the order of the choices; an engine
 * that has no box on the page stays in the list.
 */
export function toggleEngine(
  selected: readonly string[],
  choices: readonly GatewayEngine[],
  id: string,
  on: boolean,
): string[] {
  const shown = new Set(choices.map((choice) => choice.id));
  const kept = selected.filter((entry) => !shown.has(entry));
  const ticked = choices
    .map((choice) => choice.id)
    .filter((entry) => (entry === id ? on : selected.includes(entry)));
  return [...ticked, ...kept];
}

/** Reads GET /api/v1/settings/gateway while signed in. */
export function useGatewaySettings(): UseQueryResult<GatewaySettings> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.gatewaySettings,
    queryFn: ({ signal }) => client.request<GatewaySettings>("GET", "/settings/gateway", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/** PUT /api/v1/settings/gateway. The answer replaces the settings in the cache, and the meta is read again for its port. */
export function useSaveGateway(): UseMutationResult<GatewaySettings, unknown, GatewaySettingsRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: GatewaySettingsRequest) =>
      client.request<GatewaySettings>("PUT", "/settings/gateway", { body }),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.gatewaySettings, data);
      void queryClient.invalidateQueries({ queryKey: queryKeys.meta });
    },
  });
}
