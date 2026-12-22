import { render, screen } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { PrefsProvider } from "../../app/prefs";
import { fakeInstance } from "../../test/fakeDaemon";
import { InstanceTicket } from "./InstanceTicket";

function renderTicket(overrides: Parameters<typeof fakeInstance>[0] = {}, compact = false) {
  return render(
    <PrefsProvider>
      <InstanceTicket instance={fakeInstance(overrides)} compact={compact} />
    </PrefsProvider>,
  );
}

describe("InstanceTicket", () => {
  test.each([
    ["queued", "Queued", true],
    ["starting", "Starting", true],
    ["loading", "Loading", true],
    ["ready", "Ready", false],
    ["stopping", "Unloading", false],
    ["stopped", "Unloaded", false],
    ["failed", "Failed", false],
  ])("shows the state %s as %s, with a load bar: %s", (state, word, loads) => {
    renderTicket({ state, progress: null, ready_at: state === "ready" ? "2026-01-01T00:00:10Z" : null });
    expect(screen.getByText(word)).toBeInTheDocument();
    const bar = screen.queryByRole("progressbar", { name: "Loading" });
    expect(bar !== null).toBe(loads);
  });

  test("shows the load percentage", () => {
    renderTicket({ state: "loading", progress: 0.42 });
    const bar = screen.getByRole("progressbar", { name: "Loading" });
    expect(bar).toHaveAttribute("aria-valuenow", "42");
    expect(screen.getByText("42%")).toBeInTheDocument();
  });

  test("shows a load without a value as such", () => {
    renderTicket({ state: "loading", progress: null });
    const bar = screen.getByRole("progressbar", { name: "Loading" });
    expect(bar).not.toHaveAttribute("aria-valuenow");
  });

  test("shows the load time when ready", () => {
    renderTicket({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:12Z", load_seconds: 12.4 });
    expect(screen.getByText(/Loaded in 12\.4\s+s/)).toBeInTheDocument();
  });

  test.each([
    [1, "Answering 1 request"],
    [3, "Answering 3 requests"],
  ])("a ready model with %i requests in flight says so", (count, words) => {
    renderTicket({ state: "ready", in_flight: count, ready_at: "2026-01-01T00:00:10Z" });
    expect(screen.getByText(words)).toBeInTheDocument();
    expect(screen.queryByText("Ready")).not.toBeInTheDocument();
  });

  test("the pass shows the requests in flight too", () => {
    renderTicket({ state: "ready", in_flight: 2 }, true);
    expect(screen.getByText("Answering 2 requests")).toBeInTheDocument();
  });

  test("a model that unloads shows its state, not its requests", () => {
    renderTicket({ state: "stopping", in_flight: 1 });
    expect(screen.getByText("Unloading")).toBeInTheDocument();
  });

  test("the detail names the engine, and not the served name", () => {
    renderTicket({ state: "ready", engine_name: "Fake engine", served_name: "demo-served" });
    expect(screen.getByText("Fake engine")).toBeInTheDocument();
    expect(screen.queryByText(/demo-served/)).not.toBeInTheDocument();
  });

  test("compact form has no heading", () => {
    renderTicket({ state: "ready" }, true);
    expect(screen.queryByRole("heading")).not.toBeInTheDocument();
    expect(screen.getByText("Demo Chat 1B")).toBeInTheDocument();
    expect(screen.getByText("No. i-test0001")).toBeInTheDocument();
  });
});
