import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { App } from "../../App";
import { signedInApi, type TestApi } from "../../test/api";

// The Discover view fails in this file while `failing.on` is set, so the tests
// see what the tabs do then, and what the tab does once it works again.
const failing = vi.hoisted(() => ({ on: true }));
vi.mock("../discover/Discover", () => ({
  Discover: () => {
    if (failing.on) {
      throw new Error("The sample tab failed");
    }
    return <p>Discover is back</p>;
  },
}));

// Each test starts signed in, with a fake daemon behind the session.
let current: TestApi;

beforeEach(async () => {
  failing.on = true;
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

  test("works again after a visit to another tab and a return", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "/models/discover");
    render(<App api={current.api} />);
    expect(within(screen.getByRole("tabpanel", { name: "Discover" })).getByRole("alert")).toBeInTheDocument();

    failing.on = false;
    await user.click(screen.getByRole("tab", { name: "Engines" }));
    await user.click(screen.getByRole("tab", { name: "Discover" }));
    expect(window.location.pathname).toBe("/models/discover");
    const panel = screen.getByRole("tabpanel", { name: "Discover" });
    expect(within(panel).getByText("Discover is back")).toBeInTheDocument();
    expect(within(panel).queryByRole("alert")).not.toBeInTheDocument();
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
