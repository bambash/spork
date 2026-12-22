import { render } from "@testing-library/react";
import { useEffect } from "react";
import { afterEach, describe, expect, test } from "vitest";

import { HistoryStepProvider, useHistoryStep, type HistoryStep } from "./historyStep";

// The address changes without an event, as it does in a browser before the page has run any listener of a step.
// This is the original function of the history: the router patches the instance, not the prototype.
const setAddress = (path: string): void => {
  History.prototype.replaceState.call(window.history, null, "", path);
};

// The app sets the address the way the router does: the call, then the event that the router sends.
const appPush = (path: string): void => {
  window.history.pushState(null, "", path);
  window.dispatchEvent(new Event("pushState"));
};

const appReplace = (path: string): void => {
  window.history.replaceState(null, "", path);
  window.dispatchEvent(new Event("replaceState"));
};

let step: HistoryStep | null = null;

// The probe reads the mark in an effect, as the pages do, and hands the mark to the test.
function Probe({ onStep }: { readonly onStep: (mark: HistoryStep) => void }) {
  const mark = useHistoryStep();
  useEffect(() => {
    onStep(mark);
  }, [mark, onStep]);
  return null;
}

function renderProvider(): void {
  step = null;
  render(
    <HistoryStepProvider>
      <Probe
        onStep={(mark) => {
          step = mark;
        }}
      />
    </HistoryStepProvider>,
  );
}

function current(): boolean {
  if (step === null) {
    throw new Error("the probe did not render");
  }
  return step.current;
}

afterEach(() => {
  History.prototype.replaceState.call(window.history, null, "", "/");
});

describe("the history step mark", () => {
  test("an address that moved without an event is a step, before any popstate listener runs", () => {
    setAddress("/models");
    renderProvider();
    appPush("/models/engines?engine=llamacpp");
    expect(current()).toBe(false);

    setAddress("/models");
    expect(current()).toBe(true);
  });

  test("popstate keeps the step, and the next address the app sets is not a step", () => {
    setAddress("/models");
    renderProvider();
    appPush("/models/engines?engine=llamacpp");
    setAddress("/models");
    window.dispatchEvent(new PopStateEvent("popstate"));
    expect(current()).toBe(true);

    appPush("/models/engines?engine=fake");
    expect(current()).toBe(false);
  });

  test("a replaceState to the address of a step, after its popstate, keeps the step", () => {
    setAddress("/models");
    renderProvider();
    appPush("/models/engines?engine=llamacpp");
    setAddress("/models");
    window.dispatchEvent(new PopStateEvent("popstate"));

    appReplace("/models");
    expect(current()).toBe(true);
  });
});
