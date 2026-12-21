import assert from "node:assert/strict";
import test from "node:test";

import { countWords, decodeEntities, prosePhraseProblems, readProseRules, runningText, visibleText } from "../check.mjs";

const rules = readProseRules();
const page = (body) => `<!doctype html><html lang="en"><body><main>${body}</main></body></html>`;

test("a named or numeric em dash fails the em-dash rule", () => {
  for (const body of ["<p>Spork runs &mdash; quietly.</p>", "<p>Spork runs &#8212; quietly.</p>", "<p>Spork runs &#x2014; quietly.</p>"]) {
    const got = prosePhraseProblems(visibleText(page(body)), rules, "index.html");
    assert.ok(got.some((p) => p.includes("an em dash")), body);
  }
});

test("an encoded ampersand does not make a reference", () => {
  assert.equal(decodeEntities("&amp;mdash;"), "&mdash;");
  assert.deepEqual(prosePhraseProblems(visibleText(page("<p>&amp;mdash;</p>")), rules, "index.html"), []);
});

test("a curly apostrophe in a banned phrase fails the phrase rule", () => {
  const got = prosePhraseProblems(visibleText(page("<p>it&rsquo;s worth noting</p>")), rules, "index.html");
  assert.ok(got.some((p) => p.includes("banned phrase")), got.join("; "));
});

test("a lone ampersand entity is not counted as a word", () => {
  assert.deepEqual(runningText(page("<p>&amp;</p>")).map(countWords), [0]);
  assert.equal(countWords(visibleText(page("<p>&amp;</p>"))), 0);
});

test("the common named entities decode", () => {
  assert.equal(decodeEntities("&lt;&gt;&quot;&apos;&nbsp;&ndash;&lsquo;&rdquo;&ldquo;&hellip;&middot;"), '<>"\'\u00a0\u2013\u2018\u201d\u201c\u2026\u00b7');
});
