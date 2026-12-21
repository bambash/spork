import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { existsSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

import { openBrowser } from "../lib/browser.mjs";

// A stand-in for the browser. It writes the debugging port file into the
// profile folder it is given, then waits until it is ended.
const STUB = `
import { writeFileSync } from "node:fs";
const flag = "--user-data-dir=";
const dir = process.argv.find((arg) => arg.startsWith(flag)).slice(flag.length);
writeFileSync(dir + "/DevToolsActivePort", "9222\\n/devtools/browser/stub\\n");
setInterval(() => {}, 1000);
`;

const ended = (child) => child.exitCode !== null || child.signalCode !== null;

test("a failed connection ends the browser and removes its profile", async (t) => {
  const stubDir = mkdtempSync(join(tmpdir(), "spork-site-stub-"));
  t.after(() => rmSync(stubDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }));
  const stub = join(stubDir, "browser-stub.mjs");
  writeFileSync(stub, STUB);

  let child = null;
  let profile = null;
  // Stands in for the start of the program: it runs node with the stub.
  const start = (_program, args, options) => {
    profile = args.find((arg) => arg.startsWith("--user-data-dir=")).slice("--user-data-dir=".length);
    child = spawn(process.execPath, [stub, ...args], options);
    return child;
  };
  // Ends the stand-in and removes the profile, if the test fails before it does.
  t.after(() => {
    if (child && !ended(child)) child.kill();
    if (profile) rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  });

  await assert.rejects(
    openBrowser({
      browser: process.execPath,
      start,
      connect: async () => {
        throw new Error("test connection refused");
      },
    }),
    /test connection refused/,
  );

  assert.ok(child, "the stand-in started");
  assert.ok(ended(child), "the stand-in ended");
  assert.equal(existsSync(profile), false, "the profile folder is gone");
});
