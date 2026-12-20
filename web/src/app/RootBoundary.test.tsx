import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { PLAIN_SPEECH_KEY, PrefsProvider } from "./prefs";
import { RootBoundary } from "./RootBoundary";

function Broken({ message }: { readonly message: string }): never {
  throw new Error(message);
}

describe("RootBoundary", () => {
  // React reports an error that a boundary catches. The tests expect it.
  beforeEach(() => {
    vi.spyOn(console, "error").mockImplementation(() => {});
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    document.title = "";
  });

  test("shows the workbench while nothing fails", () => {
    render(
      <RootBoundary>
        <p>The workbench</p>
      </RootBoundary>,
    );
    expect(screen.getByText("The workbench")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("says that Spork stopped, in place of everything it held", () => {
    render(
      <RootBoundary>
        <p>Before</p>
        <Broken message="The sample shell failed" />
      </RootBoundary>,
    );
    expect(screen.queryByText("Before")).not.toBeInTheDocument();
    const main = screen.getByRole("main");
    expect(within(main).getByRole("heading", { level: 1 })).toHaveTextContent("Spork stopped working");
    const alert = within(main).getByRole("alert");
    expect(alert).toHaveTextContent("Spork stopped working");
    expect(alert).toHaveTextContent("The workbench window failed to render. Reload to try again.");
  });

  test("names the browser tab after the failure, not after a page that is gone", () => {
    document.title = "Home · Spork";
    render(
      <RootBoundary>
        <Broken message="The sample shell failed" />
      </RootBoundary>,
    );
    expect(document.title).toBe("Spork stopped working");
  });

  test("leaves the name of the browser tab alone while nothing fails", () => {
    document.title = "Home · Spork";
    render(
      <RootBoundary>
        <p>The workbench</p>
      </RootBoundary>,
    );
    expect(document.title).toBe("Home · Spork");
  });

  test("shows the message of the error as it is", () => {
    render(
      <RootBoundary>
        <Broken message="Failed to load /assets/sample-shell.js" />
      </RootBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The error was: Failed to load /assets/sample-shell.js",
    );
  });

  test("leaves the line of the message out when the error has none", () => {
    render(
      <RootBoundary>
        <Broken message="" />
      </RootBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Spork stopped working");
    expect(screen.getByRole("alert")).not.toHaveTextContent("The error was");
  });

  test("takes a thrown value that is not an error", () => {
    function Odd(): never {
      throw "a plain text";
    }
    render(
      <RootBoundary>
        <Odd />
      </RootBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("The error was: a plain text");
  });

  test("offers to reload, with a button that the keyboard reaches", async () => {
    const reload = vi.fn();
    vi.stubGlobal("location", { ...window.location, reload });
    const user = userEvent.setup();
    render(
      <RootBoundary>
        <Broken message="The sample shell failed" />
      </RootBoundary>,
    );
    await user.tab();
    const button = screen.getByRole("button", { name: "Reload" });
    expect(button).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(reload).toHaveBeenCalledTimes(1);
  });

  test("needs nothing around it: no preferences and no shell", () => {
    // Nothing provides the preferences here, and the page still has its words.
    render(
      <RootBoundary>
        <Broken message="The sample shell failed" />
      </RootBoundary>,
    );
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
    expect(screen.queryByRole("banner")).not.toBeInTheDocument();
    expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
  });

  test("catches a failure of the preferences themselves", () => {
    function BrokenProvider(): never {
      throw new Error("The preferences failed");
    }
    render(
      <RootBoundary>
        <BrokenProvider />
      </RootBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("The error was: The preferences failed");
  });

  test.each(["0", "1"])("says the same words with plain speech stored as %s: an error never jokes", (stored) => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, stored);
    render(
      <RootBoundary>
        <PrefsProvider>
          <Broken message="The sample shell failed" />
        </PrefsProvider>
      </RootBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Spork stopped working");
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
  });
});
