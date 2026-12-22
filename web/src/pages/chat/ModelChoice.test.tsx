import { describe, expect, test } from "vitest";

import { fakeInstance } from "../../test/fakeDaemon";
import { chooseTarget } from "./ModelChoice";

const alpha = fakeInstance({ id: "i-alpha", state: "ready", served_name: "alpha", model_name: "Alpha 1B" });
const bravo = fakeInstance({ id: "i-bravo", state: "ready", served_name: "bravo", model_name: "Bravo 3B" });
const idle = fakeInstance({ id: "i-idle", state: "stopped", served_name: "idle", model_name: "Idle 7B" });

describe("chooseTarget", () => {
  test("the chosen model wins while it is ready", () => {
    expect(chooseTarget([alpha, bravo], "bravo", "Alpha 1B")?.served_name).toBe("bravo");
  });

  test("a chosen model that is no longer ready gives way to the model of the last reply", () => {
    expect(chooseTarget([alpha, bravo, idle], "idle", "Bravo 3B")?.served_name).toBe("bravo");
  });

  test("with no choice, the model of the last reply is used", () => {
    expect(chooseTarget([alpha, bravo], null, "Bravo 3B")?.served_name).toBe("bravo");
  });

  test("with no choice and no reply, the first ready model is used, and a model that is not ready never is", () => {
    expect(chooseTarget([idle, alpha, bravo], null, "")?.served_name).toBe("alpha");
    expect(chooseTarget([idle], "idle", "Idle 7B")).toBeNull();
  });
});
