import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { fieldOf, hostOf, listensBeyond, modeOf, parsePort, toggleEngine } from "./gateway";

describe("gateway settings helpers", () => {
  test("listensBeyond is false for the loopback hosts and true for the others", () => {
    for (const host of ["127.0.0.1", "127.0.0.2", "localhost", "::1"]) {
      expect(listensBeyond(host), host).toBe(false);
    }
    for (const host of ["0.0.0.0", "192.168.1.20"]) {
      expect(listensBeyond(host), host).toBe(true);
    }
  });

  test("modeOf maps a saved host to its choice", () => {
    expect(modeOf("127.0.0.1")).toBe("local");
    expect(modeOf("::1")).toBe("local");
    expect(modeOf("0.0.0.0")).toBe("all");
    expect(modeOf("192.0.2.10")).toBe("address");
  });

  test("hostOf sends the host of the choice, trimmed", () => {
    expect(hostOf("local", "x")).toBe("127.0.0.1");
    expect(hostOf("all", "")).toBe("0.0.0.0");
    expect(hostOf("address", " 192.0.2.10 ")).toBe("192.0.2.10");
  });

  test("parsePort reads a whole number of at most five digits", () => {
    expect(parsePort("7775")).toBe(7775);
    expect(parsePort(" 80 ")).toBe(80);
    expect(parsePort("0")).toBe(0);
    expect(parsePort("")).toBeNull();
    expect(parsePort("7.5")).toBeNull();
    expect(parsePort("abc")).toBeNull();
    expect(parsePort("123456")).toBeNull();
  });

  test("fieldOf names the field of an API error", () => {
    expect(fieldOf(new ApiError(409, "port_in_use", "m", { field: "port" }))).toBe("port");
    expect(fieldOf(new ApiError(400, "invalid_host", "m", { field: "host" }))).toBe("host");
    expect(fieldOf(new ApiError(400, "invalid_host", "m", {}))).toBeNull();
    expect(fieldOf(new Error("x"))).toBeNull();
  });

  test("fieldOf names the list of engines", () => {
    expect(fieldOf(new ApiError(400, "invalid_choice", "m", { field: "on_demand_engines" }))).toBe("engines");
  });

  test("toggleEngine keeps the order of the choices and the engines without a box", () => {
    const choices = [
      { id: "basalt", name: "Basalt" },
      { id: "llamacpp", name: "llama.cpp" },
      { id: "vllm", name: "vLLM" },
    ];
    expect(toggleEngine(["basalt"], choices, "vllm", true)).toEqual(["basalt", "vllm"]);
    expect(toggleEngine(["vllm", "basalt"], choices, "llamacpp", true)).toEqual(["basalt", "llamacpp", "vllm"]);
    expect(toggleEngine(["basalt"], choices, "basalt", false)).toEqual([]);
    expect(toggleEngine(["basalt", "other"], choices.slice(1), "vllm", true)).toEqual(["vllm", "basalt", "other"]);
  });
});
