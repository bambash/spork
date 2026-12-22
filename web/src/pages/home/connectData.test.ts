import { describe, expect, test } from "vitest";

import { clientAddress } from "./connectData";

const LOOPBACK_URL = "http://127.0.0.1:7777/v1";
const LAN_URL = "http://192.0.2.10:7777/v1";

describe("clientAddress", () => {
  test("gives nothing when the gateway listens on no address", () => {
    expect(clientAddress([], "127.0.0.1")).toBeNull();
  });

  test("shows the loopback address on a page opened on this machine", () => {
    expect(clientAddress([LOOPBACK_URL, LAN_URL], "127.0.0.1")).toEqual({ url: LOOPBACK_URL, machineOnly: false });
  });

  test("shows the address whose host is the host of the page", () => {
    expect(clientAddress([LOOPBACK_URL, LAN_URL], "192.0.2.10")).toEqual({ url: LAN_URL, machineOnly: false });
  });

  test("says the address works on this machine only, from another device", () => {
    expect(clientAddress([LOOPBACK_URL], "192.0.2.20")).toEqual({ url: LOOPBACK_URL, machineOnly: true });
  });

  test("does not call localhost machine only", () => {
    expect(clientAddress([LOOPBACK_URL], "localhost")).toEqual({ url: LOOPBACK_URL, machineOnly: false });
  });
});
