import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { App } from "./App";
import { nav } from "./app/nav";
import { routeById, routes, staysOnPage } from "./app/routes";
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

function renderAt(path: string) {
  const location = memoryLocation({ path, record: true });
  const view = render(
    <Router hook={location.hook}>
      <App api={current.api} />
    </Router>,
  );
  return { ...view, history: location.history };
}

function pageTitle(): HTMLElement {
  return within(screen.getByRole("main")).getByRole("heading", { level: 1 });
}

const LANDMARK_ROLES = [
  "banner",
  "navigation",
  "main",
  "region",
  "complementary",
  "contentinfo",
  "search",
  "form",
] as const;

function nameOf(element: HTMLElement): string {
  const label = element.getAttribute("aria-label");
  if (label) {
    return label;
  }
  const ids = element.getAttribute("aria-labelledby")?.split(/\s+/) ?? [];
  return ids
    .map((id) => document.getElementById(id)?.textContent ?? "")
    .join(" ")
    .trim();
}

function landmarks(): HTMLElement[] {
  return LANDMARK_ROLES.flatMap((role) => screen.queryAllByRole(role));
}

// One line for each landmark: its role and its name, as a screen reader
// lists them.
function landmarkList(): string[] {
  return LANDMARK_ROLES.flatMap((role) =>
    screen.queryAllByRole(role).map((element) => `${role}: ${nameOf(element)}`),
  );
}

// Every element that holds text of its own, except the link that skips to the
// page content: it comes before the landmarks on purpose.
function elementsWithText(): HTMLElement[] {
  const found = new Set<HTMLElement>();
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const parent = node.parentElement;
    if (parent && node.textContent?.trim() && !parent.closest('a[href="#main"]')) {
      found.add(parent);
    }
  }
  return [...found];
}

// jsdom has no scrolling. The app asks for the top of the page after a
// navigation, and the tests watch that request.
const scrollTo = vi.fn();

