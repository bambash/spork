// The memory fit of the catalog cards and of the load step. Go rates each
// variant as the library rates a model. This file reads the list of labels once
// for all cards, and the numbers of one variant when a person opens its section.
// The labels use the same words as the Models page, through the Serve helpers.

import { keepPreviousData, useQuery, type UseQueryResult } from "@tanstack/react-query";

import { ApiError } from "../../api/errors";
import { useApiClient, useSessionState } from "../../api/provider";
import {
  FitUnavailableEngineNotChecked,
  FitUnavailableMachineSettling,
  type Engine,
  type FitAnswer,
  type FitListResponse,
  type Instance,
} from "../../api/types.gen";
import { type Translate } from "../../strings";
import { FIT_SETTLING_MS, unavailableSentence } from "../serve/fit";
import { isActive, isNotAvailable } from "../serve/fleet";

/** The name of the fit model in the features of the meta. */
export const FIT_FEATURE = "fit";

const CATALOG_FIT_KEY = "catalog.fit";
const CATALOG_ANSWER_KEY = "catalog.fit.model";
/** The answers with no fresh reading after which the page stops asking. */
const SETTLING_ANSWERS = 6;

/**
 * The key of what the labels depend on: the instances that are active, and the
 * engines with their copies. It changes when an instance becomes active or stops
 * being active, and when an engine or a copy is added, removed, updated, checked
 * or made the default. So the labels are read once after each such change, and
 * not after a read of the engines that changed nothing.
 *
 * The reading that the labels use is the one from before a load, so a read at the
 * end of a load can give the same labels. That read costs one request and changes
 * nothing.
 */
export function fitKey(instances: readonly Instance[], engines: readonly Engine[]): string {
  return JSON.stringify([
    instances.filter(isActive).map((instance) => instance.id),
    engines.map((engine) => [
      engine.id,
      engine.state,
      engine.version,
      engine.installations.map((copy) => [copy.id, copy.version, copy.health, copy.default, copy.checked_at ?? null]),
    ]),
  ]);
}

/**
 * Reads GET /api/v1/catalog/fit while signed in and enabled. key comes from
 * fitKey, so the page asks again when the active instances, the engines or their
 * copies change. A daemon without the route gives an error, and the page shows no
 * label. While it is on, the list of the earlier key stays on screen until the new
 * list answers, so an open section keeps its height and Setup keeps its first
 * pick. While it is off, there is no list.
 */
export function useCatalogFit(enabled: boolean, key: string): UseQueryResult<FitListResponse> {
  const client = useApiClient();
  const state = useSessionState();
  const on = state.kind === "signedIn" && enabled;
  return useQuery({
    // Off, the query has a key of its own with no data. So no label of an earlier state shows,
    // and the labels are read again when the query is on again.
    queryKey: on ? [CATALOG_FIT_KEY, key] : [CATALOG_FIT_KEY, key, "off"],
    queryFn: ({ signal }) => client.request<FitListResponse>("GET", "/catalog/fit", { signal }),
    enabled: on,
    placeholderData: (previous) => (on ? previous : undefined),
    staleTime: Number.POSITIVE_INFINITY,
    // A kept answer of an earlier state would show again when the key returns.
    gcTime: 0,
    refetchOnWindowFocus: false,
    refetchOnMount: "always",
    retry: false,
    refetchInterval: (query) =>
      query.state.data?.models.some((entry) => entry.unavailable === FitUnavailableMachineSettling) === true &&
      query.state.dataUpdateCount < SETTLING_ANSWERS
        ? FIT_SETTLING_MS
        : false,
  });
}

/**
 * Reads the numbers of one catalog variant, from GET /api/v1/catalog/fit/{id},
 * while its section is open. Each open reads again, and the last numbers stay
 * on screen until the new ones come.
 */
export function useCatalogFitAnswer(id: string, enabled: boolean, key: string): UseQueryResult<FitAnswer> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [CATALOG_ANSWER_KEY, id, key],
    queryFn: ({ signal }) => client.request<FitAnswer>("GET", `/catalog/fit/${encodeURIComponent(id)}`, { signal }),
    enabled: state.kind === "signedIn" && enabled,
    placeholderData: keepPreviousData,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
    retry: false,
  });
}

/** Reports whether the daemon does not have the route of the labels. The cards then show no section. */
export function isFitMissing(error: unknown): boolean {
  return isNotAvailable(error) || (error instanceof ApiError && error.status === 404);
}

/** The words of a list entry that has no label: why the page shows no label. */
export function catalogFitReason(t: Translate, code: string): string {
  if (code === FitUnavailableMachineSettling) {
    return t("setup.model.fit.settling");
  }
  if (code === FitUnavailableEngineNotChecked) {
    return t("catalog.fit.noEngineCopy");
  }
  return unavailableSentence(t, code);
}
