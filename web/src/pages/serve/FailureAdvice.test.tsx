import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import type { FailureAdvice as Advice } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { fakeInstance } from "../../test/fakeDaemon";
import { FailureAdvice } from "./FailureAdvice";

const NEW_ISSUE = "https://github.com/example/spork/issues/new";

function advice(overrides: Partial<Advice> = {}): Advice {
  return {
    code: "commit_limit",
    certain: true,
    cause: "Windows reached its commit limit.",
    next_step: "Open Doctor and read the page file finding.",
    action: "doctor",
    field_note: "FN-07",
    setting: "",
    harmless_lines: [],
    ...overrides,
  };
}

function failedWith(advice: Advice | null) {
  return fakeInstance({
    id: "i-test0009",
    state: "failed",
    failure: {
      class: "out_of_memory",
      code: "load_failed",
      message: "The engine ran out of memory while it read the model.",
      log_tail: ["line one", "line two"],
      advice,
    },
  });
}

function renderAdvice(
  instance: ReturnType<typeof fakeInstance>,
  props: { onLoadAgain?: () => void; onOpenSettings?: () => void; primary?: boolean; loadPending?: boolean } = {},
) {
  const { hook } = memoryLocation({ path: "/serve" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <FailureAdvice
          instance={instance}
          live={true}
          onLoadAgain={props.onLoadAgain}
          onOpenSettings={props.onOpenSettings}
          primary={props.primary}
          loadPending={props.loadPending}
          log={<pre aria-label="Engine log">line one</pre>}
        />
      </PrefsProvider>
    </Router>,
  );
}

function alertOf(): HTMLElement {
  return screen.getByRole("alert");
}

describe("FailureAdvice", () => {
  test("FailureAdvice shows the cause and the next step", () => {
    renderAdvice(failedWith(advice()));
    const alert = alertOf();
    expect(within(alert).getByText("The model did not load.")).toBeInTheDocument();
    expect(within(alert).getByText("Windows reached its commit limit.")).toBeInTheDocument();
    expect(within(alert).getByText("Next step:")).toBeInTheDocument();
    expect(within(alert).getByText("Open Doctor and read the page file finding.")).toBeInTheDocument();
  });

  test("FailureAdvice offers one action", () => {
    renderAdvice(failedWith(advice({ action: "load_again" })), { onLoadAgain: () => undefined });
    const buttons = within(alertOf()).getAllByRole("button");
    expect(buttons.map((button) => button.textContent)).toEqual(["Load again"]);
  });

  test("FailureAdvice keeps the log closed under Details", () => {
    renderAdvice(failedWith(advice()));
    const details = screen.getByRole("button", { name: "Details" });
    expect(details).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByLabelText("Engine log")).not.toBeVisible();
    expect(screen.getByText("The engine ran out of memory while it read the model.")).not.toBeVisible();
  });

  test("FailureAdvice falls back when advice is null", () => {
    renderAdvice(failedWith(null), { onLoadAgain: () => undefined });
    const alert = alertOf();
    expect(within(alert).getByText(/Spork cannot tell why the load failed/)).toBeInTheDocument();
    expect(within(alert).getByRole("button", { name: "Load again" })).toBeInTheDocument();
  });

  test("a wait that ended with the replies running says why the model did not load, and no engine log is named", () => {
    const instance = fakeInstance({
      id: "i-test0010",
      state: "failed",
      failure: {
        class: "",
        code: "replies_running",
        message: "The loaded model still answered 2 requests after 30 minutes. Spork unloaded nothing.",
        log_tail: [],
        advice: null,
      },
    });
    renderAdvice(instance, { onLoadAgain: () => undefined });
    const alert = alertOf();
    expect(within(alert).getByText("The loaded model still answered when the wait ended, so Spork did not load the new model.")).toBeInTheDocument();
    expect(within(alert).getByText("Load the model again when its replies have ended. Or unload the running model first, then load this one.")).toBeInTheDocument();
    expect(within(alert).queryByText(/Spork cannot tell why/)).not.toBeInTheDocument();
    expect(within(alert).queryByText(/engine log/)).not.toBeInTheDocument();
  });

  test("a failure with advice keeps the advice when its code is replies_running", () => {
    const instance = fakeInstance({
      id: "i-test0011",
      state: "failed",
      failure: { class: "", code: "replies_running", message: "The loaded model still answered.", log_tail: [], advice: advice() },
    });
    renderAdvice(instance);
    expect(within(alertOf()).getByText("Windows reached its commit limit.")).toBeInTheDocument();
  });

  test("a failure with an unknown code and no advice still shows the fallback", () => {
    const instance = fakeInstance({
      id: "i-test0012",
      state: "failed",
      failure: { class: "", code: "something_new", message: "Something new happened.", log_tail: [], advice: null },
    });
    renderAdvice(instance, { onLoadAgain: () => undefined });
    expect(within(alertOf()).getByText(/Spork cannot tell why the load failed/)).toBeInTheDocument();
  });

  test("the line of codes shows no class when the class is empty", () => {
    const instance = fakeInstance({
      id: "i-test0013",
      state: "failed",
      failure: { class: "", code: "replies_running", message: "Still answering.", log_tail: [], advice: null },
    });
    renderAdvice(instance, { onLoadAgain: () => undefined });
    const line = screen.getByText((_, element) => element?.tagName === "P" && element.textContent === "Failure code replies_running");
    expect(line).toBeInTheDocument();
    expect(line.textContent).not.toContain("class");
  });

  test("FailureAdvice opens the Engines tab with the engines action", () => {
    renderAdvice(failedWith(advice({ action: "engines" })));
    expect(within(alertOf()).getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/models/engines");
  });

  test("FailureAdvice treats an unknown action as no action", () => {
    expect(() => renderAdvice(failedWith(advice({ action: "reboot_machine" })))).not.toThrow();
    expect(within(alertOf()).queryByRole("button")).not.toBeInTheDocument();
    expect(within(alertOf()).queryByRole("link")).not.toBeInTheDocument();
  });

  test("FailureAdvice opens the report link with the address from the wire", () => {
    const report = advice({ action: "report", code: "unknown", report_url: NEW_ISSUE });
    const { unmount } = renderAdvice(failedWith(report));
    const link = within(alertOf()).getByRole("link", { name: /Report the problem on GitHub/ });
    expect(link).toHaveAttribute("href", NEW_ISSUE);
    expect(link).toHaveAttribute("rel", "noreferrer noopener");
    expect(link).toHaveAttribute("target", "_blank");
    unmount();
  });

  test("FailureAdvice shows no report link when the address is not https", () => {
    renderAdvice(failedWith(advice({ action: "report", code: "unknown", report_url: "http://example.invalid/x" })));
    expect(within(alertOf()).queryByRole("link")).not.toBeInTheDocument();
  });

  test("FailureAdvice makes the action plain when another control is primary", () => {
    const onLoadAgain = vi.fn();
    renderAdvice(failedWith(advice({ action: "load_again" })), { onLoadAgain, primary: false });
    expect(within(alertOf()).getByRole("button", { name: "Load again" })).toBeInTheDocument();
  });

  test("FailureAdvice shows Load again busy and off while a load is pending", () => {
    renderAdvice(failedWith(advice({ action: "load_again" })), { onLoadAgain: () => undefined, loadPending: true });
    const button = within(alertOf()).getByRole("button", { name: /Load again/ });
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(button).toHaveAttribute("aria-disabled", "true");
  });

  test("FailureAdvice runs the load again action", async () => {
    const onLoadAgain = vi.fn();
    const user = userEvent.setup();
    renderAdvice(failedWith(advice({ action: "load_again" })), { onLoadAgain });
    await user.click(within(alertOf()).getByRole("button", { name: "Load again" }));
    expect(onLoadAgain).toHaveBeenCalledTimes(1);
  });
});
