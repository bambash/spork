import { describe, expect, test } from "vitest";

import type { Engine, EngineInstallation, EngineRelease } from "../../api/types.gen";
import { engineAddressOf, namesOtherVersion } from "./engineAddress";

/** A release with invented values. */
function release(version: string, installed = false): EngineRelease {
  return {
    version, tag: `v${version}`, published_at: null, prerelease: false, notes: "", notes_cut: false, signed: false,
    archive_bytes: 0, checksum: "", installed, newer: false, verified: true, installable: true, blocked: "",
  };
}

/** A copy with invented values. */
function copy(version: string): EngineInstallation {
  return {
    id: "copy-1", folder: "/engines/llama", program: "/engines/llama/llama-server", version, adopted: false,
    health: "ok", problems: [], default: false,
  };
}

/** An engine with invented values. */
function engine(installations: EngineInstallation[] = []): Engine {
  return {
    id: "llamacpp", name: "llama.cpp", formats: ["gguf"], state: "working", folder: "/engines/llama",
    program: "/engines/llama/llama-server", version: "0.12.0", problem: "", installations,
  };
}

describe("engineAddressOf", () => {
  test.each([
    ["", null],
    ["engine=", null],
    ["version=0.10.0", null],
    ["theme=linen", null],
    ["engine=llamacpp", { engine: "llamacpp", version: "" }],
    ["engine=llamacpp&version=0.10.0", { engine: "llamacpp", version: "0.10.0" }],
  ])("reads %j", (search, expected) => {
    expect(engineAddressOf(search)).toEqual(expected);
  });
});

describe("namesOtherVersion", () => {
  const newest = release("0.12.0");
  const older = release("0.10.0");

  test("is false without a version, without a newest release, or for the newest release", () => {
    expect(namesOtherVersion("", engine(), [newest, older], newest)).toBe(false);
    expect(namesOtherVersion("0.10.0", engine(), [older], null)).toBe(false);
    expect(namesOtherVersion("0.12.0", engine(), [newest, older], newest)).toBe(false);
  });

  test("is false for a version that a copy already has", () => {
    expect(namesOtherVersion("0.10.0", engine([copy("0.10.0")]), [newest, older], newest)).toBe(false);
  });

  test("is false for a version whose release is installed", () => {
    expect(namesOtherVersion("0.10.0", engine(), [newest, release("0.10.0", true)], newest)).toBe(false);
  });

  test("is true for an older version that is neither installed nor listed as installed", () => {
    expect(namesOtherVersion("0.10.0", engine(), [newest, older], newest)).toBe(true);
    expect(namesOtherVersion("0.9.1", engine(), [newest, older], newest)).toBe(true);
  });
});
