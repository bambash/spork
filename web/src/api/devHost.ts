// The host that the session proof names.
//
// The proof covers the Host header that reached the daemon. A build is served
// by the daemon, so that is the host of the page. The dev server sends the API
// on to the daemon under the daemon's own host, which vite.config.ts puts here
// from the same setting that the proxy uses. A build and the tests get null.

declare const __SPORK_DEV_PROOF_HOST__: string | null | undefined;

/** Returns the host that a proof must name. */
export function proofHost(pageHost: string): string {
  const dev = typeof __SPORK_DEV_PROOF_HOST__ === "string" ? __SPORK_DEV_PROOF_HOST__ : null;
  return dev ?? pageHost;
}
