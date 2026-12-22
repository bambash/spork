import type { ReactNode } from "react";

import { LinuxWordsContext } from "../strings";
import { useOnLinux } from "./vitalsData";

/**
 * Gives the words of Linux to the pages inside it, when the history of the
 * vitals names Linux. It mounts inside the API provider. The masthead fills
 * the history, so this component sends no request of its own.
 */
export function LinuxWords({ children }: { readonly children: ReactNode }) {
  const linux = useOnLinux();
  return <LinuxWordsContext.Provider value={linux}>{children}</LinuxWordsContext.Provider>;
}
