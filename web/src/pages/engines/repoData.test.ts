import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { EngineChecksumForge, EngineChecksumPublisher, EngineChecksumSigned, type EngineRelease, type EngineRepository } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import {
  blockedKey,
  checksumKey,
  chosenSource,
  fieldErrorOf,
  notInstalledHere,
  offersReleases,
  hasNoRepository,
  isDefaultRepository,
  sourceChoiceLabel,
  sourceNameKey,
  trustLabel,
  trustTextKey,
  unavailableKey,
} from "./repoData";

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

describe("the builds of llama.cpp", () => {
  test("maps each source to its label", () => {
    expect(sourceChoiceLabel(t, { id: "upstream", repository: "ggml-org/llama.cpp" })).toBe("Upstream: ggml-org/llama.cpp");
    expect(sourceChoiceLabel(t, { id: "unsloth", repository: "unslothai/llama.cpp" })).toBe("Unsloth: unslothai/llama.cpp");
    expect(sourceChoiceLabel(t, { id: "other", repository: "someone/fork" })).toBe("someone/fork");
    expect(sourceNameKey("upstream")).toBe("engines.source.upstream");
    expect(sourceNameKey("unsloth")).toBe("engines.source.unsloth");
    expect(sourceNameKey("")).toBeUndefined();
  });

  test("marks the build whose repository the form names, and no build for another repository", () => {
    const repo = repoOf({
      default: "ggml-org/llama.cpp",
      channels: [
        { id: "upstream", repository: "ggml-org/llama.cpp" },
        { id: "unsloth", repository: "unslothai/llama.cpp" },
      ],
    });
    expect(chosenSource(repo, "")).toBe("upstream");
    expect(chosenSource(repo, "  UnslothAI/llama.cpp ")).toBe("unsloth");
    expect(chosenSource(repo, "unslothai/llama.cpp")).toBe("unsloth");
    expect(chosenSource(repo, "someone/fork")).toBe("");
    expect(chosenSource({ ...repo, problem: "Spork cannot follow it." }, "")).toBe("");
  });

  test("maps each checksum label to its sentence and names no other label", () => {
    expect(checksumKey(EngineChecksumForge)).toBe("engines.release.checksum.forgeDigest");
    expect(checksumKey(EngineChecksumPublisher)).toBe("engines.release.checksum.publisher");
    expect(checksumKey(EngineChecksumSigned)).toBeUndefined();
    expect(checksumKey("")).toBeUndefined();
  });

  test("gives the no-checksum reason for a release with an empty checksum label", () => {
    const release: EngineRelease = {
      checksum: "", version: "1.0.0", tag: "v1.0.0", published_at: null, prerelease: false, notes: "",
      notes_cut: false, signed: false, archive_bytes: 1, installed: false, newer: false, verified: false,
      installable: true, blocked: "",
    };
    expect(unavailableKey(release)).toBe("engines.release.blocked.noChecksum");
    expect(unavailableKey({ ...release, checksum: EngineChecksumForge, installable: false })).toBe("engines.release.blocked.other");
    expect(unavailableKey({ ...release, installable: false, blocked: "no_archive" })).toBe("engines.release.blocked.noArchive");
  });
});

describe("offersReleases", () => {
  test("the channel is offered only without a repository problem", () => {
    expect(offersReleases(repoOf({ has_channel: true, problem: "" }))).toBe(true);
    expect(offersReleases(repoOf({ has_channel: true, problem: "The config file names a repository that cannot be followed." }))).toBe(false);
    expect(offersReleases(repoOf({ has_channel: false, problem: "" }))).toBe(false);
  });

  test("offers nothing before the repository is read", () => {
    expect(offersReleases(undefined)).toBe(false);
  });
});

describe("notInstalledHere", () => {
  test("is false before the repository is read, so an unread answer is never a refusal", () => {
    expect(notInstalledHere(undefined)).toBe(false);
  });

  test("is false when the daemon has a channel for the engine", () => {
    expect(notInstalledHere(repoOf({ has_channel: true }))).toBe(false);
  });

  test("is true when the daemon has no channel for the engine", () => {
    expect(notInstalledHere(repoOf({ has_channel: false }))).toBe(true);
  });
});
