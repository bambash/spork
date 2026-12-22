// Tests of the decisions of the browser check. Run them with node --test.
// They need no browser, no network and no daemon.

import assert from "node:assert/strict";
import { test } from "node:test";

import {
  formVerdict,
  isPolicyFailure,
  isStartFailure,
  loginRefused,
  noteLine,
  noteRoute,
  policyMatches,
  reportOrder,
  splitNotes,
} from "./classify.mjs";

const logged = (status, path, source = "network") => ({
  kind: "log",
  source,
  text: `Failed to load resource: the server responded with a status of ${status} (Status)`,
  url: `http://127.0.0.1:7776${path}`,
});

const violation = {
  kind: "log",
  source: "security",
  text: "Refused to connect to 'https://example.invalid/' because it violates the following Content Security Policy directive: \"connect-src 'self'\".",
  url: "http://127.0.0.1:7776/discover",
};

test("a 503 under the API is a note in the demo mode, with the route and no query", () => {
  const f = { ...logged(503, "/api/v1/settings/models?x=1") };
  assert.equal(noteRoute(f, "demo"), "/api/v1/settings/models");
});

test("a 503 is a failure in the fake mode, where the fake answers 404", () => {
  assert.equal(noteRoute(logged(503, "/api/v1/prep"), "fake"), null);
});

test("a 404 under the API is a failure in every mode, so the fake must model the route", () => {
  assert.equal(noteRoute(logged(404, "/api/v1/models/fit"), "fake"), null);
  assert.equal(noteRoute(logged(404, "/api/v1/models/fit"), "demo"), null);
});

test("an error outside the API stays a failure, whatever its status", () => {
  assert.equal(noteRoute(logged(503, "/assets/app.js"), "demo"), null);
  assert.equal(noteRoute(logged(503, "/"), "demo"), null);
});

test("a policy violation is never a note, whatever its address", () => {
  assert.equal(isPolicyFailure(violation), true);
  const underAPI = { ...violation, url: "http://127.0.0.1:7776/api/v1/prep" };
  assert.equal(noteRoute({ ...underAPI, text: "status of 503 " }, "demo"), null);
});

test("an exception and a console error are failures in both modes", () => {
  const exception = { kind: "exception", source: undefined, text: "TypeError: x", url: undefined };
  const consoleError = { kind: "console", source: undefined, text: "status of 503 (/api/v1/prep)", url: undefined };
  for (const mode of ["demo", "fake"]) {
    assert.equal(noteRoute(exception, mode), null);
    assert.equal(noteRoute(consoleError, mode), null);
  }
});

test("splitNotes keeps the failures that count and sums the notes by route", () => {
  const tally = { count: 0, routes: new Set() };
  const kept = splitNotes(
    [logged(503, "/api/v1/prep"), logged(503, "/api/v1/prep"), logged(503, "/api/v1/settings/models"), violation],
    "demo",
    tally,
  );
  assert.deepEqual(kept, [violation]);
  assert.equal(tally.count, 3);
  assert.deepEqual([...tally.routes].sort(), ["/api/v1/prep", "/api/v1/settings/models"]);
});

test("noteLine sorts the routes and names the status of the mode", () => {
  const tally = { count: 2, routes: new Set(["/api/v1/prep", "/api/v1/engines/x"]) };
  assert.equal(
    noteLine(tally, "demo"),
    "note: the demo daemon answered 503 for 2 request(s) to routes that it does not model: /api/v1/engines/x, /api/v1/prep",
  );
});

test("reportOrder puts the violations first and keeps the order of the rest", () => {
  const first = { kind: "console", source: undefined, text: "a", url: undefined };
  const second = { kind: "exception", source: undefined, text: "b", url: undefined };
  assert.deepEqual(reportOrder([first, violation, second]), [violation, first, second]);
});

test("the search form is a failure in the fake run and a note in the demo run", () => {
  assert.equal(formVerdict("fake", true), "ok");
  assert.equal(formVerdict("demo", true), "ok");
  assert.equal(formVerdict("fake", false), "fail");
  assert.equal(formVerdict("demo", false), "note");
});

test("a 401 under the API means the login code was not accepted", () => {
  assert.equal(loginRefused([logged(401, "/api/v1/auth/session")]), true);
  assert.equal(loginRefused([logged(401, "/assets/x.js")]), false);
  assert.equal(loginRefused([logged(503, "/api/v1/auth/session")]), false);
});

test("only a browser that did not open its debugging port is retried", () => {
  assert.equal(isStartFailure(new Error("the browser /x did not open its debugging port")), true);
  assert.equal(isStartFailure(new Error("no Edge or Chrome found")), false);
  assert.equal(isStartFailure(new Error("cannot connect to the browser")), false);
  assert.equal(isStartFailure(undefined), false);
});

test("in the daemon mode every error under the API is a failure, a 503 and a 404 alike", () => {
  assert.equal(noteRoute(logged(503, "/api/v1/prep"), "daemon"), null);
  assert.equal(noteRoute(logged(404, "/api/v1/models/fit"), "daemon"), null);
});

test("the search form of the daemon mode is skipped, not submitted, and missing is a failure", () => {
  assert.equal(formVerdict("daemon", true), "skip");
  assert.equal(formVerdict("daemon", false), "fail");
});

test("the policy of the daemon must equal the policy of the Go source exactly", () => {
  const expected = "default-src 'none'; script-src 'self'; connect-src 'self'";
  assert.equal(policyMatches(expected, expected), true);
  assert.equal(policyMatches(expected.replace("script-src 'self'", "script-src 'self' 'unsafe-inline'"), expected), false);
  assert.equal(policyMatches(expected.replace("connect-src 'self'", "connect-src *"), expected), false);
  assert.equal(policyMatches(null, expected), false);
  assert.equal(policyMatches("", ""), false);
});
