// The catalog as the Discover tab shows it: the read of the catalog, and
// the rules that turn a variant, its speeds and its sources into text.
//
// The catalog ships inside Spork and does not change while it runs, so the
// page reads it once.

import { useQuery, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useSessionState } from "../../api/provider";
import { queryKeys } from "../../api/queries";
import {
  CatalogWorkloadConversation,
  CatalogWorkloadPrompt,
  CatalogWorkloadProse,
  CatalogWorkloadStructured,
  type Catalog,
  type CatalogDownload,
  type CatalogMeasurement,
  type CatalogProvenance,
  type CatalogSpeed,
  type CatalogVariant,
  type CatalogWorkload,
  type HubDownloadRequest,
} from "../../api/types.gen";
import type { StringKey, Translate } from "../../strings";
import { formatAmount } from "../../ui/format";

/** The name of the catalog in the features of the meta. */
export const CATALOG_FEATURE = "catalog";

/** The workloads in the order of the columns of a speed table, with the key of each header. */
export const WORKLOADS: readonly (readonly [CatalogWorkload, StringKey])[] = [
  [CatalogWorkloadConversation, "catalog.workload.conversation"],
  [CatalogWorkloadStructured, "catalog.workload.structured"],
  [CatalogWorkloadProse, "catalog.workload.prose"],
  [CatalogWorkloadPrompt, "catalog.workload.prompt"],
];

/** Reads GET /api/v1/catalog while signed in and enabled. */
export function useCatalog(enabled: boolean): UseQueryResult<Catalog> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: queryKeys.catalog,
    queryFn: ({ signal }) => client.request<Catalog>("GET", "/catalog", { signal }),
    enabled: state.kind === "signedIn" && enabled,
  });
}

/**
 * Returns the name of a format of the catalog in the words of the Hub search:
 * "Pack", "GGUF", "Safetensors". The values are those of Model.Format. A
 * format that the page does not know shows as it is.
 */
export function formatText(t: Translate, format: string): string {
  switch (format) {
    case "basalt_pack":
      return t("discover.format.pack");
    case "gguf":
      return t("discover.format.gguf");
    case "safetensors":
      return t("discover.format.safetensors");
    default:
      return format;
  }
}

/** Returns the title of a variant: "Q4_K_M, GGUF", or the format alone when the variant has no quantisation. */
export function variantTitle(t: Translate, variant: CatalogVariant): string {
  const format = formatText(t, variant.format);
  return variant.quant === "" ? format : t("catalog.variant.title", { quant: variant.quant, format });
}

/** Returns the name of the source of a claim: the field-note ID, or else the name of the other source. */
export function sourceName(provenance: CatalogProvenance): string {
  return provenance.field_note !== "" ? provenance.field_note : provenance.source;
}

/** Returns the source of a claim as a line: "Source: FN-39". */
export function sourceText(t: Translate, provenance: CatalogProvenance): string {
  return t("catalog.source", { source: sourceName(provenance) });
}

/**
 * Returns where a set of speeds was measured: "Testbook 14, llamacpp b1234".
 * The header starts the row, so a leading article is capitalised. Only the
 * article changes: the name of a product keeps its own letters.
 */
export function measuredOnText(t: Translate, measurement: CatalogMeasurement): string {
  const device = measurement.device.replace(/^an? /, (article) => article.charAt(0).toUpperCase() + article.slice(1));
  if (measurement.engine_version === "") {
    return t("catalog.measuredOn.noVersion", { device, engine: measurement.engine });
  }
  return t("catalog.measuredOn", {
    device,
    engine: measurement.engine,
    version: measurement.engine_version,
  });
}

/** Returns the speed of a workload in a measurement, or undefined when it was not measured. */
export function speedOf(measurement: CatalogMeasurement, workload: CatalogWorkload): CatalogSpeed | undefined {
  return measurement.speeds.find((speed) => speed.workload === workload);
}

/**
 * Returns a speed in tokens per second as text, without the unit: "42.5", or
 * a range as "1,500 to 1,800". A speed that is missing or cannot be right
 * shows as "No reading yet".
 */
export function tokensText(t: Translate, speed: CatalogSpeed | undefined): string {
  if (speed === undefined || !Number.isFinite(speed.tokens_per_second) || speed.tokens_per_second < 0) {
    return t("reading.none");
  }
  const low = speed.tokens_per_second;
  const high = speed.tokens_per_second_high;
  if (Number.isFinite(high) && high > low) {
    return t("catalog.speed.range", { low: formatAmount(low), high: formatAmount(high) });
  }
  return formatAmount(low);
}

/** Returns the request that downloads the source of a variant: the same request that the repo view sends for a choice. */
export function catalogRequest(download: CatalogDownload): HubDownloadRequest {
  return { repo: download.repo, revision: download.revision, choice: download.choice };
}