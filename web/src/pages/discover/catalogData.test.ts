import { describe, expect, test } from "vitest";

import { translate, type Translate } from "../../strings";
import { fakeCatalog, fakeDownload } from "../../test/fakeDaemon";
import {
  catalogRequest,
  formatText,
  measuredOnText,
  sourceText,
  tokensText,
  variantTitle,
} from "./catalogData";
import { requestInList } from "./downloadData";

const literal: Translate = (key, vars) => translate(key, true, vars);

/** Returns a variant of the fake catalog by its place. */
function variantAt(index: number) {
  const variant = fakeCatalog.families[0]?.variants[index];
  if (!variant) {
    throw new Error(`the fake catalog has no variant ${index}`);
  }
  return variant;
}

describe("the text of the catalog", () => {
  test("names a format in the words of the Hub search", () => {
    expect(formatText(literal, "basalt_pack")).toBe("Pack");
    expect(formatText(literal, "gguf")).toBe("GGUF");
    expect(formatText(literal, "safetensors")).toBe("Safetensors");
    expect(formatText(literal, "onnx")).toBe("onnx");
  });

  test("titles a variant by its quantisation and its format", () => {
    expect(variantTitle(literal, variantAt(0))).toBe("Q4_K_M, GGUF");
    expect(variantTitle(literal, variantAt(1))).toBe("NVFP4, Pack");
    expect(variantTitle(literal, { ...variantAt(0), quant: "" })).toBe("GGUF");
  });

  test("shows one speed, a range, and a speed that is missing", () => {
    expect(tokensText(literal, { workload: "prose", tokens_per_second: 1234.56, tokens_per_second_high: 0 })).toBe("1,234.6");
    expect(tokensText(literal, { workload: "prompt", tokens_per_second: 1500, tokens_per_second_high: 1800 })).toBe(
      "1,500 to 1,800",
    );
    expect(tokensText(literal, { workload: "prompt", tokens_per_second: 900, tokens_per_second_high: 900 })).toBe("900");
    expect(tokensText(literal, undefined)).toBe("No reading yet");
    expect(tokensText(literal, { workload: "prose", tokens_per_second: Number.NaN, tokens_per_second_high: 0 })).toBe(
      "No reading yet",
    );
  });

  test("names the source of a claim: a field note, or another source", () => {
    expect(sourceText(literal, { field_note: "FN-7", source: "" })).toBe("Source: FN-7");
    expect(sourceText(literal, { field_note: "", source: "Bench log" })).toBe("Source: Bench log");
  });

  test("names the machine and the engine of a measurement", () => {
    const [measured] = variantAt(0).measurements;
    const [unversioned] = variantAt(1).measurements;
    if (!measured || !unversioned) {
      throw new Error("the fake catalog has no measurement");
    }
    expect(measuredOnText(literal, measured)).toBe("Testbook 14, llamacpp b1234");
    expect(measuredOnText(literal, unversioned)).toBe("Testbook 14, basalt, version not recorded");
  });

  test("a header starts with a capital, and a product name keeps its letters", () => {
    const [measured] = variantAt(0).measurements;
    if (!measured) {
      throw new Error("the fake catalog has no measurement");
    }
    const named = (device: string) => measuredOnText(literal, { ...measured, device });
    expect(named("a WSL2 machine with an RTX 5080")).toBe("A WSL2 machine with an RTX 5080, llamacpp b1234");
    expect(named("an example box")).toBe("An example box, llamacpp b1234");
    expect(named("iBox 3")).toBe("iBox 3, llamacpp b1234");
    expect(named("arc box")).toBe("arc box, llamacpp b1234");
  });
});

describe("the download of a catalog variant", () => {
  const source = variantAt(0).download;
  if (!source) {
    throw new Error("the first fake variant has no download source");
  }
  const request = catalogRequest(source);

  test("asks for the repo, the commit and the choice of the source", () => {
    expect(request).toEqual({ repo: source.repo, revision: source.revision, choice: source.choice });
  });

  test("is in the list while a download of it waits, and not once it is done", () => {
    const waiting = fakeDownload({ repo: source.repo.toUpperCase(), commit: source.revision, choice: source.choice });
    expect(requestInList({ downloads: [waiting] }, request)).toBe(true);
    expect(requestInList({ downloads: [{ ...waiting, state: "done" }] }, request)).toBe(false);
    expect(requestInList({ downloads: [{ ...waiting, choice: "gguf:other.gguf" }] }, request)).toBe(false);
    expect(requestInList(undefined, request)).toBe(false);
  });
});
