import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

import { checkTerms, termPattern } from "../check.mjs";

// Writes one page per text with the term-check roots of a temporary folder.
function hits(t, text, term = "bar") {
  const dir = mkdtempSync(join(tmpdir(), "spork-site-terms-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, "page.html"), text);
  return checkTerms([dir], [term]);
}

test("a term inside a longer word passes", (t) => {
  assert.deepEqual(hits(t, "A barn and a crowbar."), []);
});

test("a term as a whole word fails, with a hyphen, a dot or in any case", (t) => {
  for (const text of ["bar", "bar-code", "the bar.", "BAR", "a/bar/b", "a (bar) b"]) {
    const got = hits(t, text);
    assert.equal(got.length, 1, text);
    assert.match(got[0], /holds forbidden term number 1/, text);
  }
});

test("a term next to a digit or an underscore passes", (t) => {
  assert.deepEqual(hits(t, "bar2 and 2bar and bar_x and x_bar"), []);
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
