import { render, screen, within } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import type { FailureAdvice, Instance, InstanceEngineFault } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { fakeInstance } from "../../test/fakeDaemon";
import { EngineFaultNotice } from "./EngineFaultNotice";

const ADVICE: FailureAdvice = {
  code: "engine_fault",
  certain: false,
  cause: "The engine probably cannot run this model with prompts like these. It failed more than once since the load.",
  next_step: "Try a shorter prompt. If it fails again, update the engine or choose another model.",
  action: "engines",
  field_note: "",
  setting: "",
  harmless_lines: [],
};

/** A ready instance of an invented model, with its engine fault. */
function faulted(fault: Partial<InstanceEngineFault>): Instance {
  return fakeInstance({
    state: "ready",
    model_name: "Demo Chat 1B",
    engine_fault: { phase: "stopped", count: 1, last_at: "2026-01-01T12:34:00Z", message: "", ...fault },
  });
}

function renderNotice(instance: Instance) {
  return render(
    <PrefsProvider>
      <EngineFaultNotice instance={instance} />
    </PrefsProvider>,
  );
}

describe("EngineFaultNotice", () => {
  test("names the group by its title and says the engine stopped", () => {
    renderNotice(faulted({ phase: "stopped" }));
    const group = screen.getByRole("group", { name: "The engine failed during a request" });
    expect(group).toBeInTheDocument();
    expect(within(group).getByRole("status")).toHaveTextContent(
      "The next request starts the engine again. That request waits for the whole load.",
    );
  });

  test("says the engine loads the model again", () => {
    renderNotice(faulted({ phase: "starting" }));
    expect(screen.getByRole("status")).toHaveTextContent("The engine loads the model again now.");
  });

  test("says the engine answers again, as an information notice for the first failure", () => {
    renderNotice(faulted({ phase: "serving", count: 1 }));
    expect(screen.getByRole("status")).toHaveTextContent("The engine answers requests again.");
    expect(screen.getByRole("img", { name: "Information" })).toBeInTheDocument();
  });

  test("is a caution notice when the engine failed again", () => {
    renderNotice(faulted({ phase: "serving", count: 2 }));
    expect(screen.getByRole("img", { name: "Caution" })).toBeInTheDocument();
  });

  test("counts one failure once", () => {
    renderNotice(faulted({ count: 1 }));
    expect(screen.getByText(/failed once since the load/)).toBeInTheDocument();
  });

  test("counts several failures and gives the last time", () => {
    renderNotice(faulted({ count: 3 }));
    expect(screen.getByText(/failed 3 times since the load/)).toBeInTheDocument();
  });

  test("shows the text of the engine as text, not as markup", () => {
    const { container } = renderNotice(faulted({ message: "mistral5 <b>bold</b> stream_step failed" }));
    expect(container.querySelector("b")).toBeNull();
    expect(container.querySelector("code")).toHaveTextContent("mistral5 <b>bold</b> stream_step failed");
  });

  test("points to the engine log when the engine gave no plain text", () => {
    renderNotice(faulted({ message: "" }));
    expect(screen.getByText("The engine log has the details.")).toBeInTheDocument();
    expect(screen.queryByText(/The engine said:/)).toBeNull();
  });

  test("shows the advice and one link to the engines only with an advice", () => {
    const { unmount } = renderNotice(faulted({ count: 1 }));
    expect(screen.queryByRole("link")).toBeNull();
    unmount();
    renderNotice(faulted({ count: 2, advice: ADVICE }));
    expect(screen.getByText(ADVICE.cause)).toBeInTheDocument();
    expect(screen.getByText(ADVICE.next_step)).toBeInTheDocument();
    expect(screen.getAllByRole("link")).toHaveLength(1);
    expect(screen.getByRole("link")).toHaveAttribute("href", "/models/engines");
  });
});
