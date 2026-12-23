import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import type { Instance } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { fakeInstance } from "../../test/fakeDaemon";
import { UnconfirmedNotice } from "./UnconfirmedNotice";

const MESSAGE = "Spork could not confirm that the engine has ended: the stop timed out. The process 4242 may still run.";

function stuck(retrying: boolean): Instance {
  return fakeInstance({
    id: "i-stuck",
    state: "stopped",
    stop_unconfirmed: { retrying, message: MESSAGE },
  });
}

function renderNotice(instance: Instance, pending: boolean, onRetry: (instance: Instance) => void) {
  return render(
    <PrefsProvider>
      <UnconfirmedNotice instance={instance} pending={pending} onRetry={onRetry} />
    </PrefsProvider>,
  );
}

describe("UnconfirmedNotice", () => {
  test("shows one button, and its name says which model it unloads", () => {
    renderNotice(stuck(false), false, vi.fn());
    expect(screen.getAllByRole("button")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "Unload Demo Chat 1B again" })).toBeInTheDocument();
  });

  test("sends one retry for a press, with the instance", async () => {
    const onRetry = vi.fn();
    const instance = stuck(false);
    renderNotice(instance, false, onRetry);
    await userEvent.click(screen.getByRole("button", { name: "Unload Demo Chat 1B again" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(onRetry).toHaveBeenCalledWith(instance);
  });

  test("shows busy and sends no second request while a try runs", async () => {
    const onRetry = vi.fn();
    renderNotice(stuck(true), false, onRetry);
    const button = screen.getByRole("button", { name: "Unload Demo Chat 1B again" });
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(screen.getByText("Spork tries the unload again.")).toBeInTheDocument();
    await userEvent.click(button);
    expect(onRetry).not.toHaveBeenCalled();
  });

  test("shows busy while its own request is on its way", async () => {
    const onRetry = vi.fn();
    renderNotice(stuck(false), true, onRetry);
    const button = screen.getByRole("button", { name: "Unload Demo Chat 1B again" });
    expect(button).toHaveAttribute("aria-busy", "true");
    await userEvent.click(button);
    expect(onRetry).not.toHaveBeenCalled();
  });

  test("after a try that failed, says so and opens the steps", () => {
    const { rerender } = renderNotice(stuck(true), false, vi.fn());
    expect(screen.queryByText("The unload did not work again.")).not.toBeInTheDocument();
    rerender(
      <PrefsProvider>
        <UnconfirmedNotice instance={stuck(false)} pending={false} onRetry={vi.fn()} />
      </PrefsProvider>,
    );
    expect(screen.getByText("The unload did not work again.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "If the unload fails again" })).toHaveAttribute("aria-expanded", "true");
  });

  test("is a group with a name and a status line, not an alert", () => {
    renderNotice(stuck(false), false, vi.fn());
    expect(screen.getByRole("group", { name: "The unload is not confirmed." })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toBeEmptyDOMElement();
  });

  test("a retry that fails before the page sees it run says so, and opens the steps", () => {
    const { rerender } = renderNotice(stuck(false), true, vi.fn());
    rerender(
      <PrefsProvider>
        <UnconfirmedNotice instance={stuck(false)} pending={false} onRetry={vi.fn()} />
      </PrefsProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("The unload did not work again.");
    expect(screen.getByRole("button", { name: "If the unload fails again" })).toHaveAttribute("aria-expanded", "true");
  });

  test("while its own request is out, the status says that Spork tries", () => {
    renderNotice(stuck(false), true, vi.fn());
    expect(screen.getByRole("status")).toHaveTextContent("Spork tries the unload again.");
  });

  test("a new try takes the old result away", () => {
    const { rerender } = renderNotice(stuck(true), false, vi.fn());
    rerender(
      <PrefsProvider>
        <UnconfirmedNotice instance={stuck(false)} pending={false} onRetry={vi.fn()} />
      </PrefsProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("The unload did not work again.");
    rerender(
      <PrefsProvider>
        <UnconfirmedNotice instance={stuck(false)} pending={true} onRetry={vi.fn()} />
      </PrefsProvider>,
    );
    expect(screen.getByRole("status")).toHaveTextContent("Spork tries the unload again.");
    expect(screen.queryByText("The unload did not work again.")).not.toBeInTheDocument();
  });

  test("keeps the steps closed at first, and shows the message as text", async () => {
    renderNotice(stuck(false), false, vi.fn());
    const steps = screen.getByRole("button", { name: "If the unload fails again" });
    expect(steps).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(steps);
    expect(steps).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText(MESSAGE).tagName).toBe("P");
    expect(screen.getByText("Spork ends only a process that it can prove is its own.")).toBeInTheDocument();
  });

  test("offers no button that ends a process", () => {
    renderNotice(stuck(false), false, vi.fn());
    expect(screen.queryByRole("button", { name: /kill|end|task manager/i })).not.toBeInTheDocument();
    expect(screen.getAllByRole("button").map((button) => button.textContent)).not.toContain("End process");
  });
});
