// Builds the brochure site into plain files: no script, no server, no
// network. The tokens, the faces and the element defaults come from
// web/src/ui, so the site and the workbench cannot drift apart.

import { cpSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { escapeHtml, renderGet, validateRelease } from "./lib/html.mjs";

const SITE = dirname(fileURLToPath(import.meta.url));
const REPO = resolve(SITE, "..");
const WEB = join(REPO, "web");
const UI = join(WEB, "src", "ui");

/** The address of the site. The canonical link and the share tags name it. */
export const SITE_URL = "https://rtxspork.com/";

/** The public repository. */
export const REPO_URL = "https://github.com/bambash/spork";

/** Every link of the page that leaves the site. */
export const LINKS = {
  repo: REPO_URL,
  releases: `${REPO_URL}/releases`,
  guide: `${REPO_URL}/blob/main/docs/guide/README.md`,
  install: `${REPO_URL}/blob/main/docs/guide/install.md`,
  install_linux: `${REPO_URL}/blob/main/docs/guide/install.md#linux-and-wsl2`,
  cli: `${REPO_URL}/blob/main/docs/guide/cli.md`,
  api: `${REPO_URL}/blob/main/docs/api.md`,
  troubleshooting: `${REPO_URL}/blob/main/docs/troubleshooting.md`,
  security: `${REPO_URL}/blob/main/docs/security.md`,
  field_notes: `${REPO_URL}/blob/main/docs/field-notes.md`,
  benchmarks: `${REPO_URL}/blob/main/docs/field-notes.md#engine-comparison`,
  issues: `${REPO_URL}/issues`,
  device_report: `${REPO_URL}/issues/new?template=device.yml`,
  licence: `${REPO_URL}/blob/main/LICENSE`,
  varroa: "https://varroa.dev",
};

// The README, NOTICE and the About page of the workbench copy the same file, so
// the statement has one source.
const NON_AFFILIATION_FILE = join(REPO, "docs", "non-affiliation.txt");

// nonAffiliation returns the non-affiliation statement as one line of text.
export function nonAffiliation() {
  const text = readFileSync(NON_AFFILIATION_FILE, "utf8").trim();
  if (text === "" || text.includes("\n")) throw new Error("docs/non-affiliation.txt must hold one line of text");
  return text;
}

function read(path) {
  return readFileSync(path, "utf8");
}

/** Returns the style sheet of the site and the font files that it names. */
export function buildCss() {
  const fonts = [];
  const faces = read(join(UI, "fonts.css")).replace(
    /url\("@fontsource-variable\/([a-z0-9-]+)\/files\/([a-z0-9-]+\.woff2)"\)/g,
    (_, pkg, file) => {
      fonts.push({ from: join(WEB, "node_modules", "@fontsource-variable", pkg, "files", file), file });
      return `url("fonts/${file}")`;
    },
  );
  if (fonts.length === 0) {
    throw new Error("web/src/ui/fonts.css names no Fontsource file: update buildCss in site/build.mjs");
  }
  for (const font of fonts) {
    if (!existsSync(font.from)) {
      throw new Error(`the font file ${font.file} is missing: run npm ci in web first`);
    }
  }
  const css = [
    "/* web/src/ui/tokens.css */",
    read(join(UI, "tokens.css")),
    "/* web/src/ui/fonts.css, with the font addresses made relative */",
    faces,
    "/* web/src/ui/base.css */",
    read(join(UI, "base.css")),
    "/* site/src/site.css */",
    read(join(SITE, "src", "site.css")),
  ].join("\n");
  return { css, fonts };
}

// The same rule as sparkPath in web/src/ui/Mark.tsx.
function sparkPath(cx, cy, rx, ry, k) {
  const n = (value) => Math.round(value * 100) / 100;
  return (
    `M${n(cx)} ${n(cy - ry)}` +
    `Q${n(cx + k)} ${n(cy - k)} ${n(cx + rx)} ${n(cy)}` +
    `Q${n(cx + k)} ${n(cy + k)} ${n(cx)} ${n(cy + ry)}` +
    `Q${n(cx - k)} ${n(cy + k)} ${n(cx - rx)} ${n(cy)}` +
    `Q${n(cx - k)} ${n(cy - k)} ${n(cx)} ${n(cy - ry)}Z`
  );
}

/** Returns the large drawing of the mark as inline SVG, read from web/src/ui/Mark.tsx. */
export function markSvg() {
  const source = read(join(UI, "Mark.tsx"));
  const body = /const SPORK_LARGE =([\s\S]*?);/.exec(source);
  const transform = /const LARGE_TRANSFORM = "([^"]+)";/.exec(source);
  const spark = /<path d=\{SPORK_LARGE\}[\s\S]*?sparkPath\(([^)]*)\)/.exec(source);
  if (!body || !transform || !spark) {
    throw new Error("web/src/ui/Mark.tsx changed shape: update markSvg in site/build.mjs");
  }
  const d = [...body[1].matchAll(/"([^"]*)"/g)].map((match) => match[1]).join("").trim();
  const args = spark[1].split(",").map((value) => Number(value.trim()));
  if (args.length !== 5 || args.some(Number.isNaN)) {
    throw new Error("web/src/ui/Mark.tsx changed shape: update markSvg in site/build.mjs");
  }
  return (
    `<svg class="mark" viewBox="0 0 48 48" fill="currentColor" aria-hidden="true" focusable="false">` +
    `<path d="${d}" transform="${transform[1]}"/>` +
    `<path class="mark-spark" d="${sparkPath(...args)}"/></svg>`
  );
}

