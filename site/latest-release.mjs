// Writes the facts of the latest public release to a JSON file for the site
// build. It is the only script of the site that uses the network. With no
// release it writes null, and the page says that there is no release yet.
//
//   node site/latest-release.mjs <output.json>
//
// GITHUB_TOKEN    optional, read from the environment, never printed
// SITE_WINGET_ID  optional, the winget package ID once one exists

import { writeFileSync } from "node:fs";

import { parseSums, validateRelease } from "./lib/html.mjs";

const API = "https://api.github.com/repos/bambash/spork/releases/latest";
const ASSET = "spork-windows-arm64.zip";
const SUMS = "SHA256SUMS";

const out = process.argv[2];
if (!out) {
  console.error("usage: node site/latest-release.mjs <output.json>");
  process.exit(2);
}
const headers = { Accept: "application/vnd.github+json", "User-Agent": "spork-site-build", "X-GitHub-Api-Version": "2022-11-28" };
if (process.env.GITHUB_TOKEN) headers.Authorization = `Bearer ${process.env.GITHUB_TOKEN}`;

const answer = await fetch(API, { headers });
if (answer.status === 404) {
  writeFileSync(out, "null\n");
  console.log("No release yet.");
  process.exit(0);
}
if (!answer.ok) throw new Error(`read the latest release: HTTP ${answer.status}`);
const release = await answer.json();
const asset = release.assets.find((a) => a.name === ASSET);
const sums = release.assets.find((a) => a.name === SUMS);
if (!asset || !sums) throw new Error(`the latest release has no ${asset ? SUMS : ASSET}`);
const sumsAnswer = await fetch(sums.browser_download_url, { headers: { "User-Agent": "spork-site-build" } });
if (!sumsAnswer.ok) throw new Error(`read ${SUMS}: HTTP ${sumsAnswer.status}`);
const facts = validateRelease({
  version: release.tag_name.replace(/^v/, ""),
  file: ASSET,
  url: asset.browser_download_url,
  sha256: parseSums(await sumsAnswer.text(), ASSET),
  size_bytes: asset.size,
  published: release.published_at.slice(0, 10),
  notes_url: release.html_url,
  winget: process.env.SITE_WINGET_ID ?? "",
});
writeFileSync(out, `${JSON.stringify(facts, null, 2)}\n`);
console.log(`Latest release: ${facts.version}`);
