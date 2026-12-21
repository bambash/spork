// The reads of the setup page. Each read is one that the workbench makes
// elsewhere: this file only gathers them, so the steps see one view, and a
// step that fails can be read again.

import { useQuery, type UseQueryResult } from "@tanstack/react-query";

import { useApiClient, useMeta, useSessionState } from "../../api/provider";
import type { MachineProfile } from "../../api/types.gen";
import { useEngines } from "../engines/engineData";
import { useIntegrations } from "../integrations/integrationData";
import { useModelFolders } from "../models/library";
import { isNotAvailable, useFleet, useModels } from "../serve/fleet";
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

/** The part of a query that the steps take: its data, whether it failed, whether the daemon does not offer it. */
function read<T>(query: { readonly data: T | undefined; readonly isError: boolean; readonly error: unknown }): Read<T> {
  const off = query.isError && isNotAvailable(query.error);
  return { data: query.data, failed: query.isError && !off, off, error: query.error };
}

/** The view of the setup page, and the way to read each failed part again. */
export interface SetupReads {
  readonly view: SetupView;
  /** Reads again the read that a step shows. A step with no read has a no-op. */
  readonly retry: Readonly<Record<StepId, () => void>>;
  /** Reads the meta again, for a page that failed. */
  readonly retryPage: () => void;
}

/** The reads of the setup page, with the choices of this visit. */
export function useSetupReads(skipped: readonly StepId[], replied: boolean): SetupReads {
  const meta = useMeta();
  const engines = useEngines();
  const models = useModels();
  const folders = useModelFolders();
  const fleet = useFleet();
  const integrations = useIntegrations();
  const machine = useMachineProfile(meta.data?.features.includes(MACHINE_FEATURE) ?? false);
  const view = setupView({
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
  return {
    view,
    retry: {
      engine: () => void engines.refetch(),
      folder: () => void folders.refetch(),
      model: () => void models.refetch(),
      load: () => void fleet.refetch(),
      reply: () => undefined,
      connect: () => void integrations.refetch(),
    },
    retryPage: () => void meta.refetch(),
  };
}
