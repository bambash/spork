// The certificate of the certificate authority of Spork, as a file to save.
// The text comes from the API. This module saves only one certificate block,
// so a key or a second block never reaches the file.

/** The name of the saved file. */
export const AUTHORITY_FILE_NAME = "spork-ca.crt";

/** The type of the saved file: PEM text. */
export const AUTHORITY_FILE_TYPE = "application/x-pem-file";

/**
 * How long the object URL lives after the click. Some browsers read the URL
 * a moment after the click, so it is not revoked at once.
 */
const REVOKE_AFTER_MS = 1000;

const BEGIN = "-----BEGIN CERTIFICATE-----";
const END = "-----END CERTIFICATE-----";
const BASE64_LINE = /^[A-Za-z0-9+/]+={0,2}$/;

/**
 * Returns the text of one certificate block, with a line break at its end,
 * or null. The text must hold exactly one CERTIFICATE block and nothing
 * else: no other PEM block, no key, and no line that is not base64.
 */
export function certificateFileText(pem: string): string | null {
  const lines = pem.trim().split(/\r?\n/);
  if (lines.length < 3 || lines[0] !== BEGIN || lines[lines.length - 1] !== END) {
    return null;
  }
  const body = lines.slice(1, -1);
  if (!body.every((line) => BASE64_LINE.test(line))) {
    return null;
  }
  try {
    // The body must decode, so a cut or damaged text is not offered.
    atob(body.join(""));
  } catch {
    return null;
  }
  return `${lines.join("\n")}\n`;
}

/**
 * Saves the certificate of the authority as spork-ca.crt, built in the
 * browser from the PEM text. It fetches nothing. It returns false, and saves
 * nothing, when the text is not one certificate block.
 */
export function downloadAuthority(pem: string): boolean {
  const text = certificateFileText(pem);
  if (text === null) {
    return false;
  }
  const url = URL.createObjectURL(new Blob([text], { type: AUTHORITY_FILE_TYPE }));
  const link = document.createElement("a");
  link.href = url;
  link.download = AUTHORITY_FILE_NAME;
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), REVOKE_AFTER_MS);
  return true;
}
