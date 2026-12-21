// A static file server for the screenshots and the accessibility check. It
// listens on 127.0.0.1, on a port that the system picks.

import { readFile, stat } from "node:fs/promises";
import { createServer } from "node:http";
import { extname, join, resolve, sep } from "node:path";

const TYPES = {
  ".html": "text/html; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".woff2": "font/woff2",
  ".txt": "text/plain; charset=utf-8",
  ".xml": "application/xml; charset=utf-8",
  ".json": "application/json",
};

// The ports of the owner's own tools and the default port of Spork.
const RESERVED = new Set([8000, 8001, 8765]);

/** Serves the folder. A missing file gets the fallback page, if one is named. */
export async function serveFolder(dir, { fallback = null } = {}) {
  const root = resolve(dir);
  const server = createServer(async (request, response) => {
    let path;
    try {
      path = decodeURIComponent(new URL(request.url ?? "/", "http://127.0.0.1").pathname);
    } catch {
      // A broken percent escape is a bad request, not a reason to stop.
      response.writeHead(400, { "Content-Type": TYPES[".txt"] }).end("Bad request: the path is not valid.\n");
      return;
    }
    // The decoded path must stay inside the folder: a path with "..", after decoding, gets 403.
    let file = resolve(root, `.${path}`);
    if (file !== root && !file.startsWith(root + sep)) {
      response.writeHead(403).end();
      return;
    }
    try {
      if ((await stat(file)).isDirectory()) file = join(file, "index.html");
      const body = await readFile(file);
      response.writeHead(200, { "Content-Type": TYPES[extname(file)] ?? "application/octet-stream" }).end(body);
    } catch {
      if (fallback === null) {
        response.writeHead(404).end();
        return;
      }
      const body = await readFile(join(root, fallback));
      response.writeHead(fallback === "404.html" ? 404 : 200, { "Content-Type": TYPES[".html"] }).end(body);
    }
  });
  await new Promise((done) => server.listen(0, "127.0.0.1", done));
  const { port } = server.address();
  if (RESERVED.has(port)) {
    server.close();
    throw new Error(`the system gave the reserved port ${port}: run again`);
  }
  return {
    url: `http://127.0.0.1:${port}`,
    close: () => new Promise((done) => server.close(() => done())),
  };
}
