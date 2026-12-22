// The fit of the catalog picks before a download. The Go route rates each
// variant as the library rates a model; this file reads the route. Its labels
// use the same words as the load step, through the Serve helpers.

import { useQuery, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import { FitUnavailableMachineSettling, type FitListResponse } from "../../api/types.gen";
import { FIT_SETTLING_MS } from "../serve/fit";

/** The name of the fit model in the features of the meta. */
export const FIT_FEATURE = "fit";

const CATALOG_FIT_KEY = "catalog.fit";
/** The answers with no fresh reading after which the page stops asking. */
const SETTLING_ANSWERS = 6;

/**
 * Reads GET /api/v1/catalog/fit while signed in and enabled. modelActive is part
 * of the key, so the page asks again when a load starts or ends. A daemon
 * without the route gives an error, and the page shows no label.
 */
export function useCatalogFit(enabled: boolean, modelActive: boolean): UseQueryResult<FitListResponse> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: [CATALOG_FIT_KEY, modelActive],
    queryFn: ({ signal }) => client.request<FitListResponse>("GET", "/catalog/fit", { signal }),
    enabled: state.kind === "signedIn" && enabled,
    staleTime: Number.POSITIVE_INFINITY,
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
