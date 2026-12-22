import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { App } from "../../App";
import { signedInApi, type TestApi } from "../../test/api";

// The Discover view fails in this file, so the tests see what the tabs do then.
vi.mock("../discover/Discover", () => ({
  Discover: () => {
    throw new Error("The sample tab failed");
  },
}));

// Each test starts signed in, with a fake daemon behind the session.
let current: TestApi;

beforeEach(async () => {
  current = await signedInApi();
  // React reports an error that a boundary catches. The tests expect it.
  vi.spyOn(console, "error").mockImplementation(() => {});
  vi.stubGlobal("scrollTo", vi.fn());
});

afterEach(() => {
  current.api.stop();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

describe("a tab of the Models page that fails", () => {
  test("shows its notice in its own panel, and keeps the tabs", () => {
    window.history.replaceState(null, "", "/models/discover");
    render(<App api={current.api} />);
    const panel = screen.getByRole("tabpanel", { name: "Discover" });
    expect(within(panel).getByRole("alert")).toHaveTextContent("Workbench page failed");
    expect(within(panel).getByRole("alert")).toHaveTextContent("The sample tab failed");
    expect(screen.getAllByRole("tab")).toHaveLength(3);
  });

  test("does not stop the next tab", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "/models/discover");
    render(<App api={current.api} />);
    await user.click(screen.getByRole("tab", { name: "Engines" }));
    expect(window.location.pathname).toBe("/models/engines");
    expect(screen.getByRole("tab", { name: "Engines" })).toHaveAttribute("aria-selected", "true");
    expect(screen.queryByText("Workbench page failed")).not.toBeInTheDocument();
  });
});
