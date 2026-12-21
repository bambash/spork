import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { certificateFileText, downloadAuthority } from "./certificate";

// Invented base64 bodies. They decode, and they are not a real certificate.
const CERTIFICATE = ["-----BEGIN CERTIFICATE-----", "QUJDREVGR0g=", "-----END CERTIFICATE-----"].join("\n");
const KEY = ["-----BEGIN PRIVATE KEY-----", "QUJDREVGR0g=", "-----END PRIVATE KEY-----"].join("\n");

describe("certificateFileText", () => {
  test("keeps one certificate block and ends it with a line break", () => {
    expect(certificateFileText(`${CERTIFICATE}\n`)).toBe(`${CERTIFICATE}\n`);
    expect(certificateFileText(CERTIFICATE)).toBe(`${CERTIFICATE}\n`);
  });

  test("holds exactly one CERTIFICATE block and no key text", () => {
    const text = certificateFileText(CERTIFICATE);
    expect(text?.match(/-----BEGIN CERTIFICATE-----/g)).toHaveLength(1);
    expect(text?.match(/-----END CERTIFICATE-----/g)).toHaveLength(1);
    expect(text).not.toContain("PRIVATE KEY");
  });

  test.each([
    { name: "an empty text", pem: "" },
    { name: "a line of text that is not a certificate", pem: "not a certificate" },
    { name: "a private key", pem: KEY },
    { name: "a certificate followed by a key", pem: `${CERTIFICATE}\n${KEY}` },
    { name: "two certificates", pem: `${CERTIFICATE}\n${CERTIFICATE}` },
    { name: "a body line that is not base64", pem: `${CERTIFICATE.replace("QUJDREVGR0g=", "not base64!")}` },
    { name: "a body that does not decode", pem: CERTIFICATE.replace("QUJDREVGR0g=", "QUJDR") },
    { name: "a certificate with no body", pem: "-----BEGIN CERTIFICATE-----\n-----END CERTIFICATE-----" },
  ])("refuses $name", ({ pem }) => {
    expect(certificateFileText(pem)).toBeNull();
  });
});

describe("downloadAuthority", () => {
  let blobs: Blob[];
  let clicked: { download: string; href: string }[];
  let revoked: string[];

  beforeEach(() => {
    vi.useFakeTimers();
    blobs = [];
    clicked = [];
    revoked = [];
    URL.createObjectURL = vi.fn((blob: Blob) => {
      blobs.push(blob);
      return `blob:spork-test-${blobs.length}`;
    });
    URL.revokeObjectURL = vi.fn((url: string) => {
      revoked.push(url);
    });
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push({ download: this.download, href: this.href });
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  test("saves spork-ca.crt as PEM text from a blob, with no fetch", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch");
    expect(downloadAuthority(CERTIFICATE)).toBe(true);
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(clicked).toEqual([{ download: "spork-ca.crt", href: "blob:spork-test-1" }]);
    expect(blobs).toHaveLength(1);
    expect(blobs[0]?.type).toBe("application/x-pem-file");
    expect(await blobs[0]?.text()).toBe(`${CERTIFICATE}\n`);
  });

  test("revokes the object URL after the click", () => {
    downloadAuthority(CERTIFICATE);
    expect(revoked).toEqual([]);
    vi.advanceTimersByTime(1000);
    expect(revoked).toEqual(["blob:spork-test-1"]);
  });

  test("saves nothing for a text that is not one certificate", () => {
    expect(downloadAuthority(KEY)).toBe(false);
    expect(URL.createObjectURL).not.toHaveBeenCalled();
    expect(clicked).toEqual([]);
  });
});
