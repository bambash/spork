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

/** The shape of an IPv4 address in the 127 network: four numbers of one to three digits. */
const LOOPBACK_IPV4 = /^127\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/;

/**
 * Reports whether the host of the page is a loopback address, where nobody
 * else can watch the connection. The comparison is case sensitive: a browser
 * writes a host name in lower case, so an upper-case name counts as not loopback,
 * which only means the warning shows.
 */
export function isLoopbackHost(host: string): boolean {
  const name = host.startsWith("[") ? host.slice(0, host.indexOf("]") + 1) : host.replace(/:\d+$/, "");
  if (name === "localhost" || name === "[::1]") {
    return true;
  }
  const match = LOOPBACK_IPV4.exec(name);
  return match !== null && match.slice(1).every((part) => Number(part) <= 255);
}
