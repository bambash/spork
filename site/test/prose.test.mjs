import assert from "node:assert/strict";
import test from "node:test";

import {
  countWords,
  featurePoints,
  homeWordProblems,
  parseElements,
  prosePhraseProblems,
  readProseRules,
  runningText,
  visibleText,
} from "../check.mjs";

const rules = readProseRules();
const SITE = { point_max_words: 9, point_condition_words: ["unless", "when", "if", "after", "until", "while", "once"], home_running_text_max_words: 100 };

// A home page with one feature point list and the given body.
const page = (body) => `<!doctype html><html lang="en"><body><main>${body}</main></body></html>`;
const points = (...items) => page(`<ul class="points">${items.map((item) => `<li>${item}</li>`).join("")}</ul>`);

function words(count, word = "word") {
  return Array.from({ length: count }, () => word).join(" ");
}

test("a feature point of nine words passes and one of ten words fails", () => {
  assert.deepEqual(homeWordProblems(points(words(9)), SITE, "index.html"), []);
  const got = homeWordProblems(points(words(10)), SITE, "index.html");
  assert.equal(got.length, 1);
  assert.match(got[0], /a feature point has 10 words; the limit is 9/);
});

test("a feature point with a condition word fails, in any case", () => {
  for (const item of ["Installs when a model loads", "When a model loads", "Stops, unless asked", "Runs if idle"]) {
    const got = homeWordProblems(points(item), SITE, "index.html");
    assert.equal(got.length, 1, item);
    assert.match(got[0], /condition word/, item);
  }
});

test("a condition word inside another word does not fail", () => {
  assert.deepEqual(homeWordProblems(points("Whenever the sky is clear"), SITE, "index.html"), []);
});

test("a feature point that ends with a period fails", () => {
  const got = homeWordProblems(points("Installs Basalt."), SITE, "index.html");
  assert.equal(got.length, 1);
  assert.match(got[0], /ends with a period/);
});

test("a feature point counts the words of its code", () => {
  assert.equal(homeWordProblems(points("<code>spork launch claude-code</code>"), SITE, "index.html").length, 0);
  assert.deepEqual(featurePoints(points("A <code>b</code>"))[0].parents.at(-1).classes, ["points"]);
});

test("the running text of 101 words fails and 100 words passes", () => {
  const limit = rules.site.home_running_text_max_words;
  assert.equal(limit, 100);
  assert.deepEqual(homeWordProblems(page(`<p>${words(limit)}</p>`), rules.site, "index.html"), []);
  const over = homeWordProblems(page(`<p>${words(limit + 1)}</p>`), rules.site, "index.html");
  assert.equal(over.length, 1);
  assert.match(over[0], /the running text has 101 words; the limit is 100/);
});

test("the running text leaves out code, figures, tables, lists, headers and footers", () => {
  const html = page(`
    <p>Counted words here.</p>
    <figure class="code"><p>not counted</p><pre><code>not counted at all</code></pre></figure>
    <table><tr><td><p>not counted</p></td></tr></table>
    <ul><li><p>not counted</p></li></ul>
    <p>Code <code>not counted</code> counted</p>
    <header><p>not counted</p></header>
    <footer><p>not counted</p></footer>`);
  assert.deepEqual(runningText(html).map(countWords), [3, 2]);
});

test("the real rules give the feature point and running text limits", () => {
  assert.equal(rules.site.point_max_words, 9);
  assert.equal(rules.site.home_running_text_max_words, 100);
  assert.ok(rules.site.point_condition_words.includes("unless"));
});

test("a banned phrase in a paragraph fails", () => {
  const got = prosePhraseProblems(visibleText(page("<p>Spork can simply run.</p>")), rules, "index.html");
  assert.equal(got.length, 1);
  assert.match(got[0], /banned phrase "simply"/);
});

test("the same banned phrase inside code passes", () => {
  const html = page("<p>Run <code>spork simply</code> now.</p><pre>spork unlock</pre>");
  assert.deepEqual(prosePhraseProblems(visibleText(html), rules, "index.html"), []);
});

test("a banned phrase inside a longer word or an attribute passes", () => {
  const html = page('<p>An oversimply made unlocked tool.</p><a title="simply">Read</a>');
  assert.deepEqual(prosePhraseProblems(visibleText(html), rules, "index.html"), []);
});

test("a banned pattern and an em dash fail in the visible text", () => {
  const text = "Spork is not only fast but small. Spork \u2014 runs.";
  const got = prosePhraseProblems(text, rules, "index.html");
  assert.ok(got.some((p) => p.includes("banned pattern")), got.join("; "));
  assert.ok(got.some((p) => p.includes("em dash")), got.join("; "));
});

test("visible text drops the code figures, the scripts and the comments", () => {
  const html = page('<!-- simply --><figure class="code"><figcaption>simply</figcaption><pre>simply</pre></figure><p>Plain</p>');
  assert.equal(visibleText(html), "Plain");
});

test("countWords counts tokens with a letter or a digit", () => {
  assert.equal(countWords("Windows 11 on Arm \u00b7 MIT \u00b7 Alpha"), 6);
  assert.equal(countWords(""), 0);
});

test("parseElements tracks the open ancestors of an element", () => {
  const [el] = parseElements('<div class="a"><p>text</p></div>').filter((e) => e.tag === "p");
  assert.deepEqual(el.parents, [{ tag: "div", classes: ["a"] }]);
  assert.equal(el.text, "text");
});
