import { describe, expect, test, vi } from "vitest";

import { daemonProxy, originForDaemon, type BrowserRequest, type DaemonRequest } from "./devProxy";
import config from "./vite.config";

const DAEMON = "http://127.0.0.1:7776";

describe("the configuration of the dev server and the build", () => {
  test("sends the API to the daemon, and nothing else", () => {
    // The session is a bearer token in a header. No other route of the
    // daemon belongs to the workbench.
    expect(Object.keys(config.server?.proxy ?? {})).toEqual(["/api"]);
  });

  test("never puts a file into the page as a data: address", () => {
    expect(config.build?.assetsInlineLimit).toBe(0);
  });
});

describe("originForDaemon", () => {
  test.each([
    ["http://localhost:5173", "localhost:5173"],
    ["http://127.0.0.1:5173", "127.0.0.1:5173"],
    ["http://[::1]:5173", "[::1]:5173"],
    ["http://LOCALHOST:5173", "localhost:5173"],
    ["http://localhost", "localhost"],
  ])("puts the origin of the daemon in place of %s, the page of the server at %s", (origin, host) => {
    expect(originForDaemon(origin, host, DAEMON)).toBe(DAEMON);
  });

  test.each([
    ["another site", "https://example.com", "localhost:5173"],
    ["another port of the same machine", "http://localhost:3000", "localhost:5173"],
    ["another name of the same machine", "http://127.0.0.1:5173", "localhost:5173"],
    ["a site that only starts like the server", "http://localhost:5173.example.com", "localhost:5173"],
    ["a page without an origin", "null", "localhost:5173"],
    ["a value that is no address", "not an origin", "localhost:5173"],
  ])("leaves the header of %s alone", (_case, origin, host) => {
    expect(originForDaemon(origin, host, DAEMON)).toBeNull();
  });

  test("leaves a request without an Origin header without one", () => {
    expect(originForDaemon(undefined, "localhost:5173", DAEMON)).toBeNull();
    expect(originForDaemon("", "localhost:5173", DAEMON)).toBeNull();
  });

  test("does nothing when the request names no host", () => {
    expect(originForDaemon("http://localhost:5173", undefined, DAEMON)).toBeNull();
  });

  test("gives the origin of the daemon, without a path", () => {
    expect(originForDaemon("http://localhost:5173", "localhost:5173", `${DAEMON}/api/`)).toBe(DAEMON);
  });
});

describe("daemonProxy", () => {
  type Listener = (toDaemon: DaemonRequest, fromBrowser: BrowserRequest) => void;
  type Proxy = Parameters<NonNullable<ReturnType<typeof daemonProxy>["configure"]>>[0];

  /** Sets the rule up on a stand-in for the proxy and returns what it listens for. */
  function listeners(): Map<string, Listener> {
    const found = new Map<string, Listener>();
    const rule = daemonProxy(DAEMON);
    const proxy = { on: (event: string, listener: Listener) => found.set(event, listener) };
    rule.configure?.(proxy as unknown as Proxy, rule);
    return found;
  }

  function send(headers: BrowserRequest["headers"]) {
    const setHeader = vi.fn();
    listeners().get("proxyReq")?.({ setHeader }, { headers });
    return setHeader;
  }

  test("sends the request to the daemon, with the Host header of the daemon", () => {
    const rule = daemonProxy(DAEMON);
    expect(rule.target).toBe(DAEMON);
    expect(rule.changeOrigin).toBe(true);
  });

  test("listens for each request to the daemon", () => {
    expect([...listeners().keys()]).toEqual(["proxyReq"]);
  });

  test("rewrites the Origin header of a request from its own page", () => {
    const setHeader = send({ host: "localhost:5173", origin: "http://localhost:5173" });
    expect(setHeader).toHaveBeenCalledTimes(1);
    expect(setHeader).toHaveBeenCalledWith("origin", DAEMON);
  });

  test("adds no Origin header to a request that has none", () => {
    expect(send({ host: "localhost:5173" })).not.toHaveBeenCalled();
  });

  test("keeps the Origin header of a request from another site", () => {
    expect(send({ host: "localhost:5173", origin: "https://example.com" })).not.toHaveBeenCalled();
  });

  test("keeps a header that came more than once", () => {
    const twice = ["http://localhost:5173", "https://example.com"];
    expect(send({ host: "localhost:5173", origin: twice })).not.toHaveBeenCalled();
  });
});
