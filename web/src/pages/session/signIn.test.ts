import { describe, expect, test } from "vitest";

import { isLoopbackHost } from "./signIn";

describe("isLoopbackHost", () => {
  test.each([
    "localhost",
    "localhost:7776",
    "127.0.0.1",
    "127.0.0.1:7776",
    "127.5.6.7",
    "[::1]",
    "[::1]:7776",
  ])("reads %j as loopback", (host) => {
    expect(isLoopbackHost(host)).toBe(true);
  });

  test.each([
    // The check is case sensitive: a browser writes host names in lower case.
    "LOCALHOST",
    "127.1",
    "127.999.1.1",
    "0.0.0.0",
    "127.0.0.1.example.com",
    "localhost.example.com",
    "192.168.1.5:7776",
    "",
    "[::1",
  ])("reads %j as not loopback", (host) => {
    expect(isLoopbackHost(host)).toBe(false);
  });
});
