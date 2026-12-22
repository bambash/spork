import { renderHook, waitFor } from "@testing-library/react";
import { createElement, type ReactNode } from "react";
import { afterEach, describe, expect, test } from "vitest";

import { ApiProvider } from "../../api/provider";
import type { FitListResponse, Model } from "../../api/types.gen";
import { table, translate, type StringKey } from "../../strings";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon } from "../../test/fakeDaemon";
import {
  basisWord,
  basisWords,
  isKnownLimit,
  labelsOf,
  labelWord,
  labelWords,
  limitNameWords,
  limitSentence,
  limitWords,
  optionsKeyOf,
  planWords,
  planWord,
  reasonSentence,
  reasonWords,
  sourceWords,
  statusWords,
  stepSentence,
  stepWords,
  termWords,
  uncheckedEngines,
  unavailableSentence,
  useFitList,
  unavailableWords,
  type WordMap,
} from "./fit";

// The generated types, as text: every constant of the wire, with its type.
const generated = import.meta.glob<string>("../../api/types.gen.ts", {
  query: "?raw",
  import: "default",
  eager: true,
});
const wire = Object.values(generated)[0] ?? "";
const constants = [...wire.matchAll(/export const (Fit\w+): (Fit\w+) = "([^"]*)";/g)].map((match) => ({
  name: match[1] ?? "",
  type: match[2] ?? "",
  value: match[3] ?? "",
}));

// The map of the words of each type of the wire.
const families: Readonly<Record<string, WordMap>> = {
  FitLabel: labelWords,
  FitStatus: statusWords,
  FitLimitCode: limitNameWords,
  FitSource: sourceWords,
  FitTermCode: termWords,
  FitReason: reasonWords,
  FitNextStep: stepWords,
  FitUnavailable: unavailableWords,
  FitBasis: basisWords,
  FitPlanUse: planWords,
};

// The five limits that the page names, and their two statuses.
const limits = ["gpu_memory", "windows_ram", "locked_ram", "commit_limit", "disk"] as const;

const t = (key: StringKey, vars?: Record<string, string | number>): string => translate(key, false, vars);
const has = (map: object, key: string): boolean => Object.prototype.hasOwnProperty.call(map, key);

describe("the words of the wire", () => {
  test("the generated types have constants to check", () => {
    expect(constants.length).toBeGreaterThan(60);
  });

  test.each(constants)("$type $name has words", ({ type, value }) => {
    const map = families[type];
    expect(map, `a map of words for ${type}`).toBeDefined();
    expect(has(map ?? {}, value), `${type} ${value} has a key`).toBe(true);
    const key = map?.[value] ?? "";
    expect(key in table, `${key} is in the string table`).toBe(true);
    expect(t(key as StringKey).trim()).not.toBe("");
  });

  test.each(limits.flatMap((code) => (["over", "tight"] as const).map((status) => [code, status] as const)))(
    "the limit %s has a sentence when %s",
    (code, status) => {
      const key = limitWords[code]?.[status] ?? "";
      expect(key in table).toBe(true);
    },
  );

  test("the two codes that only name a context have a name", () => {
    expect(has(limitNameWords, "model_context")).toBe(true);
    expect(has(limitNameWords, "settings_context")).toBe(true);
  });
});

describe("the words of a code", () => {
  test("a label reads as its words", () => {
    expect(labelWord(t, "fits")).toBe("Fits");
    expect(labelWord(t, "streams_from_disk")).toBe("Streams from disk");
    expect(labelWord(t, "tight")).toBe("Tight");
    expect(labelWord(t, "will_not_fit")).toBe("Will not fit");
  });

  test("a code the page does not know shows the fallback and never the code", () => {
    expect(labelWord(t, "mystery_fit")).toBe("Not known");
    expect(reasonSentence(t, "mystery_reason")).toBe(t("serve.fit.unknown.line"));
    expect(unavailableSentence(t, "mystery_state")).toBe(t("serve.fit.unknown.line"));
    expect(stepSentence(t, "mystery_step", null)).toBe(t("serve.fit.unknown.line"));
    expect(limitSentence(t, "gpu_memory", "pass")).toBe(t("serve.fit.unknown.line"));
    expect(limitSentence(t, "mystery_limit", "over")).toBe(t("serve.fit.unknown.line"));
    expect(isKnownLimit("gpu_memory")).toBe(true);
    expect(isKnownLimit("mystery_limit")).toBe(false);
    expect(basisWord(t, "mystery_basis")).toBeNull();
    expect(planWord(t, "mystery_plan")).toBe(t("serve.fit.unknown.line"));
    for (const text of [
      labelWord(t, "mystery_fit"),
      reasonSentence(t, "mystery_reason"),
      unavailableSentence(t, "mystery_state"),
    ]) {
      expect(text).not.toContain("mystery");
    }
  });

  test("the next step fills in the tokens of the shorter context", () => {
    expect(stepSentence(t, "shorter_context", 4096)).toBe("Set the context to 4,096 tokens or fewer.");
  });

  test("the shorter context without tokens shows the fallback", () => {
    expect(stepSentence(t, "shorter_context", null)).toBe(t("serve.fit.unknown.line"));
  });

  test("a limit reads its sentence by status", () => {
    expect(limitSentence(t, "gpu_memory", "tight")).toBe("The GPU memory is nearly full with these settings.");
    expect(limitSentence(t, "disk", "over")).toBe("The disk does not have enough free space.");
  });
});

