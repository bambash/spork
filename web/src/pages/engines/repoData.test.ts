import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import type { EngineRepository } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { blockedKey, fieldErrorOf, hasNoRepository, isDefaultRepository, trustLabel, trustTextKey } from "./repoData";

const t: Translate = (key, vars) => translate(key, true, vars);

/** The repository of Basalt with invented values. */
function repoOf(extra: Partial<EngineRepository> = {}): EngineRepository {
  return {
    channels: [],
    engine: "basalt",
    saved: "",
    default: "example/basalt",
    effective: "example/basalt",
    url: "",
    trust: "verified",
    has_channel: true,
    problem: "",
    can_change: true,
    ...extra,
  };
}

describe("trustLabel and trustTextKey", () => {
  test.each([
    ["verified", "engines.repo.trust.verified", "good", "engines.repo.trust.verified.text"],
    ["accepted", "engines.repo.trust.accepted", "caution", "engines.repo.trust.accepted.text"],
    ["not_accepted", "engines.repo.trust.notAccepted", "neutral", "engines.repo.trust.notAccepted.text"],
    ["a_new_state", "engines.repo.trust.notAccepted", "neutral", "engines.repo.trust.notAccepted.text"],
  ])("%s", (trust, key, tone, textKey) => {
    expect(trustLabel(trust)).toEqual({ key, tone });
    expect(trustTextKey(trust)).toBe(textKey);
  });
});

describe("blockedKey", () => {
  test.each([
    ["no_archive", "engines.release.blocked.noArchive"],
    ["no_checksum", "engines.release.blocked.noChecksum"],
    ["not_accepted", "engines.release.blocked.notAccepted"],
    ["", "engines.release.blocked.other"],
  ])("%s", (blocked, key) => {
    expect(blockedKey(blocked)).toBe(key);
  });
});

describe("isDefaultRepository", () => {
  test("is true for the default, in any case", () => {
    expect(isDefaultRepository(repoOf())).toBe(true);
    expect(isDefaultRepository(repoOf({ effective: "Example/Basalt" }))).toBe(true);
  });

  test("is false for a fork and for a repository that Spork cannot follow", () => {
    expect(isDefaultRepository(repoOf({ saved: "someone/basalt-fork", effective: "someone/basalt-fork" }))).toBe(false);
    expect(isDefaultRepository(repoOf({ effective: "", problem: "Invented problem." }))).toBe(false);
  });
});

describe("hasNoRepository", () => {
  test("is true only for engine_channel_not_found", () => {
    expect(hasNoRepository(new ApiError(404, "engine_channel_not_found", "No repository.", {}))).toBe(true);
    expect(hasNoRepository(new ApiError(409, "engine_repo_invalid", "Invented.", {}))).toBe(false);
    expect(hasNoRepository(new Error("plain"))).toBe(false);
  });
});

describe("fieldErrorOf", () => {
  test("gives the words of the workbench for an address that is not HTTPS", () => {
    const error = new ApiError(400, "repo_not_https", "Invented message.", { field: "repo" });
    expect(fieldErrorOf(t, error)).toBe(
      "Spork reads a repository over HTTPS only. Write an address that starts with https, or owner/name for GitHub.",
    );
  });

  test("gives the daemon's message for another refusal of the field", () => {
    const error = new ApiError(400, "repo_invalid", "Spork cannot follow this repository. It is empty.", { field: "repo" });
    expect(fieldErrorOf(t, error)).toBe("Spork cannot follow this repository. It is empty.");
  });

  test("gives nothing for a refusal that is not about the field", () => {
    expect(fieldErrorOf(t, new ApiError(500, "file_unwritable", "Invented.", {}))).toBeUndefined();
    expect(fieldErrorOf(t, new Error("plain"))).toBeUndefined();
  });
});
