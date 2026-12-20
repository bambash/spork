// Text helpers of the site build: escaping, sizes and dates in the style of
// docs/brand.md, and the "Get it" part of the page.

const MIB = 2 ** 20;
const GIB = 2 ** 30;
const RELEASES = "https://github.com/bambash/spork/releases/";

/** Escapes text for HTML content and for a quoted attribute. */
export function escapeHtml(text) {
  return String(text)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

/** Formats a size as Windows does: 1 MB is 2^20 bytes, 1 GB is 2^30 bytes. */
export function formatSize(bytes) {
  if (!Number.isSafeInteger(bytes) || bytes <= 0) {
    throw new Error("size_bytes must be a whole number above zero");
  }
  if (bytes < GIB) {
    const mb = Math.round(bytes / MIB);
    if (mb < 1) return "<1 MB";
    if (mb >= 1024) return "1 GB";
    return `${mb.toLocaleString("en-US")} MB`;
  }
  return `${Number((bytes / GIB).toFixed(1)).toLocaleString("en-US")} GB`;
}

/** Formats a date of the form 2027-01-15 as "January 15, 2027". */
export function formatDate(day) {
  return new Date(`${day}T00:00:00Z`).toLocaleDateString("en-US", {
    year: "numeric",
    month: "long",
    day: "numeric",
    timeZone: "UTC",
  });
}

/** Returns the release with only the known fields, or throws and names the bad field. */
export function validateRelease(value) {
  const fail = (field) => {
    throw new Error(`release: ${field} is missing or not valid`);
  };
  if (typeof value !== "object" || value === null) fail("the release");
  const { version, file, url, sha256, size_bytes, published, notes_url, winget = "" } = value;
  if (typeof version !== "string" || !/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(version)) fail("version");
  if (typeof file !== "string" || !/^[A-Za-z0-9._-]+$/.test(file)) fail("file");
  if (typeof url !== "string" || !url.startsWith(`${RELEASES}download/`) || !url.endsWith(`/${file}`)) fail("url");
  if (typeof sha256 !== "string" || !/^[0-9a-f]{64}$/.test(sha256)) fail("sha256");
  if (!Number.isSafeInteger(size_bytes) || size_bytes <= 0) fail("size_bytes");
  if (typeof published !== "string" || !/^\d{4}-\d{2}-\d{2}$/.test(published)) fail("published");
  if (typeof notes_url !== "string" || !notes_url.startsWith(`${RELEASES}tag/`)) fail("notes_url");
  if (typeof winget !== "string" || (winget !== "" && !/^[A-Za-z0-9][A-Za-z0-9.-]*$/.test(winget))) fail("winget");
  return { version, file, url, sha256, size_bytes, published, notes_url, winget };
}

/** Returns the SHA-256 of the file from the text of a SHA256SUMS file. */
export function parseSums(text, file) {
  for (const line of text.split(/\r?\n/)) {
    const match = /^([0-9a-fA-F]{64}) [ *](.+)$/.exec(line.trim());
    if (match && match[2] === file) return match[1].toLowerCase();
  }
  throw new Error(`SHA256SUMS has no line for ${file}`);
}

/** Returns the HTML of the "Get it" panel: the release, or the honest state before one. */
export function renderGet(release, links) {
  const releases = escapeHtml(links.releases);
  if (release === null) {
    return `<div class="get-panel">
          <div class="get-main">
            <p class="get-version">No release yet</p>
            <p>Spork is in early development. The first release, version 0.1.0 for Windows on Arm, is not out yet. When it is, this page shows its download, its size and its SHA-256 checksum.</p>
            <p><a class="link" href="${releases}">Follow the releases on GitHub</a></p>
          </div>
          <div class="get-side">
            <h3>Build it from source</h3>
            <p>You need Git, Go 1.26 and Node 24 or newer. Demo mode runs a pretend engine with pretend models, so you need no GPU to try it.</p>
            <figure class="command">
              <figcaption>In a terminal:</figcaption>
              <pre tabindex="0"><code>git clone ${escapeHtml(links.repo)}
cd spork/web
npm ci
npm run build
cd ..
go build -o bin/ ./cmd/...
bin/spork serve --demo</code></pre>
            </figure>
            <p>Then run <code>bin/spork open</code> in a second terminal. The workbench opens in your browser.</p>
          </div>
        </div>`;
  }
  const r = release;
  const file = escapeHtml(r.file);
  const winget =
    r.winget === ""
      ? ""
      : `
            <h3>Or install it with winget</h3>
            <figure class="command">
              <figcaption>In a terminal:</figcaption>
              <pre tabindex="0"><code>winget install --id ${escapeHtml(r.winget)} --exact</code></pre>
            </figure>`;
  return `<div class="get-panel">
          <div class="get-main">
            <p class="get-version">Spork ${escapeHtml(r.version)}</p>
            <p>For Windows on Arm. Released ${escapeHtml(formatDate(r.published))}.</p>
            <p><a class="button button-primary" href="${escapeHtml(r.url)}">Download ${file}</a></p>
            <p class="get-meta">Zip archive, ${escapeHtml(formatSize(r.size_bytes))}</p>
            <p><a class="link" href="${escapeHtml(r.notes_url)}">Release notes</a> · <a class="link" href="${releases}">All releases</a></p>
          </div>
          <div class="get-side">
            <h3>Check the download</h3>
            <p>The SHA-256 checksum of ${file}:</p>
            <p class="hash"><code>${escapeHtml(r.sha256)}</code></p>
            <figure class="command">
              <figcaption>In PowerShell, in the folder of the download:</figcaption>
              <pre tabindex="0"><code>Get-FileHash .\\${file} -Algorithm SHA256</code></pre>
            </figure>
            <p>The hash that PowerShell prints must match the checksum above. Upper and lower case do not matter.</p>
            <h3>Start it</h3>
            <ol class="steps">
              <li>Unzip the archive into a folder of your own.</li>
              <li>In that folder, run <code>.\\spork.exe start</code>.</li>
              <li>Run <code>.\\spork.exe open</code>. The workbench opens in your browser.</li>
            </ol>${winget}
          </div>
        </div>`;
}
