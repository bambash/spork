// The fake daemon of the workbench tests, for the browser check of the content
// security policy. The check serves the built workbench and answers its API
// from here. Nothing here talks to a real daemon, and nothing here opens a
// connection: the fake answers in memory.
//
// check.mjs bundles this file with Vite and imports the bundle. The fake is
// the one of the tests, with the invented data of the site screenshots.

import { FakeDaemon } from "../../web/src/test/fakeDaemon";
import { seed } from "../site-shots/workbench/seed";

const daemon = new FakeDaemon();
seed(daemon);

/** Answers a request to the API. The path holds the query string. */
export const fetch = (path: string, init: RequestInit): Promise<Response> => daemon.fetch(path, init);

/**
 * Makes a session for the page at the host, and returns its token. The
 * workbench proves the session for the host of the page, so the host is
 * set first.
 */
export function signIn(host: string): string {
  daemon.host = host;
  return daemon.newSession();
}
