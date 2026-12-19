import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { PLAIN_SPEECH_KEY, PrefsProvider } from "../app/prefs";
import { PageBoundary } from "./PageBoundary";

function Broken({ message }: { readonly message: string }): never {
  throw new Error(message);
}

describe("PageBoundary", () => {
  // React reports an error that a boundary catches. The tests expect it.
  beforeEach(() => {
    vi.spyOn(console, "error").mockImplementation(() => {});
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  test("shows the page while nothing fails", () => {
    render(
      <PageBoundary>
        <p>The page</p>
      </PageBoundary>,
    );
    expect(screen.getByText("The page")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  test("says that the page stopped, in place of the page", () => {
    render(
      <PageBoundary>
        <p>Before</p>
        <Broken message="The sample page failed" />
      </PageBoundary>,
    );
    const notice = screen.getByRole("alert");
    expect(notice).toHaveTextContent("This page stopped working");
    expect(notice).toHaveTextContent("The rest of the workbench still works.");
    expect(screen.queryByText("Before")).not.toBeInTheDocument();
  });

  test("names the failure with an icon that has a name, not with colour alone", () => {
    render(
      <PageBoundary>
        <Broken message="The sample page failed" />
      </PageBoundary>,
    );
    expect(screen.getByRole("img", { name: "Failure" })).toBeInTheDocument();
  });

  test("shows the message of the error as it is", () => {
    render(
      <PageBoundary>
        <Broken message="Failed to load /assets/sample-page.js" />
      </PageBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The error was: Failed to load /assets/sample-page.js",
    );
  });

  test("leaves the line of the message out when the error has none", () => {
    render(
      <PageBoundary>
        <Broken message="" />
      </PageBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("This page stopped working");
    expect(screen.getByRole("alert")).not.toHaveTextContent("The error was");
  });

  test("takes a thrown value that is not an error", () => {
    function Odd(): never {
      throw "a plain text";
    }
    render(
      <PageBoundary>
        <Odd />
      </PageBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("The error was: a plain text");
  });

  test("offers to reload", async () => {
    const reload = vi.fn();
    vi.stubGlobal("location", { ...window.location, reload });
    const user = userEvent.setup();
    render(
      <PageBoundary>
        <Broken message="The sample page failed" />
      </PageBoundary>,
    );
    await user.click(screen.getByRole("button", { name: "Reload" }));
    expect(reload).toHaveBeenCalledTimes(1);
  });

  test("keeps the same words with plain speech: an error never jokes", () => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    render(
      <PrefsProvider>
        <PageBoundary>
          <Broken message="The sample page failed" />
        </PageBoundary>
      </PrefsProvider>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("This page stopped working");
  });
});
