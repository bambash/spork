import { describe, expect, it } from "vitest";

import { ApiError } from "../../api/errors";
import type { FleetResponse, Instance, InstanceState } from "../../api/types.gen";
import {
  LoadAfterUnload,
  LoadCancelled,
  fleetIsBusy,
  phaseOf,
  replacedBy,
  runLoad,
  type LoadInput,
  type LoadSteps,
} from "./swap";

// An instance with the fields that the load reads.
function instance(id: string, model: string, state: InstanceState, inFlight = 0): Instance {
  return { id, model, model_name: `${model} name`, state, in_flight: inFlight } as unknown as Instance;
}

function fleet(...instances: Instance[]): FleetResponse {
  return { instances } as unknown as FleetResponse;
}

// The steps of a load, with the reads in order. The last read repeats.
function fakeSteps(reads: FleetResponse[], options: { stop?: () => Promise<unknown>; start?: () => Promise<Instance>; onWait?: () => void } = {}) {
  const calls: string[] = [];
  let next = 0;
  const steps: LoadSteps = {
    readFleet: async () => {
      calls.push("read");
      const answer = reads[Math.min(next, reads.length - 1)];
      next += 1;
      return answer as FleetResponse;
    },
    stop: async (id) => {
      calls.push(`stop ${id}`);
      return options.stop === undefined ? undefined : options.stop();
    },
    start: async (body) => {
      calls.push(`start ${body.model}`);
      return options.start === undefined ? instance("new", body.model, "queued") : options.start();
    },
    wait: async (_ms, signal) => {
      calls.push("wait");
      options.onWait?.();
      if (signal.aborted) {
        throw new Error("aborted");
      }
    },
  };
  return { steps, calls };
}

function input(replaces: { id: string; name: string } | null, cancel = new AbortController()): LoadInput {
  return { model: "next", name: "Next", replaces, cancel };
}

describe("runLoad", () => {
  it("starts the model at once when no model is loaded", async () => {
    const { steps, calls } = fakeSteps([fleet()]);
    await runLoad(input(null), steps);
    expect(calls).toEqual(["start next"]);
  });

  it("waits for the replies, then stops the loaded model once, then starts", async () => {
    const { steps, calls } = fakeSteps([
      fleet(instance("old", "prev", "ready", 2)),
      fleet(instance("old", "prev", "ready", 1)),
      fleet(instance("old", "prev", "ready", 0)),
      fleet(instance("old", "prev", "stopping", 0)),
      fleet(instance("old", "prev", "stopped", 0)),
    ]);
    await runLoad(input({ id: "old", name: "Prev" }), steps);
    expect(calls).toEqual([
      "read",
      "wait",
      "read",
      "wait",
      "read",
      "stop old",
      "read",
      "wait",
      "read",
      "start next",
    ]);
  });

  it("sends nothing when cancelled while it waits", async () => {
    const cancel = new AbortController();
    const { steps, calls } = fakeSteps([fleet(instance("old", "prev", "ready", 1))], {
      onWait: () => cancel.abort(),
    });
    await expect(runLoad(input({ id: "old", name: "Prev" }, cancel), steps)).rejects.toBeInstanceOf(LoadCancelled);
    expect(calls.some((call) => call.startsWith("stop"))).toBe(false);
    expect(calls.some((call) => call.startsWith("start"))).toBe(false);
  });

  it("still starts the model when cancelled after the stop", async () => {
    const cancel = new AbortController();
    const { steps, calls } = fakeSteps([fleet(instance("old", "prev", "ready", 0)), fleet(instance("old", "prev", "stopped"))], {
      stop: async () => cancel.abort(),
    });
    await runLoad(input({ id: "old", name: "Prev" }, cancel), steps);
    expect(calls).toEqual(["read", "stop old", "read", "start next"]);
  });

  it("does not stop a model that ends by itself", async () => {
    const { steps, calls } = fakeSteps([fleet(instance("old", "prev", "ready", 1)), fleet()]);
    await runLoad(input({ id: "old", name: "Prev" }), steps);
    expect(calls.some((call) => call.startsWith("stop"))).toBe(false);
    expect(calls.filter((call) => call.startsWith("start"))).toEqual(["start next"]);
  });

  it("names the unloaded model when the start is refused after the stop", async () => {
    const cause = new ApiError(409, "busy", "busy", {});
    const { steps } = fakeSteps([fleet(instance("old", "prev", "ready", 0)), fleet(instance("old", "prev", "stopped"))], {
      start: async () => {
        throw cause;
      },
    });
    const failure = await runLoad(input({ id: "old", name: "Prev" }), steps).catch((error: unknown) => error);
    expect(failure).toBeInstanceOf(LoadAfterUnload);
    expect((failure as LoadAfterUnload).cause).toBe(cause);
    expect((failure as LoadAfterUnload).unloaded).toBe("Prev");
  });

  it("starts the model when the stop finds the instance gone", async () => {
    const { steps, calls } = fakeSteps([fleet(instance("old", "prev", "ready", 0)), fleet()], {
      stop: async () => {
        throw new ApiError(404, "instance_not_found", "gone", {});
      },
    });
    await runLoad(input({ id: "old", name: "Prev" }), steps);
    expect(calls).toEqual(["read", "stop old", "read", "start next"]);
  });
});

describe("swap helpers", () => {
  it("finds the ready model that a load replaces", () => {
    const instances = [instance("a", "same", "ready"), instance("b", "other", "ready")];
    expect(replacedBy(instances, "same")).toEqual({ id: "b", name: "other name" });
    expect(replacedBy([instance("a", "same", "ready")], "same")).toBeNull();
  });

  it("reports a busy fleet while an instance queues, starts, loads or stops", () => {
    expect(fleetIsBusy([instance("a", "m", "ready")])).toBe(false);
    expect(fleetIsBusy([instance("a", "m", "loading")])).toBe(true);
    expect(fleetIsBusy([instance("a", "m", "stopping")])).toBe(true);
  });

  it("gives the phase of a load", () => {
    const load = input({ id: "old", name: "Prev" });
    expect(phaseOf(load, [instance("old", "prev", "ready", 2)])).toBe("waiting");
    expect(phaseOf(load, [instance("old", "prev", "stopping")])).toBe("unloading");
    expect(phaseOf(load, [])).toBe("sending");
    expect(phaseOf(input(null), [])).toBe("sending");
  });
});
