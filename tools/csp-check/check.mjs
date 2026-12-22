// Runs every page of the workbench under the content security policy of the
// API server, in a headless browser. A policy violation, an uncaught error or
// a console error fails the check.
//
//   node tools/csp-check/check.mjs --self-test   proves that the check can fail:
//                                                an inline script must be blocked
//   node tools/csp-check/check.mjs               the built workbench, with the fake
//                                                daemon of the tests
//   node tools/csp-check/check.mjs --daemon      a running demo daemon. The login
//                                                address is read from stdin, and it
//                                                is never printed
//
// The default mode needs a build in internal/webui/dist (npm run build in web).
// It needs no Go and no daemon. The servers listen on 127.0.0.1 on ports that
// the system picks. The check never contacts another host: the probe that
// reads https://example.invalid/ is refused by the policy before any network use.
//
// Exit codes: 0 passed, 1 failed, 2 not run (usage or setup).

import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { readFile, stat } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { dirname, extname, join, resolve, sep } from "node:path";
import { Readable } from "node:stream";
import { fileURLToPath, pathToFileURL } from "node:url";
import { setTimeout as sleep } from "node:timers/promises";

import { openBrowser } from "../../site/lib/browser.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const REPO = resolve(HERE, "..", "..");
const WEB = join(REPO, "web");
const DIST = join(REPO, "internal", "webui", "dist");
const MIDDLEWARE = join(REPO, "internal", "api", "middleware.go");

// The ports that other tools use, and the default port of Spork. A check
// never uses them.
const RESERVED = new Set([7775, 8000, 8001, 8765]);

const PAGES = [
  "/", "/serve", "/chat", "/models", "/discover", "/doctor", "/bench", "/usage",
  "/engines", "/integrations", "/settings", "/setup", "/about", "/_gallery", "/no-such-page",
];
const THEMES = ["linen", "cast-iron"];
const READY = `document.readyState === "complete" && document.fonts.status === "loaded"`;
// The message id of Log.enable. The browser helper numbers its own messages
// from 1, so this id never matches one of them.
const LOG_ID = 1000001;

const TYPES = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".woff2": "font/woff2",
  ".json": "application/json",
  ".txt": "text/plain; charset=utf-8",
};