/** Reads a release file. A missing path or a file that holds null means no release. */
export function loadRelease(path) {
  if (!path) return null;
  const value = JSON.parse(read(path));
  return value === null ? null : validateRelease(value);
}

function fill(template, values, name) {
  const out = template.replace(/\{\{([a-z_]+)\}\}/g, (_, key) => {
    if (!(key in values)) throw new Error(`${name}: no value for {{${key}}}`);
    return values[key];
  });
  return out;
}

/** Builds the site into outDir and returns the absolute path of the folder. */
export function buildSite({ outDir = join(SITE, "dist"), release = null, includeShare = false } = {}) {
  const out = resolve(outDir);
  if (existsSync(out) && readdirSync(out).length > 0 && !existsSync(join(out, ".nojekyll"))) {
    throw new Error(`${out} is not empty and is not a build of the site: the build does not delete it`);
  }
  rmSync(out, { recursive: true, force: true });
  mkdirSync(join(out, "assets", "fonts"), { recursive: true });

  const { css, fonts } = buildCss();
  writeFileSync(join(out, "assets", "site.css"), css);
  for (const font of fonts) cpSync(font.from, join(out, "assets", "fonts", font.file));
  cpSync(join(WEB, "public", "favicon.svg"), join(out, "favicon.svg"));
  const staticDir = join(SITE, "static");
  if (existsSync(staticDir)) cpSync(staticDir, out, { recursive: true });
  for (const file of ["robots.txt", "sitemap.xml"]) cpSync(join(SITE, "src", file), join(out, file));
  writeFileSync(join(out, ".nojekyll"), "");

  const shared = {
    site_url: SITE_URL,
    mark: markSvg(),
    non_affiliation: escapeHtml(nonAffiliation()),
    get: renderGet(release, LINKS),
  };
  for (const [key, value] of Object.entries(LINKS)) shared[`link_${key}`] = escapeHtml(value);

  const pages = [
    ["index.html", ""],
    ["404.html", "/"],
  ];
  if (includeShare) pages.push(["share.html", ""]);
  for (const [page, root] of pages) {
    const values = { ...shared, root };
    values.header = fill(read(join(SITE, "src", "partials", "header.html")), values, "header.html");
    values.footer = fill(read(join(SITE, "src", "partials", "footer.html")), values, "footer.html");
    const html = fill(read(join(SITE, "src", page)), values, page);
    if (html.includes("{{")) throw new Error(`${page}: a placeholder is left`);
    writeFileSync(join(out, page), html);
  }
  return out;
}

const isMain = process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  const args = process.argv.slice(2);
  const outAt = args.indexOf("--out");
  const releaseAt = args.indexOf("--release");
  const out = buildSite({
    outDir: outAt >= 0 ? args[outAt + 1] : undefined,
    release: loadRelease(releaseAt >= 0 ? args[releaseAt + 1] : process.env.SITE_RELEASE),
  });
  console.log(`Built the site in ${out}`);
}
