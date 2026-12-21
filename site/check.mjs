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
export function checkSite(dist, rules = readProseRules()) {
  const problems = [];
  const files = walk(dist, new Set());
  const name = (file) => relative(dist, file).split(sep).join("/");
  const pages = new Map(files.filter((f) => f.endsWith(".html")).map((f) => [f, readFileSync(f, "utf8")]));

  for (const [file, html] of pages) {
    const where = name(file);
    problems.push(...prosePhraseProblems(visibleText(html), rules, where));
    if (file === join(dist, "index.html")) problems.push(...homeWordProblems(html, rules.site, where));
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

/**
 * Returns a problem for every text file under the roots that holds a term.
 * Case does not matter. A term matches under the rule of termPattern.
 */
export function checkTerms(roots, terms) {
  const problems = [];
  const patterns = terms.map((term) => termPattern(term.toLowerCase()));
  for (const root of roots) {
    if (!existsSync(root)) continue;
    for (const file of walk(root)) {
      if (!TEXT.has(extname(file))) continue;
      const text = readFileSync(file, "utf8").toLowerCase();
      patterns.forEach((pattern, index) => {
        if (pattern.test(text)) problems.push(`${file}: holds forbidden term number ${index + 1}`);
      });
    }
  }
  return problems;
}

/**
 * Returns the pattern that matches a lower-case term in lower-case text.
 *
 * An ASCII letter may not stand before the term when the term starts with a
 * letter, and may not stand after it when the term ends with a letter. A term
 * that starts or ends with another character has no condition on that side.
 * The same rule is in tools/scan_terms.py, in term_pattern. Keep the two in step.
 */
export function termPattern(term) {
  const before = /^[A-Za-z]/.test(term) ? "(?<![A-Za-z])" : "";
  const after = /[A-Za-z]$/.test(term) ? "(?![A-Za-z])" : "";
  return new RegExp(`${before}${term.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}${after}`);
}

const NAMED_ENTITIES = {
  amp: "&",
  lt: "<",
  gt: ">",
  quot: '"',
  apos: "'",
  nbsp: "\u00a0",
  mdash: "\u2014",
  ndash: "\u2013",
  rsquo: "\u2019",
  lsquo: "\u2018",
  rdquo: "\u201d",
  ldquo: "\u201c",
  hellip: "\u2026",
  middot: "\u00b7",
};

/**
 * Decodes the named and the numeric character references of a text, each in one
 * pass, so that "&amp;mdash;" stays the text "&mdash;". An unknown name stays as it is.
 */
export function decodeEntities(text) {
  return text.replace(/&(#x[0-9a-fA-F]+|#\d+|[A-Za-z]+);/g, (whole, name) => {
    if (name[0] === "#") {
      const code = name[1] === "x" || name[1] === "X" ? parseInt(name.slice(2), 16) : Number(name.slice(1));
      return code <= 0x10ffff ? String.fromCodePoint(code) : whole;
    }
    return NAMED_ENTITIES[name] ?? whole;
  });
}

/** Reads the prose rules that tools/check_prose.py shares with this check. */
export function readProseRules(path = join(REPO, "tools", "prose-rules.json")) {
  return JSON.parse(readFileSync(path, "utf8"));
}

const WORD = /[\p{L}\p{N}]/u;
const EDGE = /^[^\p{L}\p{N}]+|[^\p{L}\p{N}]+$/gu;
const VOID = new Set(["area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"]);
const TEXT_OFF = new Set(["code", "pre", "script", "style"]);
const TOKEN = /<!--[\s\S]*?-->|<![^>]*>|<(\/?)([A-Za-z][A-Za-z0-9-]*)((?:[^>"']|"[^"]*"|'[^']*')*)>|[^<]+|</g;

/**
 * Returns the visible text of a page: no code, no figure of code, no attribute
 * and no tag. Character references are decoded, so &amp;mdash; is not a dash.
 */
export function visibleText(html) {
  const tagless = html
    .replace(/<figure\b[^>]*class="(?:[^"]*\s)?code(?:\s[^"]*)?"[\s\S]*?<\/figure>/g, " ")
    .replace(/<(code|pre|script|style)\b[\s\S]*?<\/\1>/g, " ")
    .replace(/<!--[\s\S]*?-->/g, " ")
    .replace(/<[^>]*>/g, " ");
  return decodeEntities(tagless).replace(/\s+/g, " ").trim();
}

/** Counts the words of a text. A word is a token with a letter or a digit. */
export function countWords(text) {
  return text.split(/\s+/).filter((token) => WORD.test(token)).length;
}

/**
 * Returns the elements of a page, each with its tag, its classes, its open
 * ancestors, its text and its prose. The prose leaves out code and preformatted text.
 */
export function parseElements(html) {
  const done = [];
  const stack = [];
  const finish = (el) => done.push(el);
  for (const match of html.matchAll(TOKEN)) {
    const [whole, slash, rawTag, attrs = ""] = match;
    if (rawTag === undefined) {
      if (whole.startsWith("<!") || whole.startsWith("<?")) continue;
      const inCode = stack.some((el) => TEXT_OFF.has(el.tag));
      const chunk = decodeEntities(whole);
      for (const el of stack) {
        el.text += chunk;
        if (!inCode) el.prose += chunk;
      }
      continue;
    }
    const tag = rawTag.toLowerCase();
    if (slash) {
      const at = stack.findLastIndex((el) => el.tag === tag);
      if (at >= 0) while (stack.length > at) finish(stack.pop());
      continue;
    }
    const cls = /\sclass="([^"]*)"/.exec(attrs)?.[1] ?? "";
    const el = {
      tag,
      classes: cls.split(/\s+/).filter(Boolean),
      parents: stack.map(({ tag: t, classes }) => ({ tag: t, classes })),
      text: "",
      prose: "",
    };
    if (VOID.has(tag) || /\/\s*$/.test(attrs)) {
      finish(el);
    } else {
      stack.push(el);
    }
  }
  while (stack.length > 0) finish(stack.pop());
  return done;
}

/** Returns the feature points of a page: each li of a ul with class points. */
export function featurePoints(html) {
  return parseElements(html).filter((el) => el.tag === "li" && isPointList(el.parents.at(-1)));
}

function isPointList(parent) {
  return parent?.tag === "ul" && parent.classes.includes("points");
}

const OUTSIDE_RUNNING_TEXT = new Set(["figure", "table", "ul", "ol", "li", "dl", "header", "footer"]);

/** Returns the prose of the running text of a page: each p outside a figure, a table, a list, a header or a footer. */
export function runningText(html) {
  return parseElements(html)
    .filter((el) => el.tag === "p" && !el.parents.some((p) => OUTSIDE_RUNNING_TEXT.has(p.tag)))
    .map((el) => el.prose);
}

/** Returns a problem for each banned phrase or pattern, and for an em dash when the rules forbid it. */
export function prosePhraseProblems(raw, rules, where) {
  const text = raw.replaceAll("\u2019", "'");
  const problems = [];
  for (const phrase of rules.banned_phrases) {
    const words = phrase.split(/\s+/).map((word) => word.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("\\s+");
    if (new RegExp(`(?<![A-Za-z])${words}(?![A-Za-z])`, "i").test(text)) {
      problems.push(`${where}: has the banned phrase "${phrase}"`);
    }
  }
  const sentences = text.split(/(?<=[.?!])\s+/);
  for (const source of rules.banned_patterns) {
    const pattern = new RegExp(source, "i");
    if (sentences.some((sentence) => pattern.test(sentence))) {
      problems.push(`${where}: has the banned pattern ${source}`);
    }
  }
  if (!rules.em_dash && text.includes("\u2014")) {
    problems.push(`${where}: has an em dash`);
  }
  return problems;
}

/** Returns the problems of the words of the home page: feature points and running text. */
export function homeWordProblems(html, site, where) {
  const problems = [];
  for (const point of featurePoints(html)) {
    const text = point.text.replace(/\s+/g, " ").trim();
    const words = countWords(text);
    if (words > site.point_max_words) {
      problems.push(`${where}: a feature point has ${words} words; the limit is ${site.point_max_words}: "${text}"`);
    }
    const tokens = text.toLowerCase().split(/\s+/).map((token) => token.replace(EDGE, ""));
    for (const word of site.point_condition_words) {
      if (tokens.includes(word.toLowerCase())) {
        problems.push(`${where}: a feature point has the condition word "${word}": "${text}"`);
      }
    }
    if (text.endsWith(".")) problems.push(`${where}: a feature point ends with a period: "${text}"`);
  }
  const total = runningText(html).reduce((sum, text) => sum + countWords(text), 0);
  if (total > site.home_running_text_max_words) {
    problems.push(`${where}: the running text has ${total} words; the limit is ${site.home_running_text_max_words}`);
  }
  return problems;
}

/**
 * Returns the problems of a build: the page checks and the term check. The
 * command line runs this function, so a test of it tests the command line.
 */
export function siteProblems(dist, terms, rules = readProseRules(), roots = [dist, SITE, join(REPO, "tools", "site-shots")]) {
  return [...checkSite(dist, rules), ...checkTerms(roots, terms)];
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
  const problems = siteProblems(dist, terms);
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
