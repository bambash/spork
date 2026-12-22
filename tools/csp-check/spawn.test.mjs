// Tests of the daemon run of the browser check. Run them with node --test.
// They start no daemon, no browser and no network.

import assert from "node:assert/strict";
import { test } from "node:test";

import { EventEmitter } from "node:events";

import { childEnv, guardRun, lastLines, parseRunFile, PLATFORM_REFUSAL, platformRefusal, RESERVED_PORTS } from "./spawn.mjs";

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

test("only Linux may start the run: every other platform is refused before it starts", () => {
  assert.equal(platformRefusal("linux"), null);
  for (const platform of ["win32", "darwin", "freebsd", "sunos", "aix"]) {
    assert.equal(platformRefusal(platform), PLATFORM_REFUSAL, platform);
  }
  assert.match(PLATFORM_REFUSAL, /Linux only/);
});

/** A fake child: a handle with a kill that is recorded, and no process behind it. */
function fakeChild() {
  const child = new EventEmitter();
  child.exitCode = null;
  child.signalCode = null;
  child.kills = [];
  child.kill = (signal) => {
    child.kills.push(signal);
    return true;
  };
  return child;
}

/** A fake process: listeners and a recorded exit, and no real handler. */
function fakeProcess() {
  const proc = new EventEmitter();
  proc.exits = [];
  return proc;
}

test("a signal stops the child by its handle, removes the folder, and leaves with a code other than 0", () => {
  for (const [signal, code] of [["SIGINT", 130], ["SIGTERM", 143], ["SIGHUP", 129]]) {
    const child = fakeChild();
    const proc = fakeProcess();
    const removed = [];
    const guard = guardRun({
      getChild: () => child,
      root: "/tmp/csp-root",
      proc,
      remove: (path) => removed.push(path),
      leave: (exitCode) => proc.exits.push(exitCode),
    });
    proc.emit(signal);
    assert.deepEqual(child.kills, ["SIGKILL"], signal);
    assert.deepEqual(removed, ["/tmp/csp-root"], signal);
    assert.deepEqual(proc.exits, [code], signal);
    assert.notEqual(code, 0);
    guard.release();
  }
});

test("an exit of Node kills the child by its handle and removes the folder", () => {
  const child = fakeChild();
  const proc = fakeProcess();
  const removed = [];
  const guard = guardRun({ getChild: () => child, root: "/tmp/csp-root", proc, remove: (path) => removed.push(path), leave: () => {} });
  proc.emit("exit", 0);
  assert.deepEqual(child.kills, ["SIGKILL"]);
  assert.deepEqual(removed, ["/tmp/csp-root"]);
  guard.release();
});

test("a child that already ended is not killed again", () => {
  const child = fakeChild();
  child.exitCode = 0;
  const proc = fakeProcess();
  const guard = guardRun({ getChild: () => child, root: "/tmp/csp-root", proc, remove: () => {}, leave: () => {} });
  proc.emit("SIGTERM");
  assert.deepEqual(child.kills, []);
  guard.release();
});

test("release removes every handler of the guard", () => {
  const proc = fakeProcess();
  const guard = guardRun({ getChild: () => null, root: null, proc, remove: () => {}, leave: () => {} });
  for (const signal of ["SIGINT", "SIGTERM", "SIGHUP", "exit"]) {
    assert.equal(proc.listenerCount(signal), 1, signal);
  }
  guard.release();
  for (const signal of ["SIGINT", "SIGTERM", "SIGHUP", "exit"]) {
    assert.equal(proc.listenerCount(signal), 0, signal);
  }
});
