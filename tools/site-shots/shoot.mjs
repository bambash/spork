// Makes the pictures of the site in a headless browser.
//
//   node tools/site-shots/shoot.mjs workbench      the workbench -> site/static/shots/
//   node tools/site-shots/shoot.mjs share          the share image -> site/static/share.png
//   node tools/site-shots/shoot.mjs site <folder>  the built site for review, into a folder
//                                                  outside the repository
//
// The workbench runs against the fake daemon of the tests with invented data.
// The script never starts Spork, a daemon or an engine. Every server here
// listens on 127.0.0.1 on a port that the system picks.

import { existsSync, mkdirSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, isAbsolute, join, relative, resolve } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath, pathToFileURL } from "node:url";

import { buildSite, loadRelease } from "../../site/build.mjs";
import { openBrowser } from "../../site/lib/browser.mjs";
import { serveFolder } from "../../site/lib/serve.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const REPO = resolve(HERE, "..", "..");
const WEB = join(REPO, "web");
const HARNESS = join(HERE, "workbench");
const STATIC = join(REPO, "site", "static");
const READY = `document.readyState === "complete" && document.fonts.status === "loaded"`;
// A full-page capture does not scroll, so the lazy pictures must load first.
const LOAD_ALL = `Promise.all([...document.images].map((img) => img.complete ? 0 : new Promise((done) => {
  img.loading = "eager";
  img.onload = img.onerror = done;
}))).then(() => true)`;

// Each page, and a text that shows once its data has arrived.
const PAGES = [
  { name: "home", path: "/", text: "Mirepoix 9B" },
  { name: "doctor", path: "/doctor", text: "Page file" },
  { name: "engines", path: "/models/engines", text: "llama.cpp" },
  // The library list is below the storage table: scroll its heading to the top.
  { name: "models", path: "/models", text: "Heron 7B", scroll: "Library" },
  { name: "integrations", path: "/integrations", text: "Codex" },
];

// Scrolls the heading with the text to the top of the window, if the page has it.
const scrollTo = (text) => `(() => {
  const heading = [...document.querySelectorAll("h1, h2, h3, h4")].find((h) => h.textContent.trim() === ${JSON.stringify(text)});
  if (heading) heading.scrollIntoView({ block: "start" });
  return heading !== undefined;
})()`;

function usage() {
  console.error("usage: node tools/site-shots/shoot.mjs workbench | share | site <folder outside the repository>");
  process.exit(2);
}

async function buildHarness(outDir) {
  const vitePath = join(WEB, "node_modules", "vite", "dist", "node", "index.js");
  const reactPath = join(WEB, "node_modules", "@vitejs", "plugin-react", "dist", "index.js");
  if (!existsSync(vitePath) || !existsSync(reactPath)) throw new Error("run npm ci in web first");
  const { build } = await import(pathToFileURL(vitePath).href);
  const { default: react } = await import(pathToFileURL(reactPath).href);
  await build({
    configFile: false,
    root: HARNESS,
    base: "/",
    logLevel: "warn",
    plugins: [react()],
    define: { __SPORK_DEV_PROOF_HOST__: "null" },
    build: {
      outDir,
      emptyOutDir: true,
      sourcemap: false,
      target: "es2022",
      cssTarget: ["chrome123", "edge123", "firefox121", "safari17.5"],
      assetsInlineLimit: 0,
      chunkSizeWarningLimit: 4096,
    },
  });
}

async function workbench() {
  const out = mkdtempSync(join(tmpdir(), "spork-site-workbench-"));
  let server;
  let browser;
  try {
    await buildHarness(out);
    server = await serveFolder(out, { fallback: "index.html" });
    browser = await openBrowser();
    mkdirSync(join(STATIC, "shots"), { recursive: true });
    for (const page of PAGES) {
      for (const scheme of ["light", "dark"]) {
        await browser.open(server.url + page.path, { width: 1280, height: 800, scheme });
        await browser.waitFor(`${READY} && document.body.innerText.includes(${JSON.stringify(page.text)})`);
        if (page.scroll) await browser.evaluate(scrollTo(page.scroll));
        await sleep(800);
        const file = join(STATIC, "shots", `${page.name}-${scheme}.png`);
        await browser.screenshot(file);
        console.log(`wrote ${relative(REPO, file)}`);
      }
    }
  } finally {
    await browser?.close();
    await server?.close();
    rmSync(out, { recursive: true, force: true });
  }
}

async function share() {
  const out = mkdtempSync(join(tmpdir(), "spork-site-share-"));
  let server;
  let browser;
  try {
    buildSite({ outDir: join(out, "dist"), includeShare: true });
    server = await serveFolder(join(out, "dist"));
    browser = await openBrowser();
    await browser.open(`${server.url}/share.html`, { width: 1200, height: 630, scheme: "light" });
    await browser.waitFor(READY);
    await sleep(300);
    const file = join(STATIC, "share.png");
    await browser.screenshot(file);
    console.log(`wrote ${relative(REPO, file)}`);
  } finally {
    await browser?.close();
    await server?.close();
    rmSync(out, { recursive: true, force: true });
  }
}

async function site(folder) {
  if (!folder) usage();
  const target = resolve(folder);
  const inside = relative(REPO, target);
  if (!inside.startsWith("..") && !isAbsolute(inside)) throw new Error("save the review pictures outside the repository");
  mkdirSync(target, { recursive: true });
  const out = mkdtempSync(join(tmpdir(), "spork-site-review-"));
  let server;
  let browser;
  try {
    const dist = buildSite({ outDir: join(out, "dist"), release: loadRelease(process.env.SITE_RELEASE) });
    server = await serveFolder(dist, { fallback: "404.html" });
    browser = await openBrowser();
    const shots = [
      ["index", "/", [360, 768, 1440]],
      ["404", "/no-such-page", [360, 1440]],
    ];
    for (const [name, path, widths] of shots) {
      for (const width of widths) {
        for (const scheme of ["light", "dark"]) {
          await browser.open(server.url + path, { width, height: 800, scheme });
          await browser.waitFor(READY);
          await sleep(300);
          await browser.evaluate(LOAD_ALL, true);
          const file = join(target, `${name}-${width}-${scheme}.png`);
          await browser.screenshot(file, { fullPage: true });
          console.log(`wrote ${file}`);
        }
      }
    }
    // The page from a folder, with no server.
    await browser.open(pathToFileURL(join(dist, "index.html")).href, { width: 1440, height: 800, scheme: "light" });
    await browser.waitFor(`document.readyState === "complete"`);
    await browser.evaluate(LOAD_ALL, true);
    const styled = await browser.evaluate(`getComputedStyle(document.querySelector(".masthead")).borderBottomWidth === "3px"`);
    await browser.screenshot(join(target, "file-1440-light.png"), { fullPage: true });
    if (!styled) throw new Error("the page from a folder did not get its style sheet");
    console.log("The page from a folder has its style sheet.");
  } finally {
    await browser?.close();
    await server?.close();
    rmSync(out, { recursive: true, force: true });
  }
}

const [mode, argument] = process.argv.slice(2);
if (mode === "workbench") await workbench();
else if (mode === "share") await share();
else if (mode === "site") await site(argument);
else usage();