describe("the labels of the list", () => {
  test("a model with no label is absent", () => {
    const list: FitListResponse = {
      models: [
        { model: "a", label: "fits", unavailable: null },
        { model: "b", label: null, unavailable: "machine_settling" },
      ],
      truncated: false,
      basis: null,
    };
    expect([...labelsOf(list).entries()]).toEqual([["a", "fits"]]);
    expect(labelsOf(undefined).size).toBe(0);
  });
});

describe("the options that the page sends", () => {
  test("nothing is sent while the form holds no readable value", () => {
    expect(optionsKeyOf(null, true)).toBeNull();
  });

  test("an unchanged form sends the start rule, as an empty object", () => {
    expect(optionsKeyOf({ context: 8192 }, false)).toBe("{}");
  });

  test("a changed form sends its values", () => {
    expect(optionsKeyOf({ context: 4096 }, true)).toBe('{"context":4096}');
  });
});

describe("the engines whose copy is not kept", () => {
  const model = (id: string, engine: string): Model => ({
    id,
    name: id,
    engine,
    format: "gguf",
    size_bytes: 1,
    context_length: 1,
    vision: false,
    demo: false,
    path: "",
  });

  test("an engine with every model unchecked gets one read, of its first model", () => {
    const models = [model("a1", "basalt"), model("a2", "basalt"), model("l1", "llamacpp")];
    const list: FitListResponse = {
      models: [
        { model: "a1", label: null, unavailable: "engine_not_checked" },
        { model: "a2", label: null, unavailable: "engine_not_checked" },
        { model: "l1", label: "fits", unavailable: null },
      ],
      truncated: false,
      basis: null,
    };
    expect([...uncheckedEngines(models, list).entries()]).toEqual([["basalt", "a1"]]);
  });

  test("an engine with one checked model gets no read", () => {
    const models = [model("a1", "basalt"), model("a2", "basalt")];
    const list: FitListResponse = {
      models: [
        { model: "a1", label: null, unavailable: "engine_not_checked" },
        { model: "a2", label: "tight", unavailable: null },
      ],
      truncated: false,
      basis: null,
    };
    expect(uncheckedEngines(models, list).size).toBe(0);
  });
});

describe("the list of labels while a load runs", () => {
  let current: TestApi | null = null;

  afterEach(() => {
    current?.api.stop();
    current = null;
  });

  /** A list with one label for the model. Invented values. */
  function listOf(label: string): FitListResponse {
    return { models: [{ model: "heron-7b-q4-k-m", label, unavailable: null }], truncated: false, basis: "current" };
  }

  test("a list read after a busy state shows the new answer, not the first one", async () => {
    const daemon = new FakeDaemon();
    daemon.fitList = listOf("fits");
    current = await signedInApi(daemon);
    const api = current.api;
    const wrapper = ({ children }: { readonly children: ReactNode }) => createElement(ApiProvider, { api, children });
    const models = ["heron-7b-q4-k-m"];
    const { result, rerender } = renderHook(({ busy }: { busy: boolean }) => useFitList(models, busy), {
      initialProps: { busy: false },
      wrapper,
    });
    await waitFor(() => expect(result.current.data?.models[0]?.label).toBe("fits"));

    daemon.fitList = listOf("tight");
    rerender({ busy: true });
    await waitFor(() => expect(result.current.data?.models[0]?.label).toBe("tight"));

    // The state returns to not busy: the list is read again, so the new answer shows, not the first one.
    daemon.fitList = listOf("will_not_fit");
    rerender({ busy: false });
    await waitFor(() => expect(result.current.data?.models[0]?.label).toBe("will_not_fit"));
  });
});
