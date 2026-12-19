// The proxy of the development server (`npm run dev`). The built workbench
// needs no proxy: the daemon serves it, so the page and the API share one
// origin.

import type { ProxyOptions } from "vite";

/** The headers of a request from the browser, as the proxy reads them. */
export interface BrowserRequest {
  readonly headers: Readonly<Record<string, string | readonly string[] | undefined>>;
}

/** The request that the proxy sends to the daemon. */
export interface DaemonRequest {
  setHeader(name: string, value: string): unknown;
}

/** The answer to the browser, or its socket, when the proxy fails. */
export interface BrowserAnswer {
  destroy(): unknown;
}

// The methods of the proxy that the rule calls. The full type of the proxy
// builds on the types of Node, and this project does not install them.
interface RequestEvents {
  on(
    event: "proxyReq",
    listener: (toDaemon: DaemonRequest, fromBrowser: BrowserRequest) => void,
  ): unknown;
  on(event: "error", listener: (error: unknown, fromBrowser: unknown, answer: BrowserAnswer) => void): unknown;
}

/**
 * Returns the address of the daemon for the dev server, from the value of
 * SPORK_DEV_DAEMON. The daemon answers on loopback only, over plain HTTP, so
 * any other value is a mistake and stops the dev server.
 */
export function daemonAddress(value: string | undefined, fallback: string): string {
  const text = value?.trim() ? value.trim() : fallback;
  let url: URL;
  try {
    url = new URL(text);
  } catch {
    throw new Error("SPORK_DEV_DAEMON is not an address.");
  }
  if (url.protocol !== "http:" || url.hostname !== "127.0.0.1" || url.port === "" || url.pathname !== "/") {
    throw new Error("SPORK_DEV_DAEMON must name the daemon by http, the host 127.0.0.1 and the control port, without a path.");
  }
  return url.origin;
}

/**
 * Returns the host that the page names in a session proof, or null when the
 * page must use its own host.
 *
 * The dev server sends the API on under the daemon's host, so the daemon
 * proves for that host. A build is served by the daemon, and the tests have
 * no daemon: both use the host of the page.
 */
export function devProofHost(command: "serve" | "build", mode: string, daemon: string): string | null {
  return command === "serve" && mode !== "test" ? new URL(daemon).host : null;
}

function single(value: string | readonly string[] | undefined): string | undefined {
  return typeof value === "string" ? value : undefined;
}

/**
 * Returns the Origin header to send to the daemon, or null to leave the
 * request as it is.
 *
 * The daemon refuses a request whose Origin header names another site
 * (docs/design.md 7.1). A page that the development server serves has the
 * origin of that server, so the proxy puts the origin of the daemon in its
 * place. A request from any other site keeps its Origin header, and the
 * daemon still refuses it: the proxy must not become a way around the check.
 *
 * @param origin The Origin header of the browser's request.
 * @param host The Host header of the browser's request: the address of the
 *   development server, as the browser knows it.
 * @param daemon The address of the daemon, such as `http://127.0.0.1:7776`.
 */
export function originForDaemon(
  origin: string | undefined,
  host: string | undefined,
  daemon: string,
): string | null {
  if (!origin || !host) {
    return null;
  }
  let sender: URL;
  try {
    sender = new URL(origin);
  } catch {
    // A page without an origin of its own sends the word "null".
    return null;
  }
  return sender.host.toLowerCase() === host.toLowerCase() ? new URL(daemon).origin : null;
}

/**
 * Returns the proxy rule that sends a path of the development server to the
 * daemon.
 *
 * The daemon answers only a request that names the daemon in its Host header
 * and, when it has an Origin header, in that too. The browser names the
 * development server in both, so the rule rewrites them.
 *
 * @param daemon The address of the daemon, such as `http://127.0.0.1:7776`.
 */
export function daemonProxy(daemon: string): ProxyOptions {
  return {
    target: daemon,
    // Sets the Host header to the address of the daemon.
    changeOrigin: true,
    configure(proxy) {
      (proxy as unknown as RequestEvents).on("proxyReq", (toDaemon, fromBrowser) => {
        const origin = originForDaemon(
          single(fromBrowser.headers.origin),
          single(fromBrowser.headers.host),
          daemon,
        );
        if (origin !== null) {
          toDaemon.setHeader("origin", origin);
        }
      });
      // Without a daemon the proxy would answer 502 in plain text, which the
      // page must read as an answer of another program. A build gets no
      // answer at all in that case, and so does the page here.
      (proxy as unknown as RequestEvents).on("error", (_error, _fromBrowser, answer) => {
        answer.destroy();
      });
    },
  };
}
