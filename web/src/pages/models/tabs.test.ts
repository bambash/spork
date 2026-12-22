import { describe, expect, test } from "vitest";

import { tabAddress } from "./tabs";

describe("tabAddress", () => {
  test("sets the names on the path of the tab", () => {
    expect(tabAddress("engines", "", { engine: "llamacpp", version: "0.10.0" })).toBe(
      "/models/engines?engine=llamacpp&version=0.10.0",
    );
  });

  test("removes a name, and gives no question mark when no name is left", () => {
    expect(tabAddress("engines", "?engine=llamacpp&version=0.10.0", { engine: null, version: null })).toBe(
      "/models/engines",
    );
    expect(tabAddress("discover", "repo=owner/model", { repo: null })).toBe("/models/discover");
  });

  test("keeps the other names, such as the theme", () => {
    expect(tabAddress("discover", "theme=linen", { repo: "owner/model" })).toBe(
      "/models/discover?theme=linen&repo=owner/model",
    );
    expect(tabAddress("engines", "theme=linen&engine=vllm", { engine: null })).toBe("/models/engines?theme=linen");
  });

  test("leaves a slash and a dot readable in a repo name", () => {
    expect(tabAddress("discover", "", { repo: "owner/model.v1-2" })).toBe("/models/discover?repo=owner/model.v1-2");
  });
});
