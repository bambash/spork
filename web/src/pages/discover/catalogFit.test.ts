import { describe, expect, test } from "vitest";

import type { Engine, EngineInstallation, Instance } from "../../api/types.gen";
import { fakeEngine, fakeInstance } from "../../test/fakeDaemon";
import { fitKey } from "./catalogFit";

/** Two copies of the fake engine. Invented values. */
const COPY_A: EngineInstallation = {
  id: "c-a", folder: "/engines/sample-a", program: "/engines/sample-a/sample", version: "1.0.0",
  adopted: true, health: "ok", problems: [], default: true,
  added_at: "2026-01-01T00:00:00Z", checked_at: "2026-01-01T00:00:00Z",
};
const COPY_B: EngineInstallation = {
  ...COPY_A, id: "c-b", folder: "/engines/sample-b", program: "/engines/sample-b/sample", version: "1.1.0", default: false,
};

/** The fake engine, which works, with these copies. */
function engineWith(...installations: EngineInstallation[]): Engine {
  return { ...fakeEngine, installations };
}

const ACTIVE = fakeInstance({ id: "i-a", state: "ready" });
const ANOTHER_ACTIVE = fakeInstance({ id: "i-c", state: "ready" });
const STOPPED = fakeInstance({ id: "i-b", state: "stopped" });

/** The key of the state that the other cases change one part of. */
const BASE: string = fitKey([ACTIVE], [engineWith(COPY_A)]);

describe("fitKey", () => {
  test.each<[string, Instance[], Engine[]]>([
    ["a copy is added", [ACTIVE], [engineWith(COPY_A, COPY_B)]],
    ["a copy is removed", [ACTIVE], [engineWith()]],
    [
      "the default copy moves",
      [ACTIVE],
      [engineWith({ ...COPY_A, default: false }, { ...COPY_B, default: true })],
    ],
    ["the version of a copy changes", [ACTIVE], [engineWith({ ...COPY_A, version: "1.1.0" })]],
    ["the health of a copy changes", [ACTIVE], [engineWith({ ...COPY_A, health: "degraded" })]],
    ["a copy is checked again", [ACTIVE], [engineWith({ ...COPY_A, checked_at: "2026-01-01T00:10:00Z" })]],
    ["the state of an engine changes", [ACTIVE], [{ ...engineWith(COPY_A), state: "failed" }]],
    ["an active instance is added", [ACTIVE, ANOTHER_ACTIVE], [engineWith(COPY_A)]],
  ])("changes when %s", (_name, instances, engines) => {
    expect(fitKey(instances, engines)).not.toBe(BASE);
  });

  test.each<[string, Instance[], Engine[]]>([
    ["equal engines in new objects", [ACTIVE], structuredClone([engineWith(COPY_A)])],
    ["a changed problem text", [ACTIVE], [{ ...engineWith(COPY_A), problem: "Invented problem." }]],
    ["a stopped instance is added", [ACTIVE, STOPPED], [engineWith(COPY_A)]],
  ])("stays the same for %s", (_name, instances, engines) => {
    expect(fitKey(instances, engines)).toBe(BASE);
  });
});
