import { useEffect, useState, type ReactNode } from "react";

import { useSessionState } from "../api/provider";
import { LinuxWordsContext } from "../strings";
import { useOnLinux } from "./vitalsData";

/**
 * Gives the words of Linux to the pages inside it, when the vitals name Linux.
 * It mounts inside the API provider. It shares the history read of the
 * masthead, so it adds no request when the masthead is mounted, and it reads
 * the history itself when it is not.
 *
 * The reader mounts only while a session is signed in, so a signed-out page
 * holds no history query. The children keep their place when it mounts and
 * unmounts.
 */
export function LinuxWords({ children }: { readonly children: ReactNode }) {
  const signedIn = useSessionState().kind === "signedIn";
  const [linux, setLinux] = useState(false);
  // A sign-out forgets the answer, so a later sign-in starts without it.
  if (!signedIn && linux) {
    setLinux(false);
  }
  return (
    <LinuxWordsContext.Provider value={signedIn && linux}>
      {signedIn ? <HistoryReader onLinux={setLinux} /> : null}
      {children}
    </LinuxWordsContext.Provider>
  );
}

/** Reads the history of the vitals for the Linux words. It renders nothing. */
function HistoryReader({ onLinux }: { readonly onLinux: (linux: boolean) => void }) {
  const linux = useOnLinux();
  useEffect(() => {
    onLinux(linux);
  }, [linux, onLinux]);
  return null;
}
