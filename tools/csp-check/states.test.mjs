// Tests of the sign-in states of the browser check. Run them with node --test.
// They need no browser, no network and no daemon.

import assert from "node:assert/strict";
import { test } from "node:test";

import { signInStates, stateAddress, stateFailures } from "./states.mjs";

const RAIL = `document.querySelector('nav[aria-label="Main"]') !== null`;

const logged = (status, path = "/api/v1/auth/session") => ({
  kind: "log",
  source: "network",
  text: `Failed to load resource: the server responded with a status of ${status} (Unauthorized)`,
  url: `http://127.0.0.1:7776${path}#code=invented`,
});

const violation = {
  kind: "log",
  source: "security",
  text: "Refused to apply inline style because it violates the following Content Security Policy directive: \"style-src 'self'\". status of 401 here too",
  url: "http://127.0.0.1:7776/",
};

test("stateFailures drops a network log entry that the state expects, and keeps one with another status", () => {
  const kept = stateFailures([logged(401), logged(503)], /status of 401 /);
  assert.deepEqual(kept, [logged(503)]);
});

test("stateFailures keeps a policy violation whose text also matches the expectation", () => {
  assert.deepEqual(stateFailures([violation], /status of 401 /), [violation]);
});

test("stateFailures keeps an exception and a console error", () => {
  const exception = { kind: "exception", source: undefined, text: "status of 401 (x)", url: undefined };
  const consoleError = { kind: "console", source: undefined, text: "status of 401 (x)", url: undefined };
  assert.deepEqual(stateFailures([exception, consoleError], /status of 401 /), [exception, consoleError]);
});

test("stateFailures with no expectation keeps everything", () => {
  const all = [logged(401), violation];
  assert.deepEqual(stateFailures(all, null), all);
});

test("stateAddress puts the query before the fragment, and gives each state its own address", () => {
  const states = signInStates(RAIL);
  const code = states.find((state) => state.name === "code");
  const address = stateAddress("http://127.0.0.1:9000", code, { newCode: () => "invented-code" });
  assert.equal(address, "http://127.0.0.1:9000/?theme=linen&state=code#code=invented-code");
  const refused = states.find((state) => state.name === "code-refused");
  assert.equal(
    stateAddress("http://127.0.0.1:9000", refused),
    "http://127.0.0.1:9000/?theme=linen&state=code-refused#code=not-a-code",
  );
});

test("state names are unique, and the last state is the sign-in with a code", () => {
  const names = signInStates(RAIL).map((state) => state.name);
  assert.equal(new Set(names).size, names.length);
  assert.equal(names.at(-1), "code");
  assert.equal(names.length, 9);
});

test("every state has a ready check, and no state holds a code in its name", () => {
  for (const state of signInStates(RAIL)) {
    assert.equal(typeof state.ready, "string", state.name);
    assert.doesNotMatch(state.name, /#|code=/, state.name);
  }
});
