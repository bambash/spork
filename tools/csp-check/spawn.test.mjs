// Tests of the daemon run of the browser check. Run them with node --test.
// They start no daemon, no browser and no network.

import assert from "node:assert/strict";
import { test } from "node:test";

import { childEnv, lastLines, parseRunFile, platformRefusal, RESERVED_PORTS, WINDOWS_REFUSAL } from "./spawn.mjs";

const runFile = (addr) => JSON.stringify({ control_addr: addr, pid: 1 });

test("parseRunFile returns the origin of a 127.0.0.1 address", () => {
  assert.deepEqual(parseRunFile(runFile("127.0.0.1:41234")), { origin: "http://127.0.0.1:41234" });
});

test("parseRunFile refuses another host", () => {
  for (const addr of ["0.0.0.0:41234", "192.168.1.5:41234", "localhost:41234", "[::1]:41234"]) {
    assert.throws(() => parseRunFile(runFile(addr)), /names no 127\.0\.0\.1 address/, addr);
  }
});

test("parseRunFile refuses each reserved port", () => {
  for (const port of [...RESERVED_PORTS]) {
    assert.throws(() => parseRunFile(runFile(`127.0.0.1:${port}`)), /reserved port/, String(port));
  }
  for (const port of [8000, 8001, 8765]) assert.ok(RESERVED_PORTS.has(port));
});

test("parseRunFile refuses a port of 0 and a port above 65535", () => {
  assert.throws(() => parseRunFile(runFile("127.0.0.1:0")), /outside 1 to 65535/);
  assert.throws(() => parseRunFile(runFile("127.0.0.1:65536")), /names no 127|outside/);
});

test("parseRunFile refuses text that is not JSON, and quotes nothing of it", () => {
  const secret = "invented-secret-text {";
  assert.throws(
    () => parseRunFile(secret),
    (error) => /not JSON/.test(error.message) && !error.message.includes("invented-secret"),
  );
});

test("childEnv has exactly the five names, also when the runner holds tokens", () => {
  const saved = { HF: process.env.HF_TOKEN, GH: process.env.GITHUB_TOKEN };
  process.env.HF_TOKEN = "invented-hf-value";
  process.env.GITHUB_TOKEN = "invented-github-value";
  try {
    const env = childEnv("/tmp/csp-root");
    assert.deepEqual(Object.keys(env).sort(), ["HOME", "LANG", "PATH", "SPORK_HOME", "TMPDIR"]);
    assert.equal(env.PATH, "/usr/bin:/bin");
    assert.ok(!Object.values(env).some((value) => String(value).includes("invented-")));
  } finally {
    if (saved.HF === undefined) delete process.env.HF_TOKEN;
    else process.env.HF_TOKEN = saved.HF;
    if (saved.GH === undefined) delete process.env.GITHUB_TOKEN;
    else process.env.GITHUB_TOKEN = saved.GH;
  }
});

test("childEnv keeps the home of the daemon inside the root", () => {
  const env = childEnv("/tmp/csp-root");
  assert.ok(env.SPORK_HOME.includes("csp-root"));
  assert.ok(env.HOME.includes("csp-root"));
});

test("lastLines removes a login code from the text of an error", () => {
  const text = "a line\nopen http://127.0.0.1:9/#code=invented-code-value now\n";
  assert.ok(!lastLines(text).includes("invented-code-value"));
  assert.match(lastLines(text), /#code=\[removed\]/);
});

test("a run on Windows is refused before it starts, and a run on Linux may start", () => {
  assert.equal(platformRefusal("win32"), WINDOWS_REFUSAL);
  assert.equal(platformRefusal("linux"), null);
  assert.equal(platformRefusal("darwin"), null);
});
