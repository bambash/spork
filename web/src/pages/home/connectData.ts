// The address that Home shows for a tool to reach the gateway. Pure rules: no
// read, no key. The gateway speaks HTTP, and each address comes as a full
// base URL that ends in /v1.

/** The base URL to show, and whether it works on the machine that runs Spork only. */
export interface ClientAddress {
  readonly url: string;
  readonly machineOnly: boolean;
}

// The names of this machine, as a browser sees them on the page.
const LOOPBACK = new Set(["127.0.0.1", "localhost", "[::1]"]);

/** The host of a URL, or null for a text that is not a URL. */
function hostOfUrl(url: string): string | null {
  try {
    return new URL(url).hostname;
  } catch {
    return null;
  }
}

/**
 * The base URL to show on a page opened at host, or null when the gateway
 * does not listen. A URL whose host is the page's host wins. Else the first
 * URL is shown. It works only on this machine when the page is on another
 * device and the first URL is a loopback address.
 */
export function clientAddress(urls: readonly string[], host: string): ClientAddress | null {
  const first = urls[0];
  if (first === undefined) {
    return null;
  }
  const same = urls.find((url) => hostOfUrl(url) === host);
  if (same !== undefined) {
    return { url: same, machineOnly: false };
  }
  const firstHost = hostOfUrl(first);
  const machineOnly = !LOOPBACK.has(host) && firstHost !== null && LOOPBACK.has(firstHost);
  return { url: first, machineOnly };
}
