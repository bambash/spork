import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { translate, type Translate } from "../../strings";
import {
  addressesMessage,
  hostOfMode,
  controlFieldOf,
  isLocalRefusal,
  modeOfHost,
  passwordProblem,
  removesOpenAddress,
  sameAddresses,
  splitAddresses,
} from "./workbench";

const t: Translate = (key, vars) => translate(key, true, vars);

describe("splitAddresses", () => {
  test("splits at commas and white space, trims, and leaves out empty entries", () => {
    expect(splitAddresses(" 192.168.1.20, 10.0.0.5 ,,\t172.16.0.9\n")).toEqual(["192.168.1.20", "10.0.0.5", "172.16.0.9"]);
  });

  test("gives no entry for an empty or blank text", () => {
    expect(splitAddresses("")).toEqual([]);
    expect(splitAddresses(" , ")).toEqual([]);
  });

  test("keeps an entry the page cannot judge, for the daemon to refuse", () => {
    expect(splitAddresses("pc.example")).toEqual(["pc.example"]);
  });
});

describe("sameAddresses", () => {
  test("compares the entries in order", () => {
    expect(sameAddresses(["192.168.1.20"], ["192.168.1.20"])).toBe(true);
    expect(sameAddresses([], [])).toBe(true);
    expect(sameAddresses(["10.0.0.5", "192.168.1.20"], ["192.168.1.20", "10.0.0.5"])).toBe(false);
    expect(sameAddresses([], ["192.168.1.20"])).toBe(false);
  });
});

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

  test("name the field of a refusal of the further addresses", () => {
    const list = new ApiError(400, "invalid_address", "Entry 1 of network.addresses is refused.", { field: "addresses" });
    expect(controlFieldOf(list)).toBe("addresses");
  });

  test("tell a refusal of a session from another device", () => {
    expect(isLocalRefusal(new ApiError(403, "local_session_required", "Only on this machine.", {}))).toBe(true);
    expect(isLocalRefusal(new ApiError(401, "unauthorized", "No sign-in.", {}))).toBe(false);
    expect(isLocalRefusal(new Error("plain"))).toBe(false);
    expect(isLocalRefusal(null)).toBe(false);
  });

  test("addressesMessage gives the name of the field in the place of network.addresses", () => {
    expect(addressesMessage(t, "Entry 1 of network.addresses is not an address.")).toBe(
      'Entry 1 of "Other addresses of this machine" is not an address.',
    );
    expect(addressesMessage(t, "The port is not a number.")).toBe("The port is not a number.");
  });

  test("removesOpenAddress reports a save that takes away the address of the page", () => {
    const saved = ["192.168.1.20"];
    expect(removesOpenAddress(saved, null, "192.168.1.20")).toBe(false);
    expect(removesOpenAddress(saved, "10.0.0.5", "192.168.1.20")).toBe(true);
    expect(removesOpenAddress(saved, "192.168.1.20", "192.168.1.20")).toBe(false);
    expect(removesOpenAddress(saved, "", "192.168.1.20")).toBe(true);
    expect(removesOpenAddress([], "10.0.0.5", "192.168.1.20")).toBe(false);
  });
});
