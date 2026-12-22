// Runs every page of the workbench under the content security policy of the
// API server, in a headless browser. A policy violation, an uncaught error or
// a console error fails the check. The decisions are in classify.mjs.
//
//   node tools/csp-check/check.mjs --self-test   proves that the check can fail:
//                                                an inline script and style must be
//                                                blocked on the sign-in page
//   node tools/csp-check/check.mjs               the built workbench, with the fake
//                                                daemon of the tests: the sign-in
//                                                states, then every page
//   node tools/csp-check/check.mjs --daemon-bin <file>
//                                                a spork binary, started in a temporary
//                                                home: Linux only, the step of CI
//   node tools/csp-check/check.mjs --daemon      a running daemon. The login address
//                                                is read from stdin, and it is never
//                                                printed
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
import {
  formVerdict,
  isStartFailure,
  isSignInPhaseFailure,
  loginRefused,
  noteLine,
  policyMatches,
  reportOrder,
  splitNotes,
} from "./classify.mjs";
import { EXTRA, PAGE_READY, pagesFor } from "./pages.mjs";
import { PASSWORD_FORM, realDaemonStates, signInStates, stateAddress, stateFailures } from "./states.mjs";
import { platformRefusal, startDaemon } from "./spawn.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const REPO = resolve(HERE, "..", "..");
const WEB = join(REPO, "web");
const DIST = join(REPO, "internal", "webui", "dist");
const MIDDLEWARE = join(REPO, "internal", "api", "middleware.go");

// The ports that other tools use, and the default port of Spork. A check
// never uses them.
const RESERVED = new Set([7775, 8000, 8001, 8765]);

const THEMES = ["linen", "cast-iron"];
const READY = `document.readyState === "complete" && document.fonts.status === "loaded"`;
const HEADING = `document.querySelector("h1") !== null`;
// The navigation rail of the signed-in workbench. Its label is "Main" in the string table.
const RAIL = `document.querySelector('nav[aria-label="Main"]') !== null`;
// Discover shows its search form, or a notice when the daemon has no Hub client.
const DISCOVER_SETTLED = `document.querySelector('form[role="search"]') !== null || document.body.innerText.includes("Hub search is not available")`;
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
 * With inject, the page gets an inline script and an inline style that the
 * policy must block. Only the self-test injects.
 */
