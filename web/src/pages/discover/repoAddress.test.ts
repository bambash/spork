import { describe, expect, test } from "vitest";

import { FROM_RESULTS, isFromResults, isRepoID, repoOf } from "./repoAddress";

describe("repoOf", () => {
  test.each([
    ["", null],
    ["theme=linen", null],
    ["repo=", null],
    ["repo=%20%20", null],
    ["repo=%20mapleworks/heron%20", "mapleworks/heron"],
    ["repo=mapleworks/heron-7b.gguf", "mapleworks/heron-7b.gguf"],
    ["repo=a%2Fb-1.5", "a/b-1.5"],
  ])("reads %j as %j", (search, repo) => {
    expect(repoOf(search)).toBe(repo);
  });
});

describe("isFromResults", () => {
  test("is true only for the state of a repo opened from the results", () => {
    expect(isFromResults(FROM_RESULTS)).toBe(true);
    expect(isFromResults({ from: "results" })).toBe(true);
    expect(isFromResults(null)).toBe(false);
    expect(isFromResults("results")).toBe(false);
    expect(isFromResults({ from: "bookmark" })).toBe(false);
    expect(isFromResults({ other: 1 })).toBe(false);
  });
});

describe("isRepoID", () => {
  test.each([
    "mapleworks/heron-7b.gguf",
    "a/b",
    "A_1/b_2",
    `a/${"b".repeat(94)}`,
  ])("reads %j as a repo ID", (text) => {
    expect(isRepoID(text)).toBe(true);
  });

  test.each([
    "",
    "heron",
    "a/b/c",
    "/b",
    "a/",
    "a sentence",
    "../x",
    "a/..",
    "-a/b",
    "a/b.",
    "a--b/c",
    "a/b..c",
    "a/b?c",
    "a/b%20c",
    `a/${"b".repeat(95)}`,
  ])("reads %j as not a repo ID", (text) => {
    expect(isRepoID(text)).toBe(false);
  });
});
