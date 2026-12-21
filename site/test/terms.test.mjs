import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

import { checkTerms, siteProblems, termPattern } from "../check.mjs";

// Writes one page with the text, checks it for the term, and returns the problems.
function hits(t, text, term = "bar") {
  const dir = mkdtempSync(join(tmpdir(), "spork-site-terms-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, "page.html"), text);
  return checkTerms([dir], [term]);
}


test("a term inside a longer word passes, and camel case is lower-cased first", (t) => {
  for (const text of ["barn", "crowbar", "crowBar"]) {
    assert.deepEqual(hits(t, text), [], text);
  }
});

test("a term as a whole word fails, in any case, next to a hyphen, a dot or a slash", (t) => {
  for (const text of ["bar", "BAR", "bar-code", "the bar.", "x/bar/y"]) {
    const got = hits(t, text);
    assert.equal(got.length, 1, text);
    assert.match(got[0], /holds forbidden term number 1$/, text);
  }
});

test("a digit or an underscore next to a term is not a boundary", (t) => {
  for (const text of ["bar2", "2bar", "bar_backup", "my_bar"]) {
    assert.equal(hits(t, text).length, 1, text);
  }
});

test("a term that starts with a dot has no condition before it", (t) => {
  assert.equal(hits(t, "foo.bar", ".bar").length, 1);
  assert.deepEqual(hits(t, "foo.barn", ".bar"), []);
});

test("a term that ends with a hyphen has no condition after it", (t) => {
  assert.equal(hits(t, "bar-x", "bar-").length, 1);
  assert.deepEqual(hits(t, "crowbar-x", "bar-"), []);
});

test("the term number counts from the first term", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "spork-site-terms-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, "page.html"), "only foo here");
  assert.deepEqual(checkTerms([dir], ["bar", "foo"]), [`${join(dir, "page.html")}: holds forbidden term number 2`]);
});

test("termPattern escapes the characters of a term", () => {
  assert.ok(termPattern("a.b").test("x a.b y"));
  assert.ok(!termPattern("a.b").test("x axb y"));
});

test("siteProblems is the entry point of the command line: it reports a banned phrase and a term", (t) => {
  const dist = mkdtempSync(join(tmpdir(), "spork-site-entry-"));
  t.after(() => rmSync(dist, { recursive: true, force: true }));
  writeFileSync(join(dist, "index.html"), "<!doctype html><html><body><p>Spork can simply run bar.</p></body></html>");
  const problems = siteProblems(dist, ["bar"], undefined, [dist]);
  assert.ok(problems.some((p) => p.includes('banned phrase "simply"')), problems.join("; "));
  assert.ok(problems.some((p) => p.includes("holds forbidden term number 1")), problems.join("; "));
});
