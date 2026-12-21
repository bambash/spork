import { describe, expect, test } from "vitest";

import { releaseLink } from "./sporkRelease";

describe("releaseLink", () => {
  test.each([
    { name: "a release page of Spork", url: "https://github.com/bambash/spork/releases/tag/v0.2.0" },
    { name: "an https address on another site", url: "https://example.com/releases/v0.2.0?x=1#top" },
  ])("keeps $name exactly as the daemon names it", ({ url }) => {
    expect(releaseLink(url)).toBe(url);
  });

  test.each([
    { name: "a plain http address", url: "http://example.com/x" },
    { name: "a javascript address", url: "javascript:alert(1)" },
    { name: "a data address", url: "data:text/html,<p>x</p>" },
    { name: "an address with a user name", url: "https://user@example.com/x" },
    { name: "an address with a user name and a password", url: "https://user:pass@example.com/x" },
    { name: "an empty value", url: "" },
    { name: "a value that is not an address", url: "not an address" },
    { name: "an address with a space in it", url: "https://example.com/a b" },
    { name: "a missing value", url: undefined },
  ])("gives no link for $name", ({ url }) => {
    expect(releaseLink(url)).toBeNull();
  });
});
