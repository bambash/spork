import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

import { escapeHtml, formatDate, formatSize, parseSums, renderGet, validateRelease } from "../lib/html.mjs";

const fixture = JSON.parse(readFileSync(new URL("./fixtures/release.json", import.meta.url), "utf8"));
const links = {
  repo: "https://github.com/bambash/spork",
  releases: "https://github.com/bambash/spork/releases",
  install_linux: "https://github.com/bambash/spork/blob/main/docs/guide/install.md#linux-and-wsl2",
};

test("formatSize uses the units of Windows", () => {
  const cases = [
    [1, "<1 MB"],
    [400_000, "<1 MB"],
    [1_048_576, "1 MB"],
    [25_165_824, "24 MB"],
    [1_073_741_823, "1 GB"],
    [1_073_741_824, "1 GB"],
    [1_610_612_736, "1.5 GB"],
  ];
  for (const [bytes, text] of cases) assert.equal(formatSize(bytes), text);
  assert.throws(() => formatSize(0));
  assert.throws(() => formatSize(1.5));
});

test("formatDate writes the month in words", () => {
  assert.equal(formatDate("2027-01-15"), "January 15, 2027");
});

test("escapeHtml escapes markup and quotes", () => {
  assert.equal(escapeHtml(`<a href="x">&'`), "&lt;a href=&quot;x&quot;&gt;&amp;&#39;");
});

test("validateRelease keeps a good release and names a bad field", () => {
  assert.deepEqual(validateRelease(fixture), fixture);
  const cases = [
    ["version", { version: "v0.1" }],
    ["sha256", { sha256: fixture.sha256.toUpperCase() }],
    ["url", { url: "https://example.com/spork-windows-arm64.zip" }],
    ["size_bytes", { size_bytes: 0 }],
    ["published", { published: "15 January 2027" }],
    ["notes_url", { notes_url: "https://example.com/notes" }],
    ["winget", { winget: "<b>" }],
  ];
  for (const [field, change] of cases) {
    assert.throws(() => validateRelease({ ...fixture, ...change }), new RegExp(field));
  }
});

test("parseSums finds the line of the file", () => {
  const other = "a".repeat(64);
  const text = `${other} *other.zip\n${fixture.sha256}  spork-windows-arm64.zip\n`;
  assert.equal(parseSums(text, "spork-windows-arm64.zip"), fixture.sha256);
  assert.throws(() => parseSums(text, "missing.zip"));
});

test("renderGet without a release says so and shows the build from source", () => {
  const html = renderGet(null, links);
  assert.match(html, /No release yet/);
  assert.match(html, /bin\\spork\.exe serve --demo/);
  assert.doesNotMatch(html, /Download/);
  assert.ok(html.includes(`href="${links.install_linux}"`), "the Linux link");
  assert.match(html, /Linux and WSL2 guide/);
});

test("renderGet with a release shows the file, the size and the checksum", () => {
  const html = renderGet(fixture, links);
  assert.match(html, /Spork 0\.1\.0/);
  assert.match(html, /Download spork-windows-arm64\.zip/);
  assert.match(html, /Zip archive, 24 MB/);
  assert.match(html, /January 15, 2027/);
  assert.ok(html.includes(fixture.sha256));
  assert.ok(html.includes("Get-FileHash .\\spork-windows-arm64.zip -Algorithm SHA256 "));
  assert.ok(html.includes("Expand-Archive .\\spork-windows-arm64.zip -DestinationPath spork"));
  assert.doesNotMatch(html, /winget/);
  assert.match(renderGet({ ...fixture, winget: "Example.Spork" }, links), /winget install --id Example\.Spork --exact/);
  assert.ok(html.includes(`href="${links.install_linux}"`), "the Linux link");
  assert.match(html, /Linux and WSL2 guide/);
});