/** Cuts every address at its fragment, so a login code never prints. */
function cut(text) {
  return String(text ?? "").replace(/https?:\/\/[^\s'"]+/g, (address) => address.split("#")[0]);
}

/**
 * Reads the policy from the constant of middleware.go: the string literals
 * from the constant's first line to the next blank line, joined in order.
 */
export function readPolicy(source = readFileSync(MIDDLEWARE, "utf8")) {
  const start = source.indexOf("const documentContentSecurityPolicy =");
  if (start < 0) throw new Error("middleware.go has no documentContentSecurityPolicy constant");
  const rest = source.slice(start);
  const end = rest.search(/\r?\n[ \t]*\r?\n/);
  const block = end < 0 ? rest : rest.slice(0, end);
  const policy = [...block.matchAll(/"((?:[^"\\]|\\.)*)"/g)].map((m) => m[1]).join("");
  if (!policy.startsWith("default-src 'none'")) {
    throw new Error("the document policy does not start with default-src 'none'");
  }
  return policy;
}

/** Starts a server on 127.0.0.1 with a port of the system. */
async function startServer(answer) {
  const server = createServer((request, response) => {
    answer(request, response).catch(() => {
      // The message holds no address and no request. It names the failure only.
      if (!response.headersSent) response.writeHead(500, { "Content-Type": TYPES[".txt"] }).end("internal error\n");
      else response.destroy();
    });
  });
  await new Promise((done, fail) => {
    server.once("error", fail);
    server.listen(0, "127.0.0.1", done);
  });
  const { port } = server.address();
  if (RESERVED.has(port)) {
    server.close();
    throw new Error(`the system gave the reserved port ${port}: run again`);
  }
  return {
    port,
    origin: `http://127.0.0.1:${port}`,
    close: () =>
      new Promise((done) => {
        server.closeAllConnections();
        server.close(() => done());
      }),
  };
}

async function readBody(request) {
  const chunks = [];
  for await (const chunk of request) chunks.push(chunk);
  return Buffer.concat(chunks).toString("utf8");
}

/**
 * Answers the requests of the browser. The API goes to the fake daemon, and
 * its answer is piped, because the event stream has no end. Every other answer
 * is a file of the build, with the policy and the headers of the API server.
 * With selfTest, the page gets an inline script that the policy must block.
 */
function makeAnswer({ policy, daemon, selfTest }) {
  return async (request, response) => {
    const url = new URL(request.url ?? "/", "http://127.0.0.1");
    if (url.pathname === "/api/v1" || url.pathname.startsWith("/api/v1/")) {
      if (!daemon) {
        response.writeHead(404, { "Content-Type": TYPES[".txt"] }).end("no daemon\n");
        return;
      }
      const body = await readBody(request);
      const headers = {};
      for (const [name, value] of Object.entries(request.headers)) {
        if (typeof value === "string") headers[name] = value;
      }
      const answer = await daemon.fetch(url.pathname + url.search, {
        method: request.method,
        headers,
        body: body.length > 0 ? body : undefined,
      });
      const out = {};
      answer.headers.forEach((value, name) => {
        out[name] = value;
      });
      response.writeHead(answer.status, out);
      if (answer.body) Readable.fromWeb(answer.body).pipe(response);
      else response.end();
      return;
    }

    if (request.method !== "GET" && request.method !== "HEAD") {
      response.writeHead(405).end();
      return;
    }
    let path;
    try {
      path = decodeURIComponent(url.pathname);
    } catch {
      response.writeHead(400).end();
      return;
    }
    const file = resolve(DIST, `.${path}`);
    if (file !== DIST && !file.startsWith(DIST + sep)) {
      response.writeHead(403).end();
      return;
    }
    let target = file;
    let status = 200;
    const isFile = await stat(file).then((info) => info.isFile(), () => false);
    if (!isFile) {
      // A page path, with no extension, gets the app. A missing file is not found.
      if (extname(path) === "") target = join(DIST, "index.html");
      else status = 404;
    }
    let body;
    if (status === 404) {
      body = Buffer.from("not found\n");
    } else {
      body = await readFile(target);
      if (selfTest && target === join(DIST, "index.html")) {
        body = Buffer.from(body.toString("utf8").replace("</head>", "<script>window.sporkInline = 1</script></head>"));
      }
    }
    response.writeHead(status, {
      "Content-Type": status === 404 ? TYPES[".txt"] : TYPES[extname(target)] ?? "application/octet-stream",
      "Cache-Control": "no-cache",
      "Content-Security-Policy": policy,
      "X-Content-Type-Options": "nosniff",
      "Referrer-Policy": "no-referrer",
      "X-Frame-Options": "DENY",
      "Cross-Origin-Resource-Policy": "same-origin",
    });
    response.end(request.method === "HEAD" ? undefined : body);
  };
}

/**
 * Connects to the browser and records what the page reports. The helper of
 * site/lib/browser.mjs takes its own messages. This listener adds the log of
 * the page: security and error entries, uncaught exceptions and console errors.
 */
function connectRecording(failures) {
  return (url) =>
    new Promise((done, fail) => {
      const socket = new WebSocket(url);
      let logging = false;
      socket.addEventListener("open", () => done(socket));
      socket.addEventListener("error", () => fail(new Error("cannot connect to the browser")));
      socket.addEventListener("message", (event) => {
        let message;
        try {
          message = JSON.parse(String(event.data));
        } catch {
          return;
        }
        // The first message of the page session enables the log of that session.
        if (message.sessionId && !logging) {
          logging = true;
          socket.send(JSON.stringify({ id: LOG_ID, method: "Log.enable", params: {}, sessionId: message.sessionId }));
        }
        const params = message.params ?? {};
        if (message.method === "Log.entryAdded") {
          const entry = params.entry ?? {};
          if (entry.level === "error" || entry.source === "security") {
            failures.push({ text: entry.text, url: entry.url });
          }
        } else if (message.method === "Runtime.exceptionThrown") {
          const details = params.exceptionDetails ?? {};
          failures.push({ text: details.exception?.description ?? details.text, url: details.url });
        } else if (message.method === "Runtime.consoleAPICalled") {
          if (params.type === "error" || params.type === "assert") {
            const text = (params.args ?? []).map((arg) => arg.value ?? arg.description ?? arg.type).join(" ");
            failures.push({ text, url: undefined });
          }
        }
      });
    });
}

/** Prints what a page reported, with every address cut at its fragment. */
function report(page, theme, failures) {
  for (const failure of failures) {
    const where = failure.url ? ` (${cut(failure.url)})` : "";
    console.log(`FAIL ${page} [${theme}]: ${cut(failure.text)}${where}`);
  }
}

/**
 * The fake daemon answers 404 for the routes that it does not model. The
 * policy is not involved in those, so the default run counts them as notes.
 * A real daemon answers every route, so the daemon run counts them as failures.
 */
function isFakeGap(failure, fake) {
  return fake && /status of 404/.test(String(failure.text)) && /\/api\/v1\//.test(String(failure.url ?? ""));
}

/** Keeps the failures that count, and counts the fake's gaps in the tally. */
function countable(failures, tally, fake) {
  return failures.filter((failure) => {
    if (!isFakeGap(failure, fake)) return true;
    tally.gaps++;
    return false;
  });
}

/** Opens each page in both themes. Returns the number of pages that failed. */
async function checkPages(browser, origin, failures, tally, fake) {
  let bad = 0;
  for (const theme of THEMES) {
    for (const path of PAGES) {
      await browser.open(`${origin}${path}?theme=${theme}`, { width: 1280, height: 800 });
      await browser.waitFor(READY);
      if (path !== "/no-such-page") await browser.waitFor(`document.querySelector("h1") !== null`);
      await sleep(500);
      const counted = countable(failures, tally, fake);
      if (counted.length > 0) {
        bad++;
        report(path, theme, counted);
      }
      failures.length = 0;
    }
  }
  return bad;
}

/** The probes of the policy. Each one must pass, once per run. Returns the number of failed probes. */
async function checkProbes(browser, origin, failures, tally, fake) {
  let bad = 0;
  const probe = (name, ok) => {
    if (!ok) {
      bad++;
      console.log(`FAIL probe ${name}`);
    }
  };
  const settle = async (name) => {
    await sleep(800);
    const counted = countable(failures, tally, fake);
    if (counted.length > 0) {
      bad++;
      report(name, "probe", counted);
    }
    failures.length = 0;
  };

  // A style that a script sets through the CSSOM is not an inline style, so the
  // policy allows it, and React sets its style props that way. The probe sets
  // one in the page of the gallery, and reads it back.
  await browser.open(`${origin}/_gallery?theme=linen`, { width: 1280, height: 800 });
  await browser.waitFor(READY);
  await browser.waitFor(`document.querySelector("h1") !== null`);
  const cssom = await browser.evaluate(`(() => {
    const el = document.createElement("div");
    el.style.background = "rgb(1, 2, 3)";
    document.body.append(el);
    const color = getComputedStyle(el).backgroundColor;
    el.remove();
    return color;
  })()`);
  probe("a style set through the CSSOM is applied", cssom === "rgb(1, 2, 3)");
  await settle("/_gallery");

  // A download is not a fetch, so no source of the policy is needed for it.
  await browser.evaluate(`(() => {
    const url = URL.createObjectURL(new Blob(["probe"], { type: "text/plain" }));
    const link = document.createElement("a");
    link.href = url;
    link.download = "probe.txt";
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    return true;
  })()`);
  await settle("blob download");

  // A search form submits to the API. Its page must not navigate.
  await browser.open(`${origin}/discover?theme=linen`, { width: 1280, height: 800 });
  await browser.waitFor(READY);
  await browser.waitFor(`document.querySelector("h1") !== null`);
  const submitted = await browser.evaluate(`(() => {
    const form = document.querySelector("form");
    const input = form && form.querySelector("input");
    if (!form || !input) return false;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(input, "heron");
    input.dispatchEvent(new Event("input", { bubbles: true }));
    form.requestSubmit();
    return true;
  })()`);
  probe("the search form of /discover is there", submitted === true);
  await settle("/discover form");

  // The probe that the policy must block. It proves that the listener works:
  // the page answers "refused", and the log names the connect-src directive.
  const outcome = await browser.evaluate(
    `fetch("https://example.invalid/").then(() => "answered", () => "refused")`,
    true,
  );
  await sleep(800);
  const blocked = failures.some((failure) => /connect-src/.test(String(failure.text)));
  probe("a connection to another host is refused by the policy", outcome === "refused" && blocked);
  failures.length = 0;
  return bad;
}

/** Runs the policy against the built workbench and the fake daemon. */
async function runDefault() {
  if (!existsSync(join(DIST, "index.html"))) {
    console.error("the workbench is not built: run npm ci and npm run build in web, then check again");
    return 2;
  }
  const policy = readPolicy();
  const bundle = mkdtempSync(join(tmpdir(), "spork-csp-daemon-"));
  const failures = [];
  let server = null;
  let browser = null;
  try {
    const daemon = await bundleDaemon(bundle);
    const state = { policy, daemon, selfTest: false };
    server = await startServer(makeAnswer(state));
    const token = daemon.signIn(`127.0.0.1:${server.port}`);
    browser = await openBrowser({ connect: connectRecording(failures) });
    // The fake daemon answers the session with this token. A page that holds it is signed in.
    await browser.open(`${server.origin}/`, { width: 1280, height: 800 });
    await browser.waitFor(READY);
    await browser.evaluate(`localStorage.setItem("spork.session", ${JSON.stringify(token)})`);
    failures.length = 0;
    const tally = { gaps: 0 };
    const bad =
      (await checkPages(browser, server.origin, failures, tally, true)) +
      (await checkProbes(browser, server.origin, failures, tally, true));
    return finish(bad, PAGES.length * THEMES.length, tally);
  } finally {
    await browser?.close();
    await server?.close();
    rmSync(bundle, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  }
}

/** Runs the self-test: an inline script must be blocked, and the violation must be seen. */
async function runSelfTest() {
  if (!existsSync(join(DIST, "index.html"))) {
    console.error("the workbench is not built: run npm ci and npm run build in web, then check again");
    return 2;
  }
  const failures = [];
  let server = null;
  let browser = null;
  try {
    server = await startServer(makeAnswer({ policy: readPolicy(), daemon: null, selfTest: true }));
    browser = await openBrowser({ connect: connectRecording(failures) });
    await browser.open(`${server.origin}/`, { width: 1280, height: 800 });
    await browser.waitFor(READY);
    await sleep(800);
    const injected = await browser.evaluate("window.sporkInline !== undefined");
    const seen = failures.some((failure) => /script-src/.test(String(failure.text)));
    if (injected || !seen) {
      console.log(`self-test FAILED: injected script ran: ${injected}; script-src violation seen: ${seen}`);
      for (const failure of failures) console.log(`  ${cut(failure.text)}`);
      return 1;
    }
    console.log("self-test passed: the injected script was blocked, and the violation was seen");
    return 0;
  } finally {
    await browser?.close();
    await server?.close();
  }
}

/** Runs the pages against a running demo daemon. The login address comes from stdin. */
async function runDaemon() {
  let input = "";
  for await (const chunk of process.stdin) input += chunk;
  const address = input.trim();
  const match = /^http:\/\/127\.0\.0\.1:(\d{1,5})\/#code=[^\s]+$/.exec(address);
  if (!match) {
    console.error("the login address must be http://127.0.0.1:<port>/#code=<code>. It is read from stdin and never printed.");
    return 2;
  }
  const port = Number(match[1]);
  if (RESERVED.has(port)) {
    console.error(`port ${port} is reserved for other tools`);
    return 2;
  }
  const origin = `http://127.0.0.1:${port}`;
  const failures = [];
  let browser = null;
  try {
    browser = await openBrowser({ connect: connectRecording(failures) });
    // The daemon exchanges the code for a session and clears the address. Wait for that.
    await browser.open(address, { width: 1280, height: 800 });
    await browser.waitFor(`location.hash === "" && document.querySelector("h1") !== null`, 30000);
    await browser.waitFor(READY);
    failures.length = 0;
    const tally = { gaps: 0 };
    const bad =
      (await checkPages(browser, origin, failures, tally, false)) +
      (await checkProbes(browser, origin, failures, tally, false));
    return finish(bad, PAGES.length * THEMES.length, tally);
  } finally {
    await browser?.close();
  }
}

function finish(bad, pages, tally) {
  if (tally.gaps > 0) {
    console.log(`note: the fake daemon answered 404 for ${tally.gaps} request(s) to routes that it does not model`);
  }
  if (bad > 0) {
    console.log(`csp-check failed: ${bad} check(s) of ${pages} pages and the probes`);
    return 1;
  }
  console.log(`csp-check passed: ${pages} page loads and the probes, with no violation and no error`);
  return 0;
}

/** Bundles the fake daemon with the Vite of web/node_modules, and imports the bundle. */
export async function bundleDaemon(out) {
  const vitePath = join(WEB, "node_modules", "vite", "dist", "node", "index.js");
  if (!existsSync(vitePath)) throw new Error("run npm ci in web first");
  const { build } = await import(pathToFileURL(vitePath).href);
  await build({
    configFile: false,
    root: HERE,
    logLevel: "warn",
    define: { __SPORK_DEV_PROOF_HOST__: "null" },
    ssr: { noExternal: true },
    build: {
      ssr: join(HERE, "daemon.ts"),
      outDir: out,
      emptyOutDir: true,
      minify: false,
      rollupOptions: { output: { format: "es", entryFileNames: "daemon.mjs" } },
    },
  });
  return import(pathToFileURL(join(out, "daemon.mjs")).href);
}

async function main() {
  const args = process.argv.slice(2);
  const known = new Set(["--self-test", "--daemon"]);
  if (args.some((arg) => !known.has(arg)) || args.length > 1) {
    console.error("usage: node tools/csp-check/check.mjs [--self-test | --daemon]");
    return 2;
  }
  if (args[0] === "--self-test") return runSelfTest();
  if (args[0] === "--daemon") return runDaemon();
  return runDefault();
}

// Runs only when the file is the program, so that a test can import readPolicy.
if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  main().then(
    (code) => {
      process.exitCode = code;
    },
    (error) => {
      console.error(`csp-check did not run: ${cut(error?.message ?? error)}`);
      process.exitCode = 1;
    },
  );
}
