import { describe, expect, test } from "vitest";

import { translate, type StringVars, type Translate } from "../strings";
import { fakeNotification } from "../test/fakeDaemon";
import { engineAddressOf } from "../pages/engines/engineAddress";
import { actionViewOf, targetPath, textOf } from "./kinds";

const t: Translate = (key, vars?: StringVars) => translate(key, false, vars);

describe("textOf", () => {
  test.each([
    {
      name: "a load that failed",
      kind: "load_failed",
      params: { model_name: "Mirepoix 9B", class: "crash" },
      title: "Mirepoix 9B did not load",
      body: "The Models page has the cause and the next step.",
    },
    {
      name: "an engine that failed during a request",
      kind: "engine_fault",
      params: { model_name: "Mirepoix 9B" },
      title: "The engine of Mirepoix 9B failed during a request",
      body: "The Models page shows the state of the model. The engine log has the details.",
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
      body: "The Discover tab of the Models page has the reason. Retry goes on from where it stopped.",
    },
    {
      name: "a conversion that finished",
      kind: "prep_finished",
      params: { output: "Example-27B-NVFP4" },
      title: "Prep finished: Example-27B-NVFP4",
      body: "The pack is in the library now.",
    },
    {
      name: "a conversion that failed with a reason",
      kind: "prep_failed",
      params: { source: "Example-27B-NVFP4", code: "converter_failed", message: "The converter stopped with an error." },
      title: "The prep of Example-27B-NVFP4 failed",
      body: "Reason: The converter stopped with an error.",
    },
    {
      name: "a conversion that failed with no reason",
      kind: "prep_failed",
      params: { source: "Example-27B-NVFP4", code: "converter_failed", message: "" },
      title: "The prep of Example-27B-NVFP4 failed",
      body: "The Prep section of the Models page has the details.",
    },
    {
      name: "a conversion whose pack did not pass verification",
      kind: "prep_failed",
      params: { source: "Example-27B-NVFP4", code: "verify_failed", message: "" },
      title: "The prep of Example-27B-NVFP4 failed",
      body: "The conversion made no pack that passed verification, so Spork did not add one to the library.",
    },
    {
      name: "a conversion that stopped when Spork stopped",
      kind: "prep_interrupted",
      params: { source: "Example-27B-NVFP4" },
      title: "The prep of Example-27B-NVFP4 stopped when Spork stopped",
      body: "The source files did not change. Start prep again on the Models page.",
    },
  ])("writes the words of $name from its parameters", ({ kind, params, title, body }) => {
    const text = textOf(t, fakeNotification({ kind, params }));
    expect(text).toEqual({ title, body, known: true });
  });

  test("gives a load that ran out of memory the same body as any other class", () => {
    const memory = textOf(t, fakeNotification({ params: { model_name: "Mirepoix 9B", class: "out_of_memory" } }));
    const crash = textOf(t, fakeNotification({ params: { model_name: "Mirepoix 9B", class: "crash" } }));
    expect(memory.body).toBe("The Models page has the cause and the next step.");
    expect(memory.body).toBe(crash.body);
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
    { kind: "load_failed", target: "serve", path: "/models" },
    { kind: "engine_fault", target: "serve", path: "/models" },
    { kind: "download_finished", target: "models", path: "/models" },
    { kind: "download_failed", target: "discover", path: "/models/discover" },
    { kind: "prep_finished", target: "models", path: "/models" },
    { kind: "prep_failed", target: "models", path: "/models#prep" },
    { kind: "prep_interrupted", target: "models", path: "/models#prep" },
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

describe("the workbench certificate notices", () => {
  test.each([
    {
      name: "the first authority of Spork",
      kind: "workbench_https",
      title: "The workbench uses HTTPS on the network",
      body: "Other devices now open the workbench at an https address. The fingerprint of the certificate authority of Spork is CC:CC. See the Certificate card on the Settings page.",
    },
    {
      name: "an authority that was made again",
      kind: "workbench_https_replaced",
      title: "The certificate authority of Spork is new",
      body: "Devices that trusted the old authority must trust the new one. The fingerprint of the new authority is CC:CC. See the Certificate card on the Settings page.",
    },
  ])("writes $name with its fingerprint as text", ({ kind, title, body }) => {
    const entry = fakeNotification({ kind, target: "", params: { fingerprint: "CC:CC" } });
    expect(textOf(t, entry)).toEqual({ title, body, known: true });
  });

  test("leads nowhere and offers no action", () => {
    for (const kind of ["workbench_https", "workbench_https_replaced"]) {
      const entry = fakeNotification({ kind, target: "", action: "", params: { fingerprint: "CC:CC" } });
      expect(targetPath(entry)).toBeNull();
      expect(actionViewOf(entry)).toBeNull();
    }
  });

  test("keeps the words of a failed start of HTTPS", () => {
    const entry = fakeNotification({ kind: "https_failed", target: "", params: {} });
    expect(textOf(t, entry)).toEqual({
      title: "The workbench cannot use HTTPS on the network",
      body: "Devices on the network cannot reach the workbench until Spork can start HTTPS. This machine still reaches the workbench. The log of Spork in the logs folder has the reason.",
      known: true,
    });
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
    expect(targetPath(entry)).toBe("/models/engines?engine=basalt&version=0.10.0");
    // The Engines tab reads the query of the link: the link and the tab must name the same engine and version.
    expect(engineAddressOf(targetPath(entry)!.split("?")[1]!)).toEqual({ engine: "basalt", version: "0.10.0" });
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
