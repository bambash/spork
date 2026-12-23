import assert from "node:assert/strict";
import { existsSync, mkdtempSync, readFileSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { buildSite, LINKS, loadRelease, markSvg, nonAffiliation } from "../build.mjs";
import { checkSite } from "../check.mjs";

const ready = existsSync(fileURLToPath(new URL("../../web/node_modules/@fontsource-variable", import.meta.url)));
const skip = ready ? false : "run npm ci in web first";
const fixture = fileURLToPath(new URL("./fixtures/release.json", import.meta.url));

function tempOut(t) {
  const out = mkdtempSync(join(tmpdir(), "spork-site-build-"));
  t.after(() => rmSync(out, { recursive: true, force: true }));
  return out;
}

test("the build gives plain files that pass the checks", { skip }, (t) => {
  const out = buildSite({ outDir: tempOut(t) });
  for (const file of ["index.html", "404.html", "favicon.svg", "robots.txt", "sitemap.xml", "share.png", "assets/site.css"]) {
    assert.ok(existsSync(join(out, file)), file);
  }
  assert.equal(readdirSync(join(out, "assets", "fonts")).length, 4);
  assert.equal(readdirSync(join(out, "shots")).length, 10);
  const html = readFileSync(join(out, "index.html"), "utf8");
  assert.match(html, /No release yet/);
  assert.doesNotMatch(html, /\{\{/);
  assert.ok(html.includes(`<p>${nonAffiliation()}</p>`), "the footer holds the statement");
  assert.ok(!existsSync(join(out, "share.html")));
  assert.deepEqual(checkSite(out), []);
});

test("the build shows a release", { skip }, (t) => {
  const out = buildSite({ outDir: tempOut(t), release: loadRelease(fixture) });
  const html = readFileSync(join(out, "index.html"), "utf8");
  assert.match(html, /Download spork-windows-arm64\.zip/);
  assert.match(html, /<dt>Linux<\/dt><dd>x86-64 and WSL2, separate download<\/dd>/);
  assert.doesNotMatch(html, /source build only/);
  assert.doesNotMatch(html, /Download spork-linux/);
  assert.deepEqual(checkSite(out), []);
});

test("no release file means no release", () => {
  assert.equal(loadRelease(undefined), null);
  assert.equal(loadRelease(""), null);
});

test("the statement comes from docs/non-affiliation.txt", () => {
  const source = fileURLToPath(new URL("../../docs/non-affiliation.txt", import.meta.url));
  assert.equal(nonAffiliation(), readFileSync(source, "utf8").trim());
  assert.match(nonAffiliation(), /^Spork is an independent open-source project\./);
});

test("the Linux link goes to the Linux and WSL2 section of the install guide", () => {
  assert.equal(LINKS.install_linux, "https://github.com/bambash/spork/blob/main/docs/guide/install.md#linux-and-wsl2");
});

test("the hero and the share picture hold the line of docs/brand.md", () => {
  const read = (path) => readFileSync(fileURLToPath(new URL(path, import.meta.url)), "utf8").replaceAll("&nbsp;", " ");
  const line = /^\*\*Line\*\*: (.+)$/m.exec(read("../../docs/brand.md"))[1].trim();
  const page = read("../src/index.html");
  const hero = /<h1[^>]*\bid="hero-title"[^>]*>([\s\S]*?)<\/h1>/.exec(page)?.[1];
  assert.equal(hero?.replace(/\s+/g, " ").trim(), line, "the hero");
  assert.ok(page.includes(`beside the line: ${line}"`), "the text of the share picture");
  assert.ok(read("../src/share.html").includes(`<p class="line">${line}</p>`), "the share picture");
});

test("Doctor names what it checks on each system", () => {
  const page = readFileSync(fileURLToPath(new URL("../src/index.html", import.meta.url)), "utf8");
  const doctor = /<h3>Doctor<\/h3>\s*<ul class="points">([\s\S]*?)<\/ul>/.exec(page)?.[1];
  assert.ok(doctor, "the Doctor points");
  const points = [...doctor.matchAll(/<li>([^<]*)<\/li>/g)].map((match) => match[1]);
  assert.equal(points.filter((text) => text.startsWith("Windows: ")).length, 1, "one Windows point");
  assert.equal(points.filter((text) => text.startsWith("Linux: ")).length, 1, "one Linux point");
});

test("the title and the share title are the same", () => {
  const page = readFileSync(fileURLToPath(new URL("../src/index.html", import.meta.url)), "utf8");
  const title = "Spork: run Basalt on RTX Spark and RTX Blackwell GPUs";
  assert.ok(page.includes(`<title>${title}</title>`));
  assert.ok(page.includes(`<meta property="og:title" content="${title}">`));
});

test("the mark comes from Mark.tsx", () => {
  const svg = markSvg();
  assert.match(svg, /transform="translate\(17\.48 26\.03\) rotate\(20\) scale\(0\.9\)"/);
  assert.match(svg, /d="M33\.83 4\.12Q34\.68 8\.87 38\.23 9\.72/);
  assert.match(svg, /d="M 0 21 A 2\.1 2\.1 0 0 1 -2\.1 18\.9 /);
});

test("the build refuses to delete a folder that is not a build", () => {
  assert.throws(() => buildSite({ outDir: fileURLToPath(new URL("../src", import.meta.url)) }), /not a build of the site/);
});
