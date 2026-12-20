import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

import { checkSite, checkTerms, readTerms } from "../check.mjs";

const GOOD = `<!doctype html><html lang="en"><head><link rel="stylesheet" href="assets/site.css">
<link rel="canonical" href="https://rtxspork.com/"><meta property="og:image" content="https://rtxspork.com/a.png"></head>
<body id="top"><a href="#top">Top</a><a href="https://github.com/bambash/spork">Source</a>
<picture><source srcset="shots/a.png" media="(prefers-color-scheme: dark)"><img src="shots/a.png" alt="A" width="1" height="1"></picture>
</body></html>`;

// Makes a small build in a temporary folder. extra changes the page.
function fakeDist(t, page = GOOD, css = `@font-face { src: url("fonts/a.woff2"); }`) {
  const dist = mkdtempSync(join(tmpdir(), "spork-site-check-"));
  t.after(() => rmSync(dist, { recursive: true, force: true }));
  mkdirSync(join(dist, "assets", "fonts"), { recursive: true });
  mkdirSync(join(dist, "shots"));
  writeFileSync(join(dist, "index.html"), page);
  writeFileSync(join(dist, "assets", "site.css"), css);
  writeFileSync(join(dist, "assets", "fonts", "a.woff2"), "");
  writeFileSync(join(dist, "shots", "a.png"), "");
  writeFileSync(join(dist, "a.png"), "");
  return dist;
}

test("a good build passes", (t) => {
  assert.deepEqual(checkSite(fakeDist(t)), []);
});

test("problems are found", (t) => {
  const cases = [
    ["another server", GOOD.replace("</body>", `<img src="https://github.com/x.png" alt="" width="1" height="1"></body>`)],
    ["not on the list", GOOD.replace("</body>", `<a href="https://example.com/">x</a></body>`)],
    ["is missing", GOOD.replace("</body>", `<a href="missing.html">x</a></body>`)],
    ["names no element", GOOD.replace("</body>", `<a href="#nowhere">x</a></body>`)],
    ["has a script", GOOD.replace("</body>", `<script src="a.js"></script></body>`)],
    ["http://", GOOD.replace("</body>", `<p>http://example.com</p></body>`)],
    ["no alt", GOOD.replace(` alt="A"`, "")],
    ["mail address", GOOD.replace("</body>", `<a href="mailto:someone@example.com">x</a></body>`)],
  ];
  for (const [words, page] of cases) {
    const problems = checkSite(fakeDist(t, page));
    assert.ok(problems.some((p) => p.includes(words)), `${words}: ${problems.join("; ")}`);
  }
  const css = checkSite(fakeDist(t, GOOD, `@font-face { src: url("https://cdn.example.com/a.woff2"); }`));
  assert.ok(css.some((p) => p.includes("not a relative file")));
});

test("a forbidden term is found and not printed", (t) => {
  const dist = fakeDist(t, GOOD.replace("Source", "Invented Secret Name"));
  const problems = checkTerms([dist], ["invented secret NAME"]);
  assert.equal(problems.length, 1);
  assert.match(problems[0], /forbidden term number 1/);
  assert.doesNotMatch(problems[0].toLowerCase(), /secret/);
});

test("readTerms reads one term per line", () => {
  assert.deepEqual(readTerms("a\n\n b \r\nc"), ["a", "b", "c"]);
  assert.deepEqual(readTerms(""), []);
});
