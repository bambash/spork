// The workbench against the fake daemon of the tests, for the screenshots of
// the site. Nothing here talks to a real daemon: the page's fetch is the fake
// daemon's, and a request to another origin fails.

import { SESSION_KEY } from "../../../web/src/api/session";
import { FakeDaemon } from "../../../web/src/test/fakeDaemon";
import { seed } from "./seed";

const daemon = new FakeDaemon();
seed(daemon);
// The proof of the session names the host of the page.
daemon.host = window.location.host;

window.fetch = (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
  const address = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
  const url = new URL(address, window.location.href);
  if (url.origin !== window.location.origin) {
    return Promise.reject(new TypeError("The screenshot page makes no request to another origin."));
  }
  return daemon.fetch(url.pathname + url.search, init ?? {});
};
window.localStorage.setItem(SESSION_KEY, daemon.newSession());

// main.tsx creates the API with the fetch above and renders the workbench.
await import("../../../web/src/main.tsx");
