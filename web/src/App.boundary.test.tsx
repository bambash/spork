import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { App } from "./App";
import { routes } from "./app/routes";
import { translate } from "./strings";
import { signedInApi, type TestApi } from "./test/api";

// Each test starts signed in, with a fake daemon behind the session.
let current: TestApi;

beforeEach(async () => {
  current = await signedInApi();
});

afterEach(() => {
  current.api.stop();
});

// Home fails in this file, so the tests see what the workbench does then.
vi.mock("./pages/Home", () => ({
  Home: () => {
    throw new Error("The sample page failed");
  },
}));

function renderAt(path: string) {
  const location = memoryLocation({ path });
  return render(
    <Router hook={location.hook}>
      <App api={current.api} />
    </Router>,
  );
}

describe("a page that fails", () => {
  beforeEach(() => {
    // React reports an error that a boundary catches. The tests expect it.
    vi.spyOn(console, "error").mockImplementation(() => {});
    vi.stubGlobal("scrollTo", vi.fn());
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  test("keeps the masthead, the navigation and its own title", () => {
    renderAt("/");
    expect(screen.getByRole("banner")).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    const main = screen.getByRole("main");
    expect(within(main).getByRole("heading", { level: 1 })).toHaveTextContent("Home");
    expect(within(main).getByRole("alert")).toHaveTextContent("This page stopped working");
    expect(within(main).getByRole("alert")).toHaveTextContent("The sample page failed");
  });

  test("does not stop the next page", async () => {
    const user = userEvent.setup();
    // The next page is the first one that is not built yet. When every page
    // is built, there is no such page to test.
    const next = routes.find((route) => !route.element);
    if (!next) {
      return;
    }
    const title = translate(next.title, true);
    renderAt("/");
    await user.click(screen.getByRole("link", { name: title }));
    const main = screen.getByRole("main");
    expect(within(main).getByRole("heading", { level: 1 })).toHaveTextContent(title);
    expect(within(main).queryByRole("alert")).not.toBeInTheDocument();
    expect(within(main).getByText("Not on the menu yet")).toBeInTheDocument();
  });

  test("shows the failure again when the user comes back to the page", async () => {
    const user = userEvent.setup();
    renderAt("/doctor");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    await user.click(screen.getByRole("link", { name: "Home" }));
    expect(within(screen.getByRole("main")).getByRole("alert")).toBeInTheDocument();
  });
});
