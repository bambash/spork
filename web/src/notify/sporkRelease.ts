// The address that the notice of a newer release of Spork leads to. The
// daemon names it. The workbench checks it and loads nothing from it: the
// user opens it.

/**
 * Returns the address when the daemon names one that is safe to open: an
 * https address with no user name and no password. Returns null for a
 * missing, empty or unsafe value, and for a value that is not an address.
 */
export function releaseLink(url: string | undefined): string | null {
  if (url === undefined || url === "" || /\s/.test(url)) {
    return null;
  }
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return null;
  }
  if (parsed.protocol !== "https:" || parsed.username !== "" || parsed.password !== "") {
    return null;
  }
  return url;
}
