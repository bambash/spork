import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect } from "react";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../api/provider";
import { PLAIN_SPEECH_KEY, PrefsProvider, THEME_KEY } from "../app/prefs";
import { signedInApi, testApi } from "../test/api";
import { FakeDaemon, fakeVitals } from "../test/fakeDaemon";
import { focusableWithin } from "../ui/focus";
import { Status } from "../ui/Badge";
import { Ticket } from "../ui/Ticket";
import { Pass } from "./Pass";
import { isCurrent } from "./Rail";
import { RAIL_QUERY, Shell, type ShellProps } from "./Shell";

// Every style sheet of the workbench, as text.
const sheets = import.meta.glob<string>("../**/*.css", {
  query: "?raw",
  import: "default",
  eager: true,
});

function renderShell(path = "/", props: Partial<Omit<ShellProps, "children">> = {}) {
  const location = memoryLocation({ path, record: true });
  const view = render(
    <Router hook={location.hook}>
      <PrefsProvider>
        <ApiProvider api={testApi().api}>
          <Shell {...props}>
            <p>The page</p>
          </Shell>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return { ...view, history: location.history };
}

const pages = [
  ["Home", "/"],
  ["Chat", "/chat"],
  ["Models", "/models"],
  ["Doctor", "/doctor"],
  ["Bench", "/bench"],
  ["Integrations", "/integrations"],
  ["Settings", "/settings"],
] as const;

describe("Shell", () => {
  test("has the landmarks of a page: banner, navigation and main", () => {
    renderShell();
    expect(screen.getByRole("banner")).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(within(screen.getByRole("main")).getByText("The page")).toBeInTheDocument();
  });

  test("keeps the pass inside the banner, as a group and not as a landmark", () => {
    renderShell();
    const banner = screen.getByRole("banner");
    expect(within(banner).getByRole("group", { name: "Now serving" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Now serving" })).not.toBeInTheDocument();
  });

  test("puts the two preferences in a landmark of their own", () => {
    renderShell();
    const appearance = screen.getByRole("region", { name: "Appearance" });
    expect(within(appearance).getByRole("group", { name: "Theme" })).toBeInTheDocument();
    expect(within(appearance).getByRole("switch", { name: "Plain speech" })).toBeInTheDocument();
    expect(within(screen.getByRole("navigation", { name: "Main" })).queryByRole("switch")).toBeNull();
  });

  test("starts with a link that skips to the page content", () => {
    const { container } = renderShell();
    const first = focusableWithin(container)[0];
    expect(first).toHaveTextContent("Skip to the page content");
    expect(first).toHaveAttribute("href", "#main");
    expect(screen.getByRole("main")).toHaveAttribute("id", "main");
  });

  test("names the product and links it to Home", () => {
    renderShell("/models");
    const home = within(screen.getByRole("banner")).getByRole("link", { name: "Spork: go to Home" });
    expect(home).toHaveAttribute("href", "/");
    expect(home).toHaveTextContent("Spork");
  });

  test("lists the pages in order, with literal labels", () => {
    renderShell();
    const links = within(screen.getByRole("navigation", { name: "Main" })).getAllByRole("link");
    expect(links.map((link) => [link.textContent, link.getAttribute("href")])).toEqual(pages);
  });

  test("groups the pages under headings, like the sections of a menu", () => {
    renderShell();
    const nav = screen.getByRole("navigation", { name: "Main" });
    const groups = within(nav)
      .getAllByRole("list")
      .map((list) => [
        list.getAttribute("aria-labelledby")
          ? document.getElementById(list.getAttribute("aria-labelledby") ?? "")?.textContent
          : null,
        within(list).getAllByRole("link").length,
      ]);
    expect(groups).toEqual([
      ["Service", 2],
      ["Provisions", 1],
      ["Measures", 2],
      ["House", 2],
    ]);
  });

  test.each(pages)("marks %s as the current page at %s", (label, path) => {
    renderShell(path);
    const nav = screen.getByRole("navigation", { name: "Main" });
    const current = within(nav)
      .getAllByRole("link")
      .filter((link) => link.getAttribute("aria-current") === "page");
    expect(current.map((link) => link.textContent)).toEqual([label]);
  });

  test.each(["/models/discover", "/models/engines"])("marks Models as the current page at %s", (path) => {
    renderShell(path);
    const nav = screen.getByRole("navigation", { name: "Main" });
    const current = within(nav)
      .getAllByRole("link")
      .filter((link) => link.getAttribute("aria-current") === "page");
    expect(current.map((link) => link.textContent)).toEqual(["Models"]);
  });

  test("marks no entry of the rail at /usage, which is not in the rail", () => {
    renderShell("/usage");
    const nav = screen.getByRole("navigation", { name: "Main" });
    const current = within(nav)
      .getAllByRole("link")
      .filter((link) => link.getAttribute("aria-current") === "page");
    expect(current).toEqual([]);
  });

  test("goes to a page without a reload", async () => {
    const user = userEvent.setup();
    const { history } = renderShell();
    await user.click(screen.getByRole("link", { name: "Doctor" }));
    expect(history).toEqual(["/", "/doctor"]);
    expect(screen.getByRole("link", { name: "Doctor" })).toHaveAttribute("aria-current", "page");
  });

  test("shows the empty pass", () => {
    renderShell();
    const pass = screen.getByRole("group", { name: "Now serving" });
    expect(within(pass).getByText("The kitchen is closed")).toBeInTheDocument();
    expect(within(pass).getByText("Not generating")).toBeInTheDocument();
  });

  test("passes the generating state to the pass", () => {
    const { hook } = memoryLocation({ path: "/" });
    render(
      <Router hook={hook}>
        <PrefsProvider>
          <ApiProvider api={testApi().api}>
            <Shell generating>
              <p>The page</p>
            </Shell>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    const pass = screen.getByRole("group", { name: "Now serving" });
    expect(within(pass).getByText("Generating")).toBeInTheDocument();
  });

  test("speaks plainly with plain speech", () => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    renderShell();
    const pass = screen.getByRole("group", { name: "Loaded models" });
    expect(within(pass).getByText("Nothing is loaded")).toBeInTheDocument();
    expect(screen.queryByText("The kitchen is closed")).not.toBeInTheDocument();
    expect(screen.getByText("Serving")).toBeInTheDocument();
    expect(screen.getByText("Models and engines")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Light" })).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Dark" })).toBeInTheDocument();
    // The labels of the pages are literal in both modes.
    expect(screen.getByRole("link", { name: "Doctor" })).toBeInTheDocument();
  });

  test("switches plain speech from the rail, and keeps the choice", async () => {
    const user = userEvent.setup();
    renderShell();
    await user.click(screen.getByRole("switch", { name: "Plain speech" }));
    expect(screen.getByText("Nothing is loaded")).toBeInTheDocument();
    expect(window.localStorage.getItem(PLAIN_SPEECH_KEY)).toBe("1");
    await user.click(screen.getByRole("switch", { name: "Plain speech" }));
    expect(screen.getByText("The kitchen is closed")).toBeInTheDocument();
    expect(window.localStorage.getItem(PLAIN_SPEECH_KEY)).toBeNull();
  });

  test("offers the three themes, and follows the system at first", () => {
    renderShell();
    const group = screen.getByRole("group", { name: "Theme" });
    expect(within(group).getAllByRole("radio").map((radio) => radio.parentElement?.textContent)).toEqual([
      "System",
      "Linen",
      "Cast iron",
    ]);
    expect(within(group).getByRole("radio", { name: "System" })).toBeChecked();
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
  });

  test("applies a theme at once and keeps the choice", async () => {
    const user = userEvent.setup();
    renderShell();
    await user.click(screen.getByRole("radio", { name: "Cast iron" }));
    expect(document.documentElement).toHaveAttribute("data-theme", "cast-iron");
    expect(window.localStorage.getItem(THEME_KEY)).toBe("cast-iron");

    await user.click(screen.getByRole("radio", { name: "Linen" }));
    expect(document.documentElement).toHaveAttribute("data-theme", "linen");

    await user.click(screen.getByRole("radio", { name: "System" }));
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
    expect(window.localStorage.getItem(THEME_KEY)).toBeNull();
  });
});

describe("the navigation drawer", () => {
  // The button shows only in a narrow window. The style sheet hides it here,
  // and a hidden button has no name to find it by, so the tests find it by
  // its text.
  function openButton(): HTMLElement {
    const button = within(screen.getByRole("banner")).getByText("Navigation").closest("button");
    if (!button) {
      throw new Error("the masthead has no navigation button");
    }
    return button;
  }

  test("is closed at first, and its button says so", () => {
    renderShell();
    expect(openButton()).toHaveAttribute("aria-expanded", "false");
    expect(openButton()).toHaveAttribute("aria-haspopup", "dialog");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  test("opens with the navigation inside", async () => {
    const user = userEvent.setup();
    renderShell("/doctor");
    await user.click(openButton());
    const drawer = screen.getByRole("dialog", { name: "Navigation" });
    const nav = within(drawer).getByRole("navigation", { name: "Main" });
    expect(within(nav).getAllByRole("link")).toHaveLength(pages.length);
    expect(within(nav).getByRole("link", { name: "Doctor" })).toHaveAttribute("aria-current", "page");
    expect(within(drawer).getByRole("group", { name: "Theme" })).toBeInTheDocument();
  });

  test("closes when the user picks a page", async () => {
    const user = userEvent.setup();
    const { history } = renderShell();
    await user.click(openButton());
    const drawer = screen.getByRole("dialog", { name: "Navigation" });
    await user.click(within(drawer).getByRole("link", { name: "Bench" }));
    expect(history).toEqual(["/", "/bench"]);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  // The return of the focus is tested with the dialog itself. Here the style
  // sheet hides the button, and a hidden button cannot take the focus.
  test("closes on Escape, and its button says so", async () => {
    const user = userEvent.setup();
    renderShell();
    await user.click(openButton());
    expect(openButton()).toHaveAttribute("aria-expanded", "true");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(openButton()).toHaveAttribute("aria-expanded", "false");
  });

  test("closes from its close button", async () => {
    const user = userEvent.setup();
    renderShell();
    await user.click(openButton());
    const drawer = screen.getByRole("dialog", { name: "Navigation" });
    await user.click(within(drawer).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  // jsdom does no layout, so this reads the structure that the layout needs.
  test("keeps the rail in a box of its own, beside the readings", async () => {
    const user = userEvent.setup();
    renderShell();
    await user.click(openButton());
    const drawer = screen.getByRole("dialog", { name: "Navigation" });
    const machine = within(drawer).getByRole("link", { name: /^Machine/ });
    const rail = within(drawer).getByRole("navigation", { name: "Main" }).parentElement;
    const box = rail?.parentElement;
    expect(box).not.toBe(machine.parentElement);
    expect(box?.parentElement).toBe(machine.parentElement);
    expect(box).not.toContainElement(machine);
  });

  test("reaches every page, then the sign-out, then the readings with Tab", async () => {
    const user = userEvent.setup();
    renderShell("/", { version: "0.9.4", onSignOut: () => undefined });
    await user.click(openButton());
    const drawer = screen.getByRole("dialog", { name: "Navigation" });
    const stops = focusableWithin(drawer);
    const links = within(within(drawer).getByRole("navigation", { name: "Main" })).getAllByRole("link");
    expect(stops.filter((stop) => links.includes(stop))).toEqual(links);
    expect(stops.slice(-2)).toEqual([
      within(drawer).getByRole("button", { name: "Sign out" }),
      within(drawer).getByRole("link", { name: /^Machine/ }),
    ]);
  });
});

describe("isCurrent", () => {
  test.each([
    ["/", "/", true],
    ["/models", "/", false],
    ["/models", "/models", true],
    ["/models/sample-chat-12b", "/models", true],
    ["/models/discover", "/models", true],
    ["/discover", "/models", false],
    ["/models-old", "/models", false],
    ["/serve", "/models", false],
  ])("at %s the route %s is current: %s", (location, path, expected) => {
    expect(isCurrent(location, path)).toBe(expected);
  });
});

describe("the width where the rail becomes a drawer", () => {
  // The script closes the drawer where RAIL_QUERY starts to match. The style
  // sheets must draw the drawer at every other width, and at no width that
  // matches. A query such as `(max-width: 56.24rem)` would leave a gap.
  const narrow = `@media not all and ${RAIL_QUERY}`;

  function queriesAtTheBreakpoint(css: string): string[] {
    const width = /[\d.]+rem/.exec(RAIL_QUERY)?.[0] ?? "";
    const whole = Number.parseFloat(width);
    return [...css.matchAll(/@media[^{]+/g)]
      .map((match) => match[0].trim())
      .filter((query) =>
        [...query.matchAll(/([\d.]+)rem/g)].some(
          (size) => Math.abs(Number.parseFloat(size[1] ?? "") - whole) < 0.5,
        ),
      );
  }

  test("is one query in the script and in every style sheet", () => {
    const found = Object.entries(sheets).flatMap(([path, css]) =>
      queriesAtTheBreakpoint(css).map((query) => `${path.slice(path.lastIndexOf("/") + 1)}: ${query}`),
    );
    expect(found.sort()).toEqual([`Home.module.css: ${narrow}`, `Shell.module.css: ${narrow}`]);
  });

  test("the scan finds a query that leaves a gap", () => {
    expect(queriesAtTheBreakpoint("@media (max-width: 56.24rem) { a { b: c } }")).toEqual([
      "@media (max-width: 56.24rem)",
    ]);
    expect(queriesAtTheBreakpoint("@media (max-width: 40rem) { a { b: c } }")).toEqual([]);
  });
});

describe("Pass", () => {
  test("hangs a ticket for each loaded model, and drops the empty line", () => {
    render(
      <Pass generating>
        <Ticket compact number="014" title="sample-chat-12b" status={<Status tone="live">Generating</Status>} />
        <Ticket compact number="015" title="sample-code-7b" status={<Status tone="good">Ready</Status>} />
      </Pass>,
    );
    const pass = screen.getByRole("group", { name: "Now serving" });
    expect(within(pass).getAllByRole("listitem")).toHaveLength(2);
    expect(within(pass).getAllByRole("article")).toHaveLength(2);
    expect(screen.queryByText("The kitchen is closed")).not.toBeInTheDocument();
  });

  test("lights the pilot light only while a model generates", () => {
    const { rerender } = render(<Pass />);
    expect(screen.getByText("Not generating")).toBeInTheDocument();
    rerender(<Pass generating />);
    expect(screen.queryByText("Not generating")).not.toBeInTheDocument();
    expect(screen.getAllByText("Generating").length).toBeGreaterThan(0);
  });

  test("keeps the tickets that stay when one model unloads", () => {
    // A ticket that is built again would play its arrival again.
    const built: string[] = [];
    function Order({ name }: { readonly name: string }) {
      useEffect(() => {
        built.push(name);
      }, [name]);
      return <Ticket compact number="1" title={name} status={<Status tone="good">Ready</Status>} />;
    }

    const { rerender } = render(
      <Pass>
        <Order key="chat" name="sample-chat-12b" />
        <Order key="code" name="sample-code-7b" />
        <Order key="vision" name="sample-vision-4b" />
      </Pass>,
    );
    expect(built).toEqual(["sample-chat-12b", "sample-code-7b", "sample-vision-4b"]);

    rerender(
      <Pass>
        <Order key="code" name="sample-code-7b" />
        <Order key="vision" name="sample-vision-4b" />
      </Pass>,
    );
    expect(screen.getAllByRole("article")).toHaveLength(2);
    expect(built).toEqual(["sample-chat-12b", "sample-code-7b", "sample-vision-4b"]);
  });

  test("keeps the tickets a list for every screen reader", () => {
    render(
      <Pass>
        <Ticket compact number="014" title="sample-chat-12b" status={<Status tone="good">Ready</Status>} />
      </Pass>,
    );
    expect(screen.getByRole("list")).toHaveAttribute("role", "list");
  });

  test("puts no heading into the masthead, before the title of the page", () => {
    render(
      <Pass>
        <Ticket compact number="014" title="sample-chat-12b" status={<Status tone="good">Ready</Status>} />
      </Pass>,
    );
    expect(screen.queryByRole("heading")).not.toBeInTheDocument();
  });
});

describe("Shell with tickets", () => {
  test("hangs the tickets it is given on the pass", () => {
    render(
      <Router hook={memoryLocation({ path: "/" }).hook}>
        <PrefsProvider>
          <ApiProvider api={testApi().api}>
            <Shell tickets={[<Ticket key="a" compact number="1" title="Sample model" status="Ready" />]}>
              <p>The page</p>
            </Shell>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    const pass = screen.getByRole("group", { name: "Now serving" });
    expect(within(pass).getAllByRole("listitem")).toHaveLength(1);
    expect(within(pass).getByText("Sample model")).toBeInTheDocument();
  });
});

describe("the machine readings", () => {
  // The rail breakpoint decides where the readings are. Other tests of the
  // shell have no matchMedia here, so the window counts as wide.
  const original = window.matchMedia;
  afterEach(() => {
    window.matchMedia = original;
  });

  function stubWidth(wide: boolean): void {
    window.matchMedia = ((query: string) => ({
      matches: query === RAIL_QUERY ? wide : false,
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
    })) as unknown as typeof window.matchMedia;
  }

  async function renderWithSample() {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ at: new Date().toISOString() })];
    const made = await signedInApi(daemon);
    render(
      <Router hook={memoryLocation({ path: "/" }).hook}>
        <PrefsProvider>
          <ApiProvider api={made.api}>
            <Shell>
              <p>The page</p>
            </Shell>
          </ApiProvider>
        </PrefsProvider>
      </Router>,
    );
    return made;
  }

  test("sits in the pass in a wide window, with all three readings", async () => {
    stubWidth(true);
    const made = await renderWithSample();
    const link = within(screen.getByRole("banner")).getByRole("link", { name: /^Machine/ });
    await waitFor(() => expect(link.getAttribute("aria-label")).toContain("GPU use 37%"));
    expect(link.getAttribute("aria-label")).toContain("Windows RAM");
    made.api.stop();
  });

  test("is not in the header below the breakpoint, and the open drawer shows it with all three", async () => {
    stubWidth(false);
    const made = await renderWithSample();
    expect(within(screen.getByRole("banner")).queryByRole("link", { name: /^Machine/ })).toBeNull();

    const user = userEvent.setup();
    const button = within(screen.getByRole("banner")).getByText("Navigation").closest("button");
    if (!button) {
      throw new Error("the masthead has no navigation button");
    }
    await user.click(button);
    const drawer = screen.getByRole("dialog", { name: "Navigation" });
    const link = within(drawer).getByRole("link", { name: /^Machine/ });
    await waitFor(() => expect(link.getAttribute("aria-label")).toContain("GPU use 37%"));
    expect(link.getAttribute("aria-label")).toContain("Windows RAM 12");
    made.api.stop();
  });
});
