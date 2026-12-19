import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { hostOfMode, controlFieldOf, isLocalRefusal, modeOfHost, passwordProblem } from "./workbench";

describe("the address choice", () => {
  test("reads 0.0.0.0 as every address and any other host as this machine", () => {
    expect(modeOfHost("0.0.0.0")).toBe("all");
    expect(modeOfHost("127.0.0.1")).toBe("local");
    expect(modeOfHost("127.0.0.2")).toBe("local");
  });

  test("sends the host of each choice", () => {
    expect(hostOfMode("all")).toBe("0.0.0.0");
    expect(hostOfMode("local")).toBe("127.0.0.1");
  });
});

describe("passwordProblem", () => {
  test("refuses fewer than 12 characters", () => {
    expect(passwordProblem("a".repeat(11), "a".repeat(11))).toBe("short");
  });

  test("counts characters, not bytes: 12 two-byte characters are enough", () => {
    expect(passwordProblem("ä".repeat(12), "ä".repeat(12))).toBeNull();
  });

  test("refuses more than 256 bytes", () => {
    expect(passwordProblem("a".repeat(257), "a".repeat(257))).toBe("long");
  });

  test("refuses two different repeats", () => {
    expect(passwordProblem("a".repeat(12), "b".repeat(12))).toBe("mismatch");
  });
});

describe("controlFieldOf and isLocalRefusal", () => {
  test("name the field of a refusal of the address", () => {
    const port = new ApiError(400, "ports_equal", "The ports are equal.", { field: "port" });
    expect(controlFieldOf(port)).toBe("port");
    const host = new ApiError(400, "invalid_host", "The host is not valid.", { field: "host" });
    expect(controlFieldOf(host)).toBe("host");
    expect(controlFieldOf(new Error("plain"))).toBeNull();
    expect(controlFieldOf(null)).toBeNull();
  });

  test("tell a refusal of a session from another device", () => {
    expect(isLocalRefusal(new ApiError(403, "local_session_required", "Only on this machine.", {}))).toBe(true);
    expect(isLocalRefusal(new ApiError(401, "unauthorized", "No sign-in.", {}))).toBe(false);
    expect(isLocalRefusal(new Error("plain"))).toBe(false);
    expect(isLocalRefusal(null)).toBe(false);
  });
});
