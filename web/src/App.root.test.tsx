import { render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { signedInApi, type TestApi } from "./test/api";

// Each test starts signed in, with a fake daemon behind the session.
let current: TestApi;

beforeEach(async () => {
  current = await signedInApi();
});

afterEach(() => {
  current.api.stop();
});

// A part of the frame fails in each test of this file, so the tests see what
// the workbench does then. The app is loaded after the part is replaced.
function broken(name: string) {
  return () => {
    throw new Error(`The sample ${name} failed`);
  };
}

async function renderApp(): Promise<void> {
  const { App } = await import("./App");
  render(<App api={current.api} />);
}

function expectTheLastPage(message: string): void {
  // The window is not blank: it says what happened and offers a way on.
  const main = screen.getByRole("main");
  expect(within(main).getByRole("heading", { level: 1 })).toHaveTextContent("Spork stopped working");
  expect(within(main).getByRole("alert")).toHaveTextContent(`The error was: ${message}`);
  expect(within(main).getByRole("button", { name: "Reload" })).toBeInTheDocument();
  // Nothing of the frame is left half built.
  expect(screen.queryByRole("banner")).not.toBeInTheDocument();
  expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
  expect(document.title).toBe("Spork stopped working");
}

describe("a frame that fails", () => {
  beforeEach(() => {
    // React reports an error that a boundary catches. The tests expect it.
    vi.spyOn(console, "error").mockImplementation(() => {});
    vi.stubGlobal("scrollTo", vi.fn());
    vi.resetModules();
  });

  afterEach(() => {
    vi.doUnmock("./shell/Shell");
    vi.doUnmock("./shell/Rail");
    vi.doUnmock("./shell/Pass");
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    vi.resetModules();
  });

  test("shows the workbench when nothing fails", async () => {
    await renderApp();
    expect(screen.getByRole("banner")).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("does not blank the window when the shell fails", async () => {
    vi.doMock("./shell/Shell", () => ({ Shell: broken("shell") }));
    await renderApp();
    expectTheLastPage("The sample shell failed");
  });

  test("does not blank the window when the rail fails", async () => {
    vi.doMock("./shell/Rail", () => ({ Rail: broken("rail") }));
    await renderApp();
    expectTheLastPage("The sample rail failed");
  });

  test("does not blank the window when the pass fails", async () => {
    vi.doMock("./shell/Pass", () => ({ Pass: broken("pass") }));
    await renderApp();
    expectTheLastPage("The sample pass failed");
  });
});
