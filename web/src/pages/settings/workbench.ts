// The workbench address and the workbench password as the Settings page
// reads and changes them.

import { useMutation, useQuery, useQueryClient, type UseMutationResult, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CodeLocalSessionRequired,
  ControlFieldAddresses,
  ControlFieldHost,
  ControlFieldPort,
  type ControlSettings,
  type ControlSettingsRequest,
  type PasswordRequest,
} from "../../api/types.gen";
import type { Translate } from "../../strings";

/** The host of "this machine only". */
export const HOST_THIS_MACHINE = "127.0.0.1";
/** The host of "every network address". */
export const HOST_EVERY_ADDRESS = "0.0.0.0";
/** The least number of characters of a new password. */
export const PASSWORD_MIN_CHARACTERS = 12;
/** The most bytes of a password. */
export const PASSWORD_MAX_BYTES = 256;

/** The two choices of the address. */
export type WorkbenchMode = "local" | "all";

/** Returns the choice that a saved host belongs to. Any host but 0.0.0.0 is this machine only. */
export function modeOfHost(host: string): WorkbenchMode {
  return host === HOST_EVERY_ADDRESS ? "all" : "local";
}

/** Returns the host that a choice sends. */
export function hostOfMode(mode: WorkbenchMode): string {
  return mode === "all" ? HOST_EVERY_ADDRESS : HOST_THIS_MACHINE;
}

/** Returns what is wrong with a new password and its repeat, or null. The daemon checks the same rules. */
export function passwordProblem(first: string, second: string): "short" | "long" | "mismatch" | null {
  if ([...first].length < PASSWORD_MIN_CHARACTERS) {
    return "short";
  }
  if (new TextEncoder().encode(first).length > PASSWORD_MAX_BYTES) {
    return "long";
  }
  return first === second ? null : "mismatch";
}

/**
 * Splits the text of the addresses field at commas and white space. Each entry
 * is trimmed, and an empty entry is left out. The daemon judges each entry; the
 * page does not.
 */
export function splitAddresses(text: string): string[] {
  return text.split(/[\s,]+/).filter((entry) => entry !== "");
}

/** Reports whether two lists of addresses hold the same entries in the same order. */
export function sameAddresses(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((entry, index) => entry === b[index]);
}

/** Returns the daemon's message about the further addresses with the name of the field in the place of the setting. */
export function addressesMessage(t: Translate, message: string): string {
  return message.replaceAll("network.addresses", t("settings.workbench.addresses.name"));
}

/** Reports whether a save of the typed text takes away the listed address that the page is open through. Null text is an untouched field. */
export function removesOpenAddress(saved: readonly string[], typed: string | null, hostname: string): boolean {
  return typed !== null && saved.includes(hostname) && !splitAddresses(typed).includes(hostname);
}

/** Returns the field that an error of the save names, or null. */
export function controlFieldOf(error: unknown): "host" | "port" | "addresses" | null {
  if (!(error instanceof ApiError)) {
    return null;
  }
  const field = error.detail["field"];
  if (field === ControlFieldHost) {
    return "host";
  }
  if (field === ControlFieldAddresses) {
    return "addresses";
  }
  return field === ControlFieldPort ? "port" : null;
}

/** Reports whether the daemon refused because this session was made on another device. */
export function isLocalRefusal(error: unknown): boolean {
  return error instanceof ApiError && error.code === CodeLocalSessionRequired;
}

/** Reads GET /api/v1/settings/control while signed in. */
export function useControlSettings(): UseQueryResult<ControlSettings> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.controlSettings,
    queryFn: ({ signal }) => client.request<ControlSettings>("GET", "/settings/control", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/** PUT /api/v1/settings/control. The answer replaces the settings in the cache. */
export function useSaveControl(): UseMutationResult<ControlSettings, unknown, ControlSettingsRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: ControlSettingsRequest) => client.request<ControlSettings>("PUT", "/settings/control", { body }),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.controlSettings, data);
    },
    onError: (error) => {
      // A refusal of another device means the saved values may have moved on: read them again.
      if (isLocalRefusal(error)) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.controlSettings });
      }
    },
  });
}

/** PUT /api/v1/auth/password. The settings are read again for password_set. */
export function useSetPassword(): UseMutationResult<void, unknown, PasswordRequest> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: PasswordRequest) => client.request<void>("PUT", "/auth/password", { body }),
    // The variables of a mutation hold the password, so the cache must not keep them.
    gcTime: 0,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.controlSettings });
    },
    onError: (error) => {
      if (isLocalRefusal(error)) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.controlSettings });
      }
    },
  });
}

/** DELETE /api/v1/auth/password. The settings are read again for password_set. */
export function useClearPassword(): UseMutationResult<void, unknown, void> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => client.request<void>("DELETE", "/auth/password"),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.controlSettings });
    },
    onError: (error) => {
      if (isLocalRefusal(error)) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.controlSettings });
      }
    },
  });
}