beforeEach(() => {
  scrollTo.mockClear();
  vi.stubGlobal("scrollTo", scrollTo);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("App", () => {
  test("shows Home at the root, inside the shell", () => {
    renderAt("/");
    expect(pageTitle()).toHaveTextContent("Home");
    expect(screen.getByText("The kitchen, at a glance")).toBeInTheDocument();
    expect(screen.getByRole("banner")).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(document.title).toBe("Home · Spork");
  });

  test("has one main heading on every page", () => {
    for (const route of routes.filter((entry) => entry.id !== "gallery")) {
      const { unmount } = renderAt(route.path);
      expect(screen.getAllByRole("heading", { level: 1 }), route.id).toHaveLength(1);
      unmount();
    }
  });

  const productPages = routes.filter((entry) => entry.id !== "gallery");

  test("gives each landmark of a page a role and a name that no other one has", () => {
    for (const route of productPages) {
      const { unmount } = renderAt(route.path);
      const names = landmarkList();
      expect(names.length, route.id).toBeGreaterThanOrEqual(4);
      expect(new Set(names).size, `${route.id}: ${names.join(", ")}`).toBe(names.length);
      unmount();
    }
  });

  test("keeps all the text of a page inside a landmark", () => {
    for (const route of productPages) {
      const { unmount } = renderAt(route.path);
      const inside = landmarks();
      const outside = elementsWithText().filter(
        (element) => !inside.some((landmark) => landmark.contains(element)),
      );
      expect(
        outside.map((element) => element.textContent),
        route.id,
      ).toEqual([]);
      unmount();
    }
  });

  const notBuilt = routes.filter((route) => !route.element);

  test("has no page that is not built yet", () => {
    // Every page has an element now, so the shared "not built yet" page shows for no route.
    expect(notBuilt).toEqual([]);
  });

  test.each(notBuilt.map((route) => [route.path, route] as const))(
    "%s says honestly that it is not built yet",
    (path, route) => {
      renderAt(path);
      const main = screen.getByRole("main");
      expect(pageTitle()).toHaveTextContent(translate(route.title, false));
      expect(within(main).getByText(translate(route.strapline, false))).toBeInTheDocument();
      expect(within(main).getByText("Not on the menu yet")).toBeInTheDocument();
      expect(within(main).getByText("Planned content:")).toBeInTheDocument();
      expect(within(main).getByText(translate(route.summary, false))).toBeInTheDocument();
      expect(within(main).getByRole("link", { name: "Back to Home" })).toHaveAttribute("href", "/");
      expect(document.title).toBe(`${translate(route.title, false)} · Spork`);
      // The page shows no pretend content: no table, no figure, no control.
      expect(within(main).queryByRole("table")).not.toBeInTheDocument();
      expect(within(main).queryByRole("button")).not.toBeInTheDocument();
      expect(main.textContent).not.toMatch(/\d/);
    },
  );

  test("every page of the navigation has a route that renders", () => {
    for (const entry of nav) {
      const route = routeById(entry.route);
      expect(route, entry.route).toBeDefined();
      const { unmount } = renderAt(route?.path ?? "/");
      expect(pageTitle()).toHaveTextContent(translate(route?.title ?? "nav.home", false));
      unmount();
    }
  });

  test("shows the literal twins with plain speech", () => {
    const unbuilt = notBuilt[0];
    if (!unbuilt) {
      return;
    }
    window.history.replaceState(null, "", "/?plain=1");
    renderAt(unbuilt.path);
    const main = screen.getByRole("main");
    expect(within(main).getByText(translate(unbuilt.strapline, true))).toBeInTheDocument();
    expect(within(main).getByText("Not built yet")).toBeInTheDocument();
    expect(screen.queryByText(translate(unbuilt.strapline, false))).not.toBeInTheDocument();
    expect(screen.queryByText("Not on the menu yet")).not.toBeInTheDocument();
  });

  test("says plainly that an address has no page", () => {
    renderAt("/no-such-page");
    const main = screen.getByRole("main");
    expect(pageTitle()).toHaveTextContent("Page not found");
    expect(within(main).getByText("No page has this address")).toBeInTheDocument();
    expect(within(main).getByRole("link", { name: "Back to Home" })).toHaveAttribute("href", "/");
    expect(document.title).toBe("Page not found · Spork");
    // No page of the navigation claims the address.
    const current = screen
      .getAllByRole("link")
      .filter((link) => link.getAttribute("aria-current") === "page");
    expect(current).toEqual([]);
  });

  test("treats an address under a page that has no routes of its own as not found", () => {
    renderAt("/models/sample-chat-12b");
    expect(pageTitle()).toHaveTextContent("Page not found");
  });

  test("an old address of Serve shows Models, and the address of Serve is not kept in the history", async () => {
    const { history } = renderAt("/serve");
    await waitFor(() => expect(pageTitle()).toHaveTextContent("Models"));
    expect(history).not.toContain("/serve");
    expect(history.at(-1)).toBe("/models");
  });

  test("keeps the focus where the browser put it on the first load", () => {
    renderAt("/doctor");
    expect(document.body).toHaveFocus();
    expect(scrollTo).not.toHaveBeenCalled();
  });

  test("after a navigation, starts at the top and gives the focus to the page title", async () => {
    const user = userEvent.setup();
    const { history } = renderAt("/");
    await user.click(screen.getByRole("link", { name: "Doctor" }));

    expect(history).toEqual(["/", "/doctor"]);
    expect(pageTitle()).toHaveTextContent("Doctor");
    expect(pageTitle()).toHaveFocus();
    expect(scrollTo).toHaveBeenCalledWith(0, 0);
    expect(document.title).toBe("Doctor · Spork");
    // The strapline beside the title. The grade card of the page has the same words.
    expect(pageTitle().parentElement).toHaveTextContent("Health inspection");
  });

  test("goes back to Home from a page that is not built yet", async () => {
    const user = userEvent.setup();
    const page = routes.find((route) => !route.element);
    if (!page) {
      return;
    }
    renderAt(page.path);
    await user.click(within(screen.getByRole("main")).getByRole("link", { name: "Back to Home" }));
    expect(pageTitle()).toHaveTextContent("Home");
    expect(pageTitle()).toHaveFocus();
  });

  test("uses the address of the browser when no router wraps it", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "/models/engines");
    render(<App api={current.api} />);
    expect(pageTitle()).toHaveTextContent("Engines");

    await user.click(screen.getByRole("link", { name: "Bench" }));
    expect(window.location.pathname).toBe("/bench");
    expect(pageTitle()).toHaveTextContent("Bench");
    expect(scrollTo).toHaveBeenCalledTimes(1);
  });

  test("keeps the scroll position of the browser for a step through the history", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "/");
    render(<App api={current.api} />);
    await user.click(screen.getByRole("link", { name: "Bench" }));
    expect(scrollTo).toHaveBeenCalledTimes(1);

    window.history.back();
    await waitFor(() => expect(pageTitle()).toHaveTextContent("Home"));
    expect(scrollTo).toHaveBeenCalledTimes(1);
    expect(pageTitle()).toHaveFocus();
  });

  test("starts the next page at the top after a link to a part of the same page", async () => {
    const user = userEvent.setup();
    window.history.replaceState(null, "", "/");
    render(<App api={current.api} />);

    // A browser fires this event for a link such as the skip link. The page
    // stays the same, so it is no step through the history.
    window.dispatchEvent(new PopStateEvent("popstate"));
    expect(pageTitle()).toHaveTextContent("Home");

    await user.click(screen.getByRole("link", { name: "Bench" }));
    expect(pageTitle()).toHaveTextContent("Bench");
    expect(scrollTo).toHaveBeenCalledTimes(1);
    expect(scrollTo).toHaveBeenCalledWith(0, 0);
  });
});

