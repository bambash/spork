// Text helpers of the site build: escaping, sizes and dates in the style of
// docs/brand.md, and the install part of the page.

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

/** Returns the HTML of the install part: the release, or the build from source before one. */
export function renderGet(release, links) {
  const releases = escapeHtml(links.releases);
  const linux = `<a class="link" href="${escapeHtml(links.install_linux)}">Linux and WSL2 guide</a>`;
  if (release === null) {
    return `<div class="get">
            <p class="get-version">No release yet</p>
            <p>Build from source: Git, Go 1.26, Node 24+.</p>
            <figure class="code">
              <figcaption>PowerShell</figcaption>
              <pre tabindex="0"><code>git clone ${escapeHtml(links.repo)}
cd spork
powershell -ExecutionPolicy Bypass -File tools\\build.ps1
bin\\spork.exe serve --demo   <span class="c"># pretend engine, no GPU</span>
bin\\spork.exe start          <span class="c"># real engines</span></code></pre>
            </figure>
            <p class="fineprint"><a class="link" href="${releases}">Releases</a> · ${linux}</p>
          </div>`;
  }
  const r = release;
  const file = escapeHtml(r.file);
  const winget =
    r.winget === ""
      ? ""
      : `
            <figure class="code">
              <figcaption>Or with winget</figcaption>
              <pre tabindex="0"><code>winget install --id ${escapeHtml(r.winget)} --exact</code></pre>
            </figure>`;
  return `<div class="get">
            <p class="get-version">Spork ${escapeHtml(r.version)}</p>
            <p class="get-meta">Windows on Arm · ${escapeHtml(formatDate(r.published))} · Zip archive, ${escapeHtml(formatSize(r.size_bytes))}</p>
            <p><a class="button button-primary" href="${escapeHtml(r.url)}">Download ${file}</a></p>
            <figure class="code">
              <figcaption>PowerShell, in the folder of the download</figcaption>
              <pre tabindex="0"><code>Get-FileHash .\\${file} -Algorithm SHA256   <span class="c"># must match the SHA-256 below</span>
Expand-Archive .\\${file} -DestinationPath spork
.\\spork\\spork.exe start
.\\spork\\spork.exe open</code></pre>
            </figure>
            <p class="hash">SHA-256 <code>${escapeHtml(r.sha256)}</code></p>${winget}
            <p class="fineprint"><a class="link" href="${escapeHtml(r.notes_url)}">Release notes</a> · <a class="link" href="${releases}">All releases</a> · ${linux}</p>
          </div>`;
}
