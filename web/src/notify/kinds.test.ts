import { describe, expect, test } from "vitest";

import { translate, type StringVars, type Translate } from "../strings";
import { fakeNotification } from "../test/fakeDaemon";
import { actionViewOf, targetPath, textOf } from "./kinds";

const t: Translate = (key, vars?: StringVars) => translate(key, false, vars);

describe("textOf", () => {
  test.each([
    {
      name: "a load that failed",
      kind: "load_failed",
      params: { model_name: "Mirepoix 9B", class: "crash" },
      title: "Mirepoix 9B did not load",
      body: "The engine stopped before the model was ready. The Serve page has the reason and the log.",
    },
    {
      name: "a download that finished",
      kind: "download_finished",
      params: { repo: "example/tern-9b" },
      title: "Download finished: example/tern-9b",
      body: "The model is in the library now.",
    },
    {
      name: "a download that failed",
      kind: "download_failed",
      params: { repo: "example/tern-9b" },
      title: "Download failed: example/tern-9b",
      body: "The Discover page has the reason. Retry goes on from where it stopped.",
    },
  ])("writes the words of $name from its parameters", ({ kind, params, title, body }) => {
    const text = textOf(t, fakeNotification({ kind, params }));
    expect(text).toEqual({ title, body, known: true });
  });

  test("says a load ran out of memory when the class says so", () => {
    const memory = textOf(t, fakeNotification({ params: { model_name: "Mirepoix 9B", class: "out_of_memory" } }));
    expect(memory.body).toBe("The machine ran out of memory before the model was ready. The Serve page has the log.");
    const crash = textOf(t, fakeNotification({ params: { model_name: "Mirepoix 9B", class: "crash" } }));
    expect(crash.body).toBe("The engine stopped before the model was ready. The Serve page has the reason and the log.");
  });

  test("gives an unknown kind the general words and no parameter", () => {
    const entry = fakeNotification({ kind: "from_the_future", params: { x: "<b>" } });
    const text = textOf(t, entry);
    expect(text.title).toBe("Spork has a notice");
    expect(text.known).toBe(false);
    expect(text.title).not.toContain("<b>");
    expect(text.body).not.toContain("<b>");
    expect(targetPath(entry)).toBeNull();
    expect(actionViewOf(entry)).toBeNull();
  });
});

describe("targetPath", () => {
  test.each([
    { kind: "load_failed", target: "serve", path: "/serve" },
    { kind: "download_finished", target: "models", path: "/models" },
    { kind: "download_failed", target: "discover", path: "/discover" },
  ])("leads $kind to its page", ({ kind, target, path }) => {
    expect(targetPath(fakeNotification({ kind, target }))).toBe(path);
  });

  test("gives null for a target that no route has", () => {
    expect(targetPath(fakeNotification({ kind: "load_failed", target: "nowhere" }))).toBeNull();
  });
});

describe("actionViewOf", () => {
  test("knows no action yet", () => {
    expect(actionViewOf(fakeNotification({ action: "a_later_action" }))).toBeNull();
  });
});

describe("the engine update notice", () => {
  test("leads an engine notice to its engine and release", () => {
    const entry = fakeNotification({
      kind: "engine_update",
      target: "engines",
      action: "engine_install",
      params: { engine: "basalt", engine_name: "Basalt", version: "0.10.0", current_version: "0.9.0" },
    });
    expect(targetPath(entry)).toBe("/engines?engine=basalt&version=0.10.0");
  });

  test("knows the engine install action", () => {
    const entry = fakeNotification({
      kind: "engine_update",
      target: "engines",
      action: "engine_install",
      params: { engine: "basalt", engine_name: "Basalt", version: "0.10.0", current_version: "0.9.0" },
    });
    expect(actionViewOf(entry)).not.toBeNull();
  });
});

describe("the Spork release notice", () => {
  test("writes the words of a newer release from its parameters, and leads to the release page", () => {
    const entry = fakeNotification({
      kind: "spork_update",
      severity: "info",
      target: "",
      action: "spork_release",
      params: {
        version: "0.2.0",
        current_version: "0.1.0",
        url: "https://github.com/bambash/spork/releases/tag/v0.2.0",
      },
    });
    expect(textOf(t, entry)).toEqual({
      title: "Spork 0.2.0 is available",
      body: "You have 0.1.0. Spork does not install it for you. The release page has the download, and the install guide has the steps in its section Update Spork.",
      known: true,
    });
    expect(targetPath(entry)).toBeNull();
    expect(actionViewOf(entry)).not.toBeNull();
  });
});
