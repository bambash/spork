// Checks a build of the site: every local link and file resolves, nothing
// loads from another server, there is no script, and no file of the site
// holds a term from SITE_FORBIDDEN_TERMS. The list of terms is never written
// to the output: a hit names the file and the number of the term.

import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, extname, join, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";

const SITE = dirname(fileURLToPath(import.meta.url));
const REPO = resolve(SITE, "..");

/** The only hosts that the page may link to. */
export const ALLOWED_HOSTS = new Set(["github.com", "varroa.dev", "rtxspork.com"]);

const TEXT = new Set([".html", ".css", ".txt", ".xml", ".svg", ".json", ".mjs", ".js", ".ts", ".md"]);
const SKIP = new Set(["node_modules", "dist", ".git"]);
const URL_ATTRS = new Set(["href", "src", "srcset", "poster", "action", "data", "formaction"]);

function walk(dir, skip = SKIP) {
  const files = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) {
      if (!skip.has(entry.name)) files.push(...walk(path, skip));
    } else {
      files.push(path);
    }
  }
  return files;
}

function idsOf(html) {
  return new Set([...html.matchAll(/\sid="([^"]+)"/g)].map((match) => match[1]));
}

// An address of another server is allowed only where a browser does not load it.
function plainLink(tag, attr, attrs) {
  if (tag === "a" && attr === "href") return true;
  if (tag === "link" && attr === "href" && /\srel="canonical"/.test(attrs)) return true;
  return tag === "meta" && attr === "content" && /\s(property="og:(url|image)"|name="twitter:image")/.test(attrs);
}

/** Returns the problems of the build in dist. An empty list means it passed. */
export function checkSite(dist) {
  const problems = [];
  const files = walk(dist, new Set());
  const name = (file) => relative(dist, file).split(sep).join("/");
  const pages = new Map(files.filter((f) => f.endsWith(".html")).map((f) => [f, readFileSync(f, "utf8")]));

  for (const [file, html] of pages) {
    const where = name(file);
    if (/<script\b/i.test(html)) problems.push(`${where}: has a script`);
    if (/<(iframe|object|embed)\b/i.test(html)) problems.push(`${where}: embeds another document`);
    if (/http:\/\//i.test(html)) problems.push(`${where}: has an http:// address`);
    if (/\sstyle="[^"]*url\(/i.test(html)) problems.push(`${where}: loads a resource from a style attribute`);
    for (const [img] of html.matchAll(/<img\b[^>]*>/gi)) {
      for (const attr of ["alt", "width", "height"]) {
        if (!new RegExp(`\\s${attr}="`).test(img)) problems.push(`${where}: an image has no ${attr}`);
      }
    }
    for (const [, rawTag, attrs] of html.matchAll(/<([a-zA-Z][a-zA-Z0-9]*)\b([^>]*)>/g)) {
      const tag = rawTag.toLowerCase();
      for (const [, rawAttr, rawValue] of attrs.matchAll(/\s([a-zA-Z:-]+)="([^"]*)"/g)) {
        const attr = rawAttr.toLowerCase();
        const value = rawValue.replaceAll("&amp;", "&");
        const isUrl = URL_ATTRS.has(attr) || (tag === "meta" && attr === "content" && /^(https?:)?\/\//i.test(value));
        if (!isUrl) continue;
        const refs = attr === "srcset" ? value.split(",").map((part) => part.trim().split(/\s+/)[0]) : [value];
        for (const ref of refs) {
          if (ref === "") {
            problems.push(`${where}: <${tag}> has an empty ${attr}`);
            continue;
          }
          if (/^mailto:/i.test(ref)) {
            problems.push(`${where}: has a mail address`);
            continue;
          }
          if (/^[a-z][a-z0-9+.-]*:/i.test(ref) || ref.startsWith("//")) {
            let url;
            try {
              url = new URL(ref.startsWith("//") ? `https:${ref}` : ref);
            } catch {
              problems.push(`${where}: cannot read the address in <${tag} ${attr}>`);
              continue;
            }
            if (url.protocol !== "https:") problems.push(`${where}: <${tag} ${attr}> uses ${url.protocol}`);
            else if (!ALLOWED_HOSTS.has(url.hostname)) problems.push(`${where}: links to a host that is not on the list: ${url.hostname}`);
            else if (!plainLink(tag, attr, attrs)) problems.push(`${where}: <${tag} ${attr}> loads a resource from another server`);
            continue;
          }
          const [path, fragment = ""] = ref.split("#");
          let target = path === "" ? file : path.startsWith("/") ? join(dist, path) : join(dirname(file), path);
          if (existsSync(target) && statSync(target).isDirectory()) target = join(target, "index.html");
          if (!existsSync(target)) {
            problems.push(`${where}: ${ref} is missing`);
            continue;
          }
          if (fragment !== "") {
            const page = pages.get(target);
            if (!page || !idsOf(page).has(fragment)) problems.push(`${where}: ${ref} names no element`);
          }
        }
      }
    }
  }

  for (const file of files.filter((f) => f.endsWith(".css"))) {
    const css = readFileSync(file, "utf8");
    const where = name(file);
    if (/@import\b/.test(css)) problems.push(`${where}: has an @import`);
    for (const [, raw] of css.matchAll(/url\(\s*["']?([^"')]+)["']?\s*\)/g)) {
      if (/^([a-z][a-z0-9+.-]*:|\/\/|\/)/i.test(raw)) {
        problems.push(`${where}: url(${raw}) is not a relative file`);
      } else if (!existsSync(join(dirname(file), raw))) {
        problems.push(`${where}: url(${raw}) is missing`);
      }
    }
  }
  return problems;
}

/** Reads the forbidden terms: one per line, blank lines ignored. */
export function readTerms(text = process.env.SITE_FORBIDDEN_TERMS) {
  return (text ?? "")
    .split(/\r?\n/)
    .map((term) => term.trim())
    .filter(Boolean);
}

/** Returns a problem for every text file under the roots that holds a term. Case does not matter. */
export function checkTerms(roots, terms) {
  const problems = [];
  const lowered = terms.map((term) => term.toLowerCase());
  for (const root of roots) {
    if (!existsSync(root)) continue;
    for (const file of walk(root)) {
      if (!TEXT.has(extname(file))) continue;
      const text = readFileSync(file, "utf8").toLowerCase();
      lowered.forEach((term, index) => {
        if (text.includes(term)) problems.push(`${file}: holds forbidden term number ${index + 1}`);
      });
    }
  }
  return problems;
}

const isMain = process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (isMain) {
  const args = process.argv.slice(2);
  const distAt = args.indexOf("--dist");
  const dist = resolve(distAt >= 0 ? args[distAt + 1] : join(SITE, "dist"));
  if (!existsSync(join(dist, "index.html"))) {
    console.error(`No build at ${dist}. Run node site/build.mjs first.`);
    process.exit(2);
  }
  const terms = readTerms();
  const problems = [...checkSite(dist), ...checkTerms([dist, SITE, join(REPO, "tools", "site-shots")], terms)];
  if (terms.length === 0) {
    if (args.includes("--require-terms")) problems.push("SITE_FORBIDDEN_TERMS is empty, so the term check cannot run.");
    else console.log("Note: SITE_FORBIDDEN_TERMS is empty, so the term check did not run.");
  }
  for (const problem of problems) console.error(problem);
  if (problems.length > 0) {
    console.error(`The site check found ${problems.length} problems.`);
    process.exit(1);
  }
  console.log("The site check passed.");
}
