// The sign-in with the workbench password, as the sign-in page uses it.

import { useCallback, useEffect, useState } from "react";

import { useApi, useSessionState } from "../../api/provider";
import { OPEN_ROUTE_TIMEOUT_MS, type PasswordOutcome } from "../../api/session";
import type { Ping } from "../../api/types.gen";

/** Reports whether the daemon takes a password: the ping says so. It asks only while the browser is signed out. The answer is no data of a session, so it stays out of the query cache, which a sign-out empties. */
export function usePasswordSignInOn(): boolean {
  const { client } = useApi();
  const state = useSessionState();
  const signedOut = state.kind === "signedOut";
  const [on, setOn] = useState(false);
  useEffect(() => {
    if (!signedOut) {
      return;
    }
    const abort = new AbortController();
    client
      .request<Ping>("GET", "/ping", { auth: false, signal: abort.signal, timeoutMs: OPEN_ROUTE_TIMEOUT_MS })
      .then((ping) => {
        if (!abort.signal.aborted) {
          setOn(ping.password_sign_in === true);
        }
      })
      .catch(() => {
        if (!abort.signal.aborted) {
          setOn(false);
        }
      });
    return () => abort.abort();
  }, [client, signedOut]);
  return signedOut && on;
}

/** Returns the function that signs this browser in with the password. */
export function useSignInWithPassword(): (password: string) => Promise<PasswordOutcome> {
  const { session } = useApi();
  return useCallback((password: string) => session.signInWithPassword(password), [session]);
}
