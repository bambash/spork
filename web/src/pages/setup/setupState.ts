// The choices that the person makes in setup, kept by the daemon at
// /api/v1/setup: Not now, Finish, a first reply in setup, and the skipped
// steps. What is done still comes from the other reads. Nothing goes into
// the storage of the browser, so a second device sees the same choices.

import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseMutationResult,
  type UseQueryResult,
} from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import type { SetupRequest, SetupState } from "../../api/types.gen";
import { showFirstSteps, type FirstStepsView } from "../home/firstStepsData";
import { STEP_IDS, type StepId } from "./setupData";

/** The key of the saved choices in the query cache. Home and the setup page share it. */
export const setupStateKey = ["setup", "state"] as const;

/** A change to the saved choices: it takes the state that the daemon holds now, and gives the whole new state. */
export type SetupChange = (state: SetupState) => SetupRequest;

/** Reads GET /api/v1/setup while signed in. */
export function useSetupState(): UseQueryResult<SetupState> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: setupStateKey,
    queryFn: ({ signal }) => client.request<SetupState>("GET", "/setup", { signal }),
    enabled: state.kind === "signedIn",
  });
}

/**
 * Saves one change with PUT /api/v1/setup. The PUT replaces the whole state,
 * so the save reads the state just before it and changes only its own part.
 * A choice made on another device stays, and when two devices save at once
 * the last write wins. The saves of one page run one after the other. The
 * answer replaces the choices in the cache, so no read follows.
 */
export function useSaveSetupState(): UseMutationResult<SetupState, unknown, SetupChange> {
  const client = useApiClient();
  const queryClient = useQueryClient();
  return useMutation({
    scope: { id: "setup-state" },
    mutationFn: async (change: SetupChange) => {
      const before = await client.request<SetupState>("GET", "/setup");
      return client.request<SetupState>("PUT", "/setup", { body: change(before) });
    },
    onSuccess: (data) => {
      queryClient.setQueryData(setupStateKey, data);
    },
  });
}

/** The skipped steps of a saved state, in step order. A name that this workbench does not know is left out. */
export function skippedOf(state: SetupState | undefined): StepId[] {
  const skipped = state?.skipped ?? [];
  return STEP_IDS.filter((id) => skipped.includes(id));
}

/** The request that keeps a state as it is. */
export function requestOf(state: SetupState): SetupRequest {
  return { dismissed: state.dismissed, finished: state.finished, replied: state.replied, skipped: skippedOf(state) };
}

/** Skips a step, or with `skip` false takes it out of the skipped steps. */
export function withSkipped(id: StepId, skip: boolean): SetupChange {
  return (state) => {
    const rest = skippedOf(state).filter((item) => item !== id);
    return { ...requestOf(state), skipped: skip ? STEP_IDS.filter((item) => item === id || rest.includes(item)) : rest };
  };
}

/** Not now on the invite of Home. */
export const markDismissed: SetupChange = (state) => ({ ...requestOf(state), dismissed: true });

/** Finish on the setup page. */
export const markFinished: SetupChange = (state) => ({ ...requestOf(state), finished: true });

/** A first reply that finished on the setup page. */
export const markReplied: SetupChange = (state) => ({ ...requestOf(state), replied: true });

/**
 * Reports whether Home invites the person to setup. It needs the saved
 * choices: a read that waits or failed gives no invite, so setup never holds
 * Home up. Not now and Finish end the invite. Demo mode (the hidden view of
 * the first steps) invites until one of them, so each demo shows it. Else
 * the invite shows on a first run only: while an engine or a model that a
 * working engine serves is missing.
 */
export function inviteShows(view: FirstStepsView, state: SetupState | undefined): boolean {
  if (state === undefined || state.dismissed || state.finished) {
    return false;
  }
  if (view.kind === "hidden") {
    return true;
  }
  return view.kind === "steps" && showFirstSteps(view.steps);
}
