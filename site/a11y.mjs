// Runs axe-core on the built pages in a headless browser: the home page and
// the 404 page, at 360 and 1440 pixels, in light and in dark. Any violation
// fails the run.

import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { buildSite, loadRelease } from "./build.mjs";
import { openBrowser } from "./lib/browser.mjs";
import { serveFolder } from "./lib/serve.mjs";

const SITE = dirname(fileURLToPath(import.meta.url));
const AXE = readFileSync(join(SITE, "node_modules", "axe-core", "axe.min.js"), "utf8");
const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"];
const RUN = `axe.run(document, { runOnly: { type: "tag", values: ${JSON.stringify(TAGS)} } }).then((result) => JSON.stringify({
  violations: result.violations.map((v) => ({ id: v.id, impact: v.impact, help: v.help, nodes: v.nodes.map((n) => n.target.join(" ")) })),
  incomplete: result.incomplete.map((v) => v.id),
}))`;

const out = mkdtempSync(join(tmpdir(), "spork-site-a11y-"));
let failed = 0;
let server;
let browser;
try {
  buildSite({ outDir: out, release: loadRelease(process.env.SITE_RELEASE) });
  server = await serveFolder(out, { fallback: "404.html" });
  browser = await openBrowser();
  for (const path of ["/", "/no-such-page"]) {
    for (const width of [360, 1440]) {
      for (const scheme of ["light", "dark"]) {
        const label = `${path} at ${width} px, ${scheme}`;
        await browser.open(server.url + path, { width, height: 900, scheme });
        await browser.waitFor(`document.readyState === "complete" && document.fonts.status === "loaded"`);
        await browser.evaluate(AXE);
        const result = JSON.parse(await browser.evaluate(RUN, true));
        for (const v of result.violations) {
          failed += 1;
          console.error(`FAIL ${label}: ${v.id} (${v.impact}) ${v.help}\n     ${v.nodes.join("\n     ")}`);
        }
        if (result.violations.length === 0) console.log(`ok   ${label}`);
        if (result.incomplete.length > 0) console.log(`     check by eye: ${result.incomplete.join(", ")}`);
      }
    }
  }
} finally {
  await browser?.close();
  await server?.close();
  rmSync(out, { recursive: true, force: true });
}
if (failed > 0) {
  console.error(`${failed} accessibility problems.`);
  process.exit(1);
}
console.log("The accessibility check passed.");
