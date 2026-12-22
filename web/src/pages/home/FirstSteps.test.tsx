import { render, screen, within } from "@testing-library/react";
import { describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { PrefsProvider } from "../../app/prefs";
import { fakeEngine, fakeMeta } from "../../test/fakeDaemon";
import { FirstSteps } from "./FirstSteps";
import { firstSteps, type FirstStepsView, type Read } from "./firstStepsData";

function answered<T>(data: T): Read<T> {
  return { data, failed: false };
}

/** The view of a machine with no engine and no model. */
function firstRunView(): FirstStepsView {
  return firstSteps({
    meta: answered({ ...fakeMeta, demo: false }),
    engines: answered({ engines: [{ ...fakeEngine, state: "not_found" }] }),
    models: answered({ models: [] }),
    folders: answered({ dir: "", extra_dirs: [] }),
    fleet: answered({ instances: [] }),
    integrations: answered({ integrations: [], gateway_url: "", read_only: false }),
  });
}

/** Renders the checklist for a view, with the providers that the strings and the links need. */
function renderSteps(view: FirstStepsView) {
  const { hook } = memoryLocation({ path: "/" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <FirstSteps view={view} />
      </PrefsProvider>
    </Router>,
  );
}

describe("FirstSteps", () => {
  test("only the next step has an action, and the list links to Setup", () => {
    renderSteps(firstRunView());
    const links = screen.getAllByRole("link");
    expect(links).toHaveLength(2);
    expect(links[0]).toHaveTextContent("Open Engines");
    expect(links[0]).toHaveAttribute("href", "/models/engines");
  });

  test("Get started links to Setup", () => {
    renderSteps(firstRunView());
    const link = screen.getByRole("link", { name: "Open setup" });
    expect(link).toHaveAttribute("href", "/setup");
  });

  test("each step says its state in a word, and the name of its group holds it", () => {
    renderSteps(firstRunView());
    expect(screen.getByRole("group", { name: "Install an engine: Next" })).toHaveTextContent("Next");
    expect(screen.getByRole("group", { name: "Get a model: Later" })).toHaveTextContent("Later");
    expect(screen.getByRole("group", { name: "Load a model: Later" })).toHaveTextContent("Later");
    expect(screen.getByRole("group", { name: "Connect a client: Later" })).toHaveTextContent("Later");
  });

  test("the steps are an ordered list under a heading", () => {
    renderSteps(firstRunView());
    const heading = screen.getByRole("heading", { level: 2, name: "Get started" });
    const section = heading.closest("section");
    expect(section).not.toBeNull();
    const list = within(section as HTMLElement).getByRole("list");
    expect(list.tagName).toBe("OL");
    expect(within(list).getAllByRole("listitem")).toHaveLength(4);
  });

  test("a done step says Done in words", () => {
    const view = firstSteps({
      meta: answered({ ...fakeMeta, demo: false }),
      engines: answered({ engines: [fakeEngine] }),
      models: answered({ models: [] }),
      folders: answered({ dir: "", extra_dirs: [] }),
      fleet: answered({ instances: [] }),
      integrations: answered({ integrations: [], gateway_url: "", read_only: false }),
    });
    renderSteps(view);
    expect(screen.getByRole("group", { name: "Install an engine: Done" })).toHaveTextContent("Fake engine is installed and works.");
    expect(screen.getByRole("group", { name: "Get a model: Next" })).toHaveTextContent("Choose a folder for models first.");
  });

  test("says so when a read failed, and shows no step", () => {
    renderSteps({ kind: "failed" });
    expect(screen.getByRole("heading", { level: 2, name: "Get started" })).toBeInTheDocument();
    expect(screen.getByText("Spork could not read the state of this machine. Reload to try again.")).toBeInTheDocument();
    expect(screen.queryByRole("list")).not.toBeInTheDocument();
  });

  test("shows nothing while loading or in demo mode", () => {
    const { container, unmount } = renderSteps({ kind: "loading" });
    expect(container).toBeEmptyDOMElement();
    unmount();
    renderSteps({ kind: "hidden" });
    expect(screen.queryByRole("heading", { name: "Get started" })).not.toBeInTheDocument();
  });
});
