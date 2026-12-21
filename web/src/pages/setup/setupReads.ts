// The reads of the setup page. Each read is one that the workbench makes
// elsewhere: this file only gathers them, so the steps see one view.

import { useQuery, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useMeta, useSessionState } from "../../api/provider";
import type { MachineProfile } from "../../api/types.gen";
import { useEngines } from "../engines/engineData";
import { useIntegrations } from "../integrations/integrationData";
import { useModelFolders } from "../models/library";
import { useFleet, useModels } from "../serve/fleet";
import { setupView, type Read, type SetupView, type StepId } from "./setupData";

/** The name of the machine route in the features of the meta. */
export const MACHINE_FEATURE = "machine";

/** The key of the machine profile in the query cache. The setup page owns it. */
const machineKey = ["setup", "machine"] as const;

/** Reads GET /api/v1/machine while signed in and enabled. The free space of the models disk comes from it. */
export function useMachineProfile(enabled: boolean): UseQueryResult<MachineProfile> {
  const client = useApiClient();
  const state = useSessionState();
  return useQuery({
    queryKey: machineKey,
    queryFn: ({ signal }) => client.request<MachineProfile>("GET", "/machine", { signal }),
    enabled: state.kind === "signedIn" && enabled,
  });
}

/** Turns a query into the read that the steps take: its data, and whether it failed. */
function read<T>(query: { readonly data: T | undefined; readonly isError: boolean }): Read<T> {
  return { data: query.data, failed: query.isError };
}

/** The view of the setup page: every read it needs, with the choices of this visit. */
export function useSetupView(skipped: readonly StepId[], replied: boolean): SetupView {
  const meta = useMeta();
  const engines = useEngines();
  const models = useModels();
  const folders = useModelFolders();
  const fleet = useFleet();
  const integrations = useIntegrations();
  const machine = useMachineProfile(meta.data?.features.includes(MACHINE_FEATURE) ?? false);
  return setupView({
    meta: read(meta),
    engines: read(engines),
    models: read(models),
    folders: read(folders),
    fleet: read(fleet),
    integrations: read(integrations),
    machine: machine.data,
    skipped,
    replied,
  });
}

