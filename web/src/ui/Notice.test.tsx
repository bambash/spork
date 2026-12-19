import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import { Notice, type NoticeKind } from "./Notice";

describe("Notice", () => {
  test.each<[NoticeKind, string]>([
    ["success", "Success"],
    ["caution", "Caution"],
    ["failure", "Failure"],
    ["info", "Information"],
  ])("a %s notice names its kind with an icon", (kind, name) => {
    render(<Notice kind={kind} title="The download finished." />);
    expect(screen.getByRole("img", { name })).toBeInTheDocument();
    expect(screen.getByText("The download finished.")).toBeInTheDocument();
  });

  test("is not announced when it is part of the page from the start", () => {
    render(<Notice kind="failure" title="The model did not load." />);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });

  test.each<[NoticeKind, "alert" | "status"]>([
    ["failure", "alert"],
    ["caution", "alert"],
    ["success", "status"],
    ["info", "status"],
  ])("a live %s notice is an %s", (kind, role) => {
    render(<Notice kind={kind} title="Something happened." live />);
    expect(screen.getByRole(role)).toHaveTextContent("Something happened.");
  });

  test("shows its body and its actions", () => {
    render(
      <Notice
        kind="failure"
        title="The model did not load."
        actions={<button type="button">Open the log</button>}
      >
        The engine stopped after 4 seconds with exit code 1.
      </Notice>,
    );
    expect(screen.getByText(/exit code 1/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open the log" })).toBeInTheDocument();
  });

  test("has a dismiss button only when it can be dismissed", async () => {
    const user = userEvent.setup();
    const onDismiss = vi.fn();
    const { rerender } = render(<Notice kind="info" title="An engine update is ready." />);
    expect(screen.queryByRole("button", { name: "Dismiss" })).not.toBeInTheDocument();

    rerender(<Notice kind="info" title="An engine update is ready." onDismiss={onDismiss} />);
    await user.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });
});
