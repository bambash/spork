import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { request } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

import { serveFolder } from "../lib/serve.mjs";

// Sends the raw request target, so the test can send a path that a URL parser would change.
function get(base, target) {
  return new Promise((done, fail) => {
    const req = request({ host: "127.0.0.1", port: new URL(base).port, path: target, method: "GET" }, (res) => {
      let body = "";
      res.setEncoding("utf8");
      res.on("data", (chunk) => {
        body += chunk;
      });
      res.on("end", () => done({ status: res.statusCode, body }));
    });
    req.on("error", fail);
    req.end();
  });
}

test("a broken percent escape gets 400, and the server answers the next request", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "spork-site-serve-"));
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }));
  writeFileSync(join(dir, "hello.txt"), "hello\n");
  const server = await serveFolder(dir);
  t.after(() => server.close());

  const broken = await get(server.url, "/%E0%A4%A");
  assert.equal(broken.status, 400);
  assert.match(broken.body, /not valid/);

  const next = await get(server.url, "/hello.txt");
  assert.equal(next.status, 200);
  assert.equal(next.body, "hello\n");
});

test("a decoded path that leaves the folder gets 403", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "spork-site-serve-"));
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }));
  const server = await serveFolder(dir);
  t.after(() => server.close());

  // The URL parser keeps the encoded slashes, so the path only leaves the folder after decoding.
  const escaped = await get(server.url, "/..%2f..%2fetc%2fpasswd");
  assert.equal(escaped.status, 403);
});