describe("the gallery", () => {
  test("is at /_gallery, outside the navigation, and shows every part without an error", async () => {
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    const warnings = vi.spyOn(console, "warn").mockImplementation(() => {});
    renderAt("/_gallery");

    expect(pageTitle()).toHaveTextContent("Gallery");
    const main = screen.getByRole("main");
    // The gallery loads on demand.
    for (const section of [
      "Colour",
      "Contrast",
      "Type",
      "Measures",
      "Mark",
      "Icons",
      "Buttons and links",
      "Fields",
      "Choices",
      "Labels",
      "Surfaces and lists",
      "Tables and tabs",
      "Notices and dialogs",
      "The pass and tickets",
      "The plate and meters",
      "Grade card",
    ]) {
      expect(await within(main).findByRole("region", { name: section })).toBeInTheDocument();
    }

    const inNav = within(screen.getByRole("navigation", { name: "Main" }))
      .getAllByRole("link")
      .map((link) => link.getAttribute("href"));
    expect(inNav).not.toContain("/_gallery");

    // Every component rendered in every state. React reports a broken one here.
    expect(errors.mock.calls).toEqual([]);
    expect(warnings.mock.calls).toEqual([]);
    errors.mockRestore();
    warnings.mockRestore();
  });

  test("says in its first lines that its models and readings are sample data", async () => {
    // The gallery ships in the release. A user who finds it must not take a
    // sample for a fact about the machine.
    renderAt("/_gallery");
    const main = screen.getByRole("main");
    const index = await within(main).findByRole("navigation", { name: "Sections of the gallery" });
    const lines = within(main).getByText(/are sample data/);
    expect(lines).toHaveTextContent(
      "All gallery models, engines and readings are sample data. No local data is read.",
    );
    // Nothing of the gallery comes before these lines: not the index, and no section.
    const after = (other: Element): boolean =>
      (lines.compareDocumentPosition(other) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
    expect(after(index)).toBe(true);
    for (const region of within(main).getAllByRole("region")) {
      expect(after(region)).toBe(true);
    }
  });

  test("lists every colour token and marks no contrast pair as failing", async () => {
    renderAt("/_gallery");
    const main = screen.getByRole("main");
    const colours = await within(main).findByRole("table", { name: /colour tokens/i });
    for (const token of ["--paper", "--surface", "--ink", "--ink-2", "--rule", "--copper", "--basil", "--saffron", "--beet", "--slate"]) {
      expect(within(colours).getByText(token)).toBeInTheDocument();
    }
    const contrast = within(main).getByRole("table", { name: /contrast/i });
    expect(within(contrast).getAllByRole("row").length).toBeGreaterThan(50);
    expect(within(contrast).queryByRole("img", { name: /fail|short/i })).not.toBeInTheDocument();
  });
});

describe("the chat page and its title", () => {
  test("has a hidden title, and the tab is named after it", () => {
    renderAt("/chat");
    expect(pageTitle()).toHaveTextContent("Chat");
    expect(pageTitle()).toHaveClass("visually-hidden");
    expect(document.title).toBe("Chat · Spork");
    expect(screen.queryByText("Talk to a loaded model")).not.toBeInTheDocument();
  });

  test("a navigation to the chat page gives its hidden title the focus", async () => {
    const user = userEvent.setup();
    renderAt("/");
    await user.click(screen.getByRole("link", { name: "Chat" }));
    expect(pageTitle()).toHaveTextContent("Chat");
    expect(pageTitle()).toHaveFocus();
  });
});

describe("the chat page and its address", () => {
  test("says that an address with two parameters after the page has no page", () => {
    renderAt("/chat/c-0123456789abcdef/extra");
    expect(pageTitle()).toHaveTextContent("Page not found");
  });

  test("a change from the new conversation to a kept one moves neither the focus nor the scroll position", async () => {
    window.history.replaceState(null, "", "/chat");
    render(<App api={current.api} />);
    expect(pageTitle()).toHaveTextContent("Chat");
    scrollTo.mockClear();

    act(() => {
      window.history.replaceState(null, "", "/chat/c-0123456789abcdef");
    });

    expect(scrollTo).not.toHaveBeenCalled();
    expect(pageTitle()).not.toHaveFocus();
  });

  test("names the pages that take parameters, and no others", () => {
    expect(staysOnPage("/chat", "/chat/c-0123456789abcdef")).toBe(true);
    expect(staysOnPage("/chat/c-0123456789abcdef", "/chat")).toBe(true);
    expect(staysOnPage("/chat", "/serve")).toBe(false);
    expect(staysOnPage("/serve", "/serve/x")).toBe(false);
  });
});
