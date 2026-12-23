// The word of a loaded model whose engine does not serve now. A row and a card
// show it in place of Loaded.

import { EngineFaultStarting, EngineFaultStopped, InstanceReady, type Instance } from "../../api/types.gen";
import type { StringKey } from "../../strings";

/** The word for a loaded model whose engine does not serve now, or null. */
export function faultWord(instance: Instance | null): StringKey | null {
  if (instance === null || instance.state !== InstanceReady) {
    return null;
  }
  switch (instance.engine_fault?.phase) {
    case EngineFaultStopped:
      return "models.state.engineStopped";
    case EngineFaultStarting:
      return "models.state.engineStarting";
    default:
      return null;
  }
}