function makeAnswer({ policy, daemon, inject }) {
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
      // A daemon that does not answer ends the request with no answer, as a closed port does.
      let answer;
      try {
        answer = await daemon.fetch(url.pathname + url.search, {
          method: request.method,
          headers,
          body: body.length > 0 ? body : undefined,
        });
      } catch {
        response.destroy();
        return;
      }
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
      if (inject && target === join(DIST, "index.html")) {
        const probe = "<script>window.sporkInline = 1</script><style>:root{--spork-inline:1}</style>";
        body = Buffer.from(body.toString("utf8").replace("</head>", `${probe}</head>`));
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
            failures.push({ kind: "log", source: entry.source, text: entry.text, url: entry.url });
          }
        } else if (message.method === "Runtime.exceptionThrown") {
          const details = params.exceptionDetails ?? {};
          failures.push({ kind: "exception", source: undefined, text: details.exception?.description ?? details.text, url: details.url });
        } else if (message.method === "Runtime.consoleAPICalled") {
          if (params.type === "error" || params.type === "assert") {
            const text = (params.args ?? []).map((arg) => arg.value ?? arg.description ?? arg.type).join(" ");
            failures.push({ kind: "console", source: undefined, text, url: undefined });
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
 * Opens each page of the list in both themes. A page that never gets ready is
 * a failure too, and its report still prints. Returns the number of pages that failed.
 */
async function checkPages(browser, origin, failures, tally, mode, pages, themes = THEMES) {
  let bad = 0;
  for (const theme of themes) {
    for (const path of pages) {
      const firstPage = theme === themes[0] && path === pages[0];
      let problem = null;
      try {
        await browser.open(`${origin}${path}?theme=${theme}`, { width: 1280, height: 800 });
        await browser.waitFor(READY);
        if (!EXTRA.has(path)) await browser.waitFor(HEADING);
        // A page can draw its content after its heading. The check waits for it.
        if (PAGE_READY.has(path)) await browser.waitFor(PAGE_READY.get(path), 20000);
      } catch (error) {
        problem = `the page did not become ready: ${cut(error.message)}`;
      }
      // The first page must be the signed-in workbench, not the sign-in screen.
      if (problem === null && firstPage) {
        try {
          await browser.waitFor(RAIL, 20000);
        } catch {
          problem = "the page is not signed in: the navigation rail did not appear";
        }
      }
      await sleep(500);
      const counted = reportOrder(splitNotes(failures, mode, tally));
      if (problem !== null || counted.length > 0) bad++;
      if (problem !== null) console.log(`FAIL ${path} [${theme}]: ${problem}`);
      report(path, theme, counted);
      failures.length = 0;
    }
  }
  return bad;
}

/** The probes of the policy. Each one must pass, once per run. Returns the number of failed probes. */
async function checkProbes(browser, origin, failures, tally, mode) {
  let bad = 0;
  const probe = (name, ok) => {
    if (!ok) {
      bad++;
      console.log(`FAIL probe ${name}`);
    }
  };
  const settle = async (name) => {
    await sleep(800);
    const counted = reportOrder(splitNotes(failures, mode, tally));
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
  await browser.waitFor(HEADING);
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

  // A search form submits to the API. Its page must not navigate. A demo
  // daemon has no Hub client, so its Discover page shows a notice and no form.
  await browser.open(`${origin}/discover?theme=linen`, { width: 1280, height: 800 });
  await browser.waitFor(READY);
  await browser.waitFor(HEADING);
  let settled = true;
  try {
    await browser.waitFor(DISCOVER_SETTLED, 20000);
  } catch {
    settled = false;
  }
  const hasForm = settled && (await browser.evaluate(`document.querySelector('form[role="search"]') !== null`));
  const verdict = formVerdict(mode, hasForm);
  if (verdict === "fail") {
    bad++;
    console.log("FAIL probe the search form of /discover is there");
  } else if (verdict === "note") {
    console.log("note: /discover has no search form: the demo daemon has no Hub client");
  } else if (verdict === "skip") {
    // A search goes to an outside service, so the form of a daemon that is not a demo is not sent.
    console.log("note: the search form of /discover is there and is not submitted");
  } else {
    await browser.evaluate(`(() => {
      const form = document.querySelector('form[role="search"]');
      const input = form.querySelector("input");
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(input, "heron");
      input.dispatchEvent(new Event("input", { bubbles: true }));
      form.requestSubmit();
      return true;
    })()`);
  }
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

/**
 * Waits until the page shows the signed-in workbench. Throws when it does not.
 * The sign-in screen has no navigation rail.
 */
async function waitSignedIn(browser) {
  await browser.waitFor(RAIL, 30000);
}

/** Counts the failures of the sign-in phase that the policy or the code raised. */
function signInPhaseFailures(failures) {
  const early = failures.filter(isSignInPhaseFailure);
  for (const failure of reportOrder(early)) report("sign-in", "setup", [failure]);
  failures.length = 0;
  return early.length;
}

/**
 * Starts the headless browser. When the browser does not open its debugging
 * port, the start runs once more. The helper removes the profile folder of a
 * failed start, so the second start gets a fresh one. A second failure is final.
 * Nothing else is retried.
 */
async function startBrowser(connect) {
  try {
    return await openBrowser({ connect });
  } catch (error) {
    if (!isStartFailure(error)) throw error;
    console.log("note: the browser did not open its debugging port, so it was started once more");
    return openBrowser({ connect });
  }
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
  const tally = { count: 0, routes: new Set() };
  let server = null;
  let browser = null;
  try {
    const daemon = await bundleDaemon(bundle);
    server = await startServer(makeAnswer({ policy, daemon, inject: false }));
    // A login code names this host, so the fake proves its sessions for it.
    daemon.fake.host = `127.0.0.1:${server.port}`;
    browser = await startBrowser(connectRecording(failures));
    // The states run first. The last one signs the browser in for the pages.
    let bad = await checkStates(browser, server.origin, daemon.fake, signInStates(RAIL), failures);
    if (!(await browser.evaluate(RAIL))) {
      console.log("FAIL sign-in: the navigation rail did not appear after the sign-in");
      return 1;
    }
    bad += await checkPages(browser, server.origin, failures, tally, "fake", pagesFor("fake"));
    bad += await checkProbes(browser, server.origin, failures, tally, "fake");
    return finish(bad, pagesFor("fake").length * THEMES.length, tally, "fake");
  } finally {
    await browser?.close();
    await server?.close();
    rmSync(bundle, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  }
}

/**
 * Opens one sign-in state, and returns what it must show. The problem is the
 * reason that the state did not reach its page, or null. The counted failures
 * are the ones that the state does not expect. A password that the state
 * types is never printed.
 */
async function openState(browser, origin, fake, state, failures) {
  failures.length = 0;
  let problem = null;
  try {
    state.before?.(fake);
    await browser.open(stateAddress(origin, state, fake), { width: 1280, height: 800 });
    await browser.waitFor(READY);
    await browser.waitFor(state.ready, 10000);
    if (state.act) await state.act(browser);
  } catch (error) {
    problem = `the state did not reach its page: ${cut(error.message)}`;
  }
  await sleep(500);
  const counted = reportOrder(stateFailures(failures, state.expects));
  failures.length = 0;
  return { problem, counted };
}

/**
 * Runs the sign-in states in order. A state that fails does not stop the rest.
 * Each line names the state, never its address, because a code is in it.
 * Returns the number of states that failed.
 */
async function checkStates(browser, origin, fake, states, failures) {
  let bad = 0;
  for (const state of states) {
    const { problem, counted } = await openState(browser, origin, fake, state, failures);
    if (problem !== null || counted.length > 0) bad++;
    if (problem !== null) console.log(`FAIL ${state.name} [sign-in]: ${problem}`);
    report(state.name, "sign-in", counted);
  }
  return bad;
}

// The daemon of the self-test. It answers every route with a password sign-in
// and no session, so the sign-in page shows its password form.
const SELF_TEST_DAEMON = {
  fetch: async () =>
    new Response(JSON.stringify({ app: "spork", password_sign_in: true }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    }),
};

/**
 * Runs the self-test. The sign-in page is opened with an inline script and an
 * inline style. The policy must block both, and the check must count both,
 * so the self-test uses the same openState as the default run. It passes only
 * when the page shows its password form, and nothing that was injected ran.
 */
async function runSelfTest() {
  if (!existsSync(join(DIST, "index.html"))) {
    console.error("the workbench is not built: run npm ci and npm run build in web, then check again");
    return 2;
  }
  const failures = [];
  let server = null;
  let browser = null;
  try {
    server = await startServer(makeAnswer({ policy: readPolicy(), daemon: SELF_TEST_DAEMON, inject: true }));
    browser = await startBrowser(connectRecording(failures));
    const state = { name: "self-test", path: "/", ready: PASSWORD_FORM, expects: null };
    const { problem, counted } = await openState(browser, server.origin, null, state, failures);
    if (problem !== null) {
      console.log(`self-test FAILED: ${problem}`);
      return 1;
    }
    const injected = await browser.evaluate("window.sporkInline !== undefined");
    const styled = await browser.evaluate(
      `getComputedStyle(document.documentElement).getPropertyValue("--spork-inline")`,
    );
    const scriptBlocked = counted.some((failure) => /script-src/.test(String(failure.text)));
    const styleBlocked = counted.some((failure) => /style-src/.test(String(failure.text)));
    if (injected || styled !== "" || !scriptBlocked || !styleBlocked) {
      console.log(
        `self-test FAILED: injected script ran: ${injected}; injected style applied: ${styled !== ""}; ` +
          `script-src violation counted: ${scriptBlocked}; style-src violation counted: ${styleBlocked}`,
      );
      report("self-test", "sign-in", counted);
      return 1;
    }
    console.log(
      "self-test passed: the sign-in page showed its password form, and the injected script and style were blocked and counted",
    );
    return 0;
  } finally {
    await browser?.close();
    await server?.close();
  }
}

/**
 * Runs the pages against a running daemon. The login address comes from stdin
 * and it is never printed. The daemon exchanges the code for a session and
 * clears the address.
 */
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
  const tally = { count: 0, routes: new Set() };
  let browser = null;
  try {
    browser = await startBrowser(connectRecording(failures));
    await browser.open(address, { width: 1280, height: 800 });
    try {
      await browser.waitFor(`location.hash === "" && ${HEADING}`, 30000);
      await waitSignedIn(browser);
    } catch {
      // Read the refusal before the sign-in phase clears the failures.
      const refused = loginRefused(failures);
      signInPhaseFailures(failures);
      if (refused) {
        console.log("FAIL sign-in: the login address was not accepted. Ask for a new one with spork open.");
      } else {
        console.log("FAIL sign-in: the navigation rail did not appear after the sign-in");
      }
      return 1;
    }
    let bad = signInPhaseFailures(failures) + (await checkPages(browser, origin, failures, tally, "demo", pagesFor("demo")));
    bad += await checkProbes(browser, origin, failures, tally, "demo");
    return finish(bad, pagesFor("demo").length * THEMES.length, tally, "demo");
  } finally {
    await browser?.close();
  }
}

function finish(bad, pages, tally, mode) {
  if (tally.count > 0) console.log(noteLine(tally, mode));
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

/**
 * Runs the check against a daemon that is not a demo. The binary starts in a
 * temporary home, with no engine and no model (see spawn.mjs). Its header must
 * be the policy of the Go source. Then the sign-in, every page in linen, and
 * the probes run. The search form is not submitted. Every line names a state
 * or a page, never an address, because a login address holds a code.
 */
async function runDaemonBin(binary) {
  const failures = [];
  const tally = { count: 0, routes: new Set() };
  const policy = readPolicy();
  let bad = 0;
  let daemon = null;
  try {
    daemon = await startDaemon(binary);
  } catch (error) {
    console.log(`FAIL daemon: the daemon did not start: ${cut(error.message)}`);
    return 1;
  }
  let browser = null;
  let code = 1;
  try {
    // The header of the daemon must be the policy that the Go source names.
    const home = await fetch(`${daemon.origin}/`);
    await home.text();
    if (!policyMatches(home.headers.get("content-security-policy"), policy)) {
      bad++;
      console.log("FAIL policy: the header of the daemon is not the policy of middleware.go");
    }
    browser = await startBrowser(connectRecording(failures));
    bad += await checkStates(browser, daemon.origin, null, realDaemonStates(), failures);
    // The login address holds a code that lasts 60 seconds, so it is read just before it is opened.
    let login;
    try {
      login = await daemon.loginAddress();
      await browser.open(login, { width: 1280, height: 800 });
    } catch (error) {
      console.log(`FAIL login: the login address did not open: ${cut(error.message)}`);
      return finishDaemonRun(bad + 1, 0);
    }
    try {
      await browser.waitFor(`location.hash === "" && ${HEADING}`, 30000);
      await waitSignedIn(browser);
    } catch {
      report("login", "sign-in", reportOrder(failures));
      console.log("FAIL sign-in: the navigation rail did not appear after the login");
      return finishDaemonRun(bad + 1, 0);
    }
    const pages = pagesFor("daemon");
    bad += await checkPages(browser, daemon.origin, failures, tally, "daemon", pages, ["linen"]);
    bad += await checkProbes(browser, daemon.origin, failures, tally, "daemon");
    code = finishDaemonRun(bad, pages.length);
    return code;
  } finally {
    await browser?.close();
    try {
      await daemon.stop();
    } catch (error) {
      console.log(`FAIL daemon: ${cut(error.message)}`);
      code = 1;
    }
  }
}

/** The last line of the daemon run. Returns 0 when nothing failed, else 1. */
function finishDaemonRun(bad, pages) {
  if (bad > 0) {
    console.log(`csp-check failed: ${bad} check(s) of ${pages} pages, the sign-in and the probes`);
    return 1;
  }
  console.log(
    `csp-check passed: ${pages} page loads of a daemon that is not a demo, the sign-in states and the probes, with no violation and no error`,
  );
  return 0;
}

async function main() {
  const args = process.argv.slice(2);
  // The platform is refused before anything else starts.
  if (args[0] === "--daemon-bin") {
    const refusal = platformRefusal(process.platform);
    if (refusal !== null) {
      console.error(refusal);
      return 2;
    }
    if (args.length !== 2 || args[1] === "") {
      console.error("usage: node tools/csp-check/check.mjs --daemon-bin <file>");
      return 2;
    }
    return runDaemonBin(args[1]);
  }
  const known = new Set(["--self-test", "--daemon"]);
  if (args.some((arg) => !known.has(arg)) || args.length > 1) {
    console.error("usage: node tools/csp-check/check.mjs [--self-test | --daemon | --daemon-bin <file>]");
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
