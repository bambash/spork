// Tests of the end of a daemon run. Run them with node --test. They use fakes:
// no daemon, no browser and no process.

import assert from "node:assert/strict";
import { test } from "node:test";

import { closeWithin, endRun, PASSED_LINE, runVerdict } from "./runend.mjs";

const okWork = async () => ({ bad: 0, pages: 14 });

/** Runs the end of a run with the given fakes, and returns the verdict and the lines it logged. */
async function ending({ work = okWork, stop = async () => {}, close = async () => {} } = {}) {
  const lines = [];
  const run = await endRun({ work, stop, close, log: (line) => lines.push(line) });
  return { verdict: runVerdict(run), lines };
}

test("a clean run passes, and the passed line prints only after a good stop", async () => {
  const { verdict, lines } = await ending();
  assert.equal(verdict.code, 0);
  assert.equal(verdict.line, PASSED_LINE(14));
  assert.deepEqual(lines, []);
});

test("a stop that throws fails the run and prints no passed line", async () => {
  const { verdict, lines } = await ending({ stop: async () => { throw new Error("the daemon did not stop"); } });
  assert.equal(verdict.code, 1);
  assert.doesNotMatch(verdict.line, /passed/);
  assert.deepEqual(lines, ["FAIL daemon: the daemon did not stop"]);
});

test("a stop that reports an error line of the daemon fails the run", async () => {
  const { verdict } = await ending({
    stop: async () => { throw new Error("the daemon logged 1 error(s): level=ERROR msg=x"); },
  });
  assert.equal(verdict.code, 1);
  assert.doesNotMatch(verdict.line, /passed/);
});

test("a stop with an exit code other than 0, or a SIGKILL, fails the run", async () => {
  for (const message of [
    "the daemon did not end with exit code 0 after the stop: exit code 2, signal null",
    "the daemon did not end with exit code 0 after the stop: exit code null, signal SIGKILL",
  ]) {
    const { verdict } = await ending({ stop: async () => { throw new Error(message); } });
    assert.equal(verdict.code, 1, message);
    assert.doesNotMatch(verdict.line, /passed/);
  }
});

test("a run that stopped with a failed check fails, with no passed line", async () => {
  const { verdict } = await ending({ work: async () => ({ bad: 2, pages: 14 }) });
  assert.equal(verdict.code, 1);
  assert.doesNotMatch(verdict.line, /passed/);
});

test("a work that throws fails the run, and the daemon is still stopped", async () => {
  let stopped = 0;
  const { verdict, lines } = await ending({
    work: async () => { throw new Error("the browser did not start"); },
    stop: async () => { stopped++; },
  });
  assert.equal(verdict.code, 1);
  assert.equal(stopped, 1);
  assert.deepEqual(lines, ["FAIL daemon: the run stopped: the browser did not start"]);
});

test("the daemon is stopped before the browser closes, and a failed close still fails the run", async () => {
  const order = [];
  const { verdict, lines } = await ending({
    stop: async () => { order.push("stop"); },
    close: async () => { order.push("close"); throw new Error("the browser is gone"); },
  });
  assert.deepEqual(order, ["stop", "close"]);
  assert.equal(verdict.code, 1);
  assert.doesNotMatch(verdict.line, /passed/);
  assert.deepEqual(lines, ["FAIL browser: the browser is gone"]);
});

test("a failed stop still lets the browser close", async () => {
  let closed = 0;
  await ending({ stop: async () => { throw new Error("no"); }, close: async () => { closed++; } });
  assert.equal(closed, 1);
});

test("a browser that never closes is cut off by its time limit", async () => {
  await assert.rejects(
    closeWithin(() => new Promise(() => {}), 20),
    /did not close within/,
  );
});

test("a browser that closes in time resolves, and a close that throws rejects", async () => {
  await closeWithin(async () => {}, 1000);
  await assert.rejects(closeWithin(async () => { throw new Error("gone"); }, 1000), /gone/);
});
