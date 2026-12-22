import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Link, Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import type { Engine } from "../../api/types.gen";
import { App } from "../../App";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeEngine, fakeMeta } from "../../test/fakeDaemon";

// Each test starts signed in, with a fake daemon behind the session.
let current: TestApi;

beforeEach(async () => {
  current = await signedInApi();
});

/** Signs in again to a daemon that has the Hub client, for a test of the Discover tab. */
async function withHub(): Promise<void> {
  current.api.stop();
  const daemon = new FakeDaemon();
  daemon.meta = { ...fakeMeta, features: [...fakeMeta.features, "hub"] };
  current = await signedInApi(daemon);
}

/** An engine that Spork does not run on this machine, with invented values. */
const llama: Engine = {
  id: "llamacpp", name: "llama.cpp", formats: ["gguf"], state: "failed", folder: "/engines/llama",
  program: "/engines/llama/llama-server", version: "", problem: "", installations: [],
};

afterEach(() => {
  current.api.stop();
  window.history.replaceState(null, "", "/");
});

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

/** Renders the app at the address of the browser, which the redirects change. */
function renderBrowserAt(path: string) {
  window.history.replaceState(null, "", path);
  return render(<App api={current.api} />);
}

/** Renders the app with a location held in memory, which records the history. */
function renderMemoryAt(path: string) {
  const location = memoryLocation({ path, record: true });
  render(
    <Router hook={location.hook}>
      <App api={current.api} />
    </Router>,
  );
  return location.history;
}

function tabNamed(name: string): HTMLElement {
  return screen.getByRole("tab", { name });
}

/** The panel of a tab, open or not. A hidden panel has no name for the query of a role. */
function panelOf(name: string): HTMLElement {
  const panel = Array.from(document.querySelectorAll<HTMLElement>('[role="tabpanel"]')).find(
    (element) => document.getElementById(element.getAttribute("aria-labelledby") ?? "")?.textContent === name,
  );
  if (!panel) {
    throw new Error(`no panel of the tab ${name}`);
  }
  return panel;
}

function pageHeading(): HTMLElement {
  return within(screen.getByRole("main")).getByRole("heading", { level: 1 });
}

describe("the Models page", () => {
  test.each([
    ["/models", "On this machine", "Models · Spork", "Models"],
    ["/models/discover", "Discover", "Discover · Models · Spork", "Models: Discover"],
    ["/models/engines", "Engines", "Engines · Models · Spork", "Models: Engines"],
  ])("%s opens the %s tab, with the title %s", (path, tab, title, heading) => {
    renderBrowserAt(path);
    expect(tabNamed(tab)).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel", { name: tab })).toBeInTheDocument();
    expect(document.title).toBe(title);
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(pageHeading().textContent).toBe(heading);
  });

  test.each([
    ["/discover", "/models/discover", "Discover"],
    ["/discover?theme=linen", "/models/discover?theme=linen", "Discover"],
    ["/engines", "/models/engines", "Engines"],
    ["/engines?engine=basalt&version=0.10.0", "/models/engines?engine=basalt&version=0.10.0", "Engines"],
    ["/engines#folders", "/models/engines#folders", "Engines"],
    ["/serve", "/models", "On this machine"],
    ["/serve#folders", "/models#folders", "On this machine"],
  ])("the old address %s opens %s, with its query and fragment", (from, to, tab) => {
    renderBrowserAt(from);
    expect(window.location.pathname + window.location.search + window.location.hash).toBe(to);
    expect(tabNamed(tab)).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel", { name: tab })).toBeInTheDocument();
  });

  test.each([
    ["/discover", "/models/discover"],
    ["/engines", "/models/engines"],
  ])("the old address %s is not kept in the history: only %s is", (from, to) => {
    expect(renderMemoryAt(from)).toEqual([to]);
  });

  test("the arrow keys open the next tab and keep the focus on the tab, without a scroll", async () => {
    const user = userEvent.setup();
    renderBrowserAt("/models");
    tabNamed("On this machine").focus();

    const steps: [string, string, string][] = [
      ["{ArrowRight}", "/models/discover", "Discover"],
      ["{ArrowRight}", "/models/engines", "Engines"],
      ["{ArrowRight}", "/models", "On this machine"],
      ["{ArrowLeft}", "/models/engines", "Engines"],
      ["{Home}", "/models", "On this machine"],
      ["{End}", "/models/engines", "Engines"],
    ];
    for (const [key, path, tab] of steps) {
      await user.keyboard(key);
      await waitFor(() => expect(window.location.pathname).toBe(path));
      expect(tabNamed(tab), key).toHaveFocus();
      expect(scrollTo, key).not.toHaveBeenCalled();
    }
  });

  test("a click on a tab keeps the focus on that tab, without a scroll", async () => {
    const user = userEvent.setup();
    renderBrowserAt("/models");
    await user.click(tabNamed("Discover"));
    await waitFor(() => expect(window.location.pathname).toBe("/models/discover"));
    expect(document.activeElement).toBe(tabNamed("Discover"));
    expect(scrollTo).not.toHaveBeenCalled();
  });

  test("an arrow key replaces the history entry, and a click adds one", async () => {
    const user = userEvent.setup();
    const history = renderMemoryAt("/models");
    await user.click(tabNamed("Discover"));
    expect(history).toEqual(["/models", "/models/discover"]);
    await user.keyboard("{ArrowRight}");
    await waitFor(() => expect(history).toEqual(["/models", "/models/engines"]));
    expect(tabNamed("Engines")).toHaveFocus();
  });

  test("after three arrow keys, one Back leaves the Models page", async () => {
    const user = userEvent.setup();
    renderBrowserAt("/");
    await user.click(screen.getByRole("link", { name: "Models" }));
    await waitFor(() => expect(window.location.pathname).toBe("/models"));
    tabNamed("On this machine").focus();
    for (const path of ["/models/discover", "/models/engines", "/models"]) {
      await user.keyboard("{ArrowRight}");
      await waitFor(() => expect(window.location.pathname).toBe(path));
    }
    window.history.back();
    await waitFor(() => expect(window.location.pathname).toBe("/"));
  });

  test("a tap that the browser does not focus keeps the tab and the scroll", async () => {
    renderBrowserAt("/models");
    // fireEvent.click sends the click without the focus, as WebKit does for a tap on a button.
    fireEvent.click(tabNamed("Discover"));
    await waitFor(() => expect(window.location.pathname).toBe("/models/discover"));
    expect(tabNamed("Discover")).toHaveFocus();
    expect(scrollTo).not.toHaveBeenCalled();
  });

  test("a press on the open tab adds no history entry", async () => {
    const user = userEvent.setup();
    const history = renderMemoryAt("/models");
    await user.click(tabNamed("On this machine"));
    expect(history).toEqual(["/models"]);
  });

  test("Back and Forward move between the tabs, and the title takes the focus", async () => {
    const user = userEvent.setup();
    renderBrowserAt("/models");
    await user.click(tabNamed("Discover"));
    await user.click(tabNamed("Engines"));
    expect(window.location.pathname).toBe("/models/engines");

    window.history.back();
    await waitFor(() => expect(window.location.pathname).toBe("/models/discover"));
    expect(tabNamed("Discover")).toHaveAttribute("aria-selected", "true");
    expect(pageHeading()).toHaveFocus();

    window.history.forward();
    await waitFor(() => expect(window.location.pathname).toBe("/models/engines"));
    expect(tabNamed("Engines")).toHaveAttribute("aria-selected", "true");
  });

  test("Add a model opens the Discover tab, and the title takes the focus", async () => {
    const user = userEvent.setup();
    renderBrowserAt("/models");
    const add = await screen.findByRole("button", { name: "Add a model" });
    // The action stands in the heading row of Library, not in the page head.
    expect(within(screen.getByRole("region", { name: "Library" })).getByRole("button", { name: "Add a model" })).toBe(add);
    await user.click(add);
    expect(window.location.pathname).toBe("/models/discover");
    expect(tabNamed("Discover")).toHaveAttribute("aria-selected", "true");
    expect(pageHeading()).toHaveFocus();
    expect(scrollTo).toHaveBeenCalledTimes(1);
  });

  test("a view reads its data only when its tab is open", () => {
    renderBrowserAt("/models");
    expect(screen.getByRole("tabpanel", { name: "On this machine" })).toBeInTheDocument();
    expect(panelOf("Discover")).toBeEmptyDOMElement();
    expect(panelOf("Engines")).toBeEmptyDOMElement();
  });

  test("opening a repo adds a history entry, and Back shows the results without a new search", async () => {
    await withHub();
    const user = userEvent.setup();
    renderBrowserAt("/models/discover");
    await user.click(await screen.findByRole("button", { name: "Search" }));
    await user.click(await screen.findByRole("button", { name: "mapleworks/heron-7b-gguf" }));
    await screen.findByRole("button", { name: "Back to the results" });
    expect(window.location.search).toBe("?repo=mapleworks/heron-7b-gguf");

    // The browser Back leads to the results, with no new search.
    window.history.back();
    await waitFor(() => expect(window.location.search).toBe(""));
    expect(await screen.findByRole("table", { name: "Repos on the Hugging Face Hub" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "mapleworks/heron-7b-gguf" }));
    // The button takes one step back in the history. A replace would leave the results entry behind.
    const back = vi.spyOn(window.history, "back");
    await user.click(await screen.findByRole("button", { name: "Back to the results" }));
    expect(back).toHaveBeenCalledTimes(1);
    back.mockRestore();
    await waitFor(() => expect(window.location.search).toBe(""));
    expect(await screen.findByRole("table", { name: "Repos on the Hugging Face Hub" })).toBeInTheDocument();
    expect(current.daemon.hubRequests.filter((request) => request.path === "/api/v1/hub/search")).toHaveLength(1);
  });

  test("/discover?repo=… opens the repo through the old address", async () => {
    await withHub();
    renderBrowserAt("/discover?repo=mapleworks/heron-7b-gguf");

    expect(await screen.findByRole("button", { name: "Back to the results" })).toBeInTheDocument();
    expect(window.location.pathname + window.location.search).toBe("/models/discover?repo=mapleworks/heron-7b-gguf");
    expect(tabNamed("Discover")).toHaveAttribute("aria-selected", "true");
  });

  test("an engine address opened from the first tab keeps the focus on the engine", async () => {
    current.daemon.engines = [fakeEngine, llama];
    renderBrowserAt("/models/engines");
    await screen.findByRole("button", { name: /^llama\.cpp/ });

    act(() => {
      window.history.pushState(null, "", "/models");
    });
    await waitFor(() => expect(tabNamed("On this machine")).toHaveAttribute("aria-selected", "true"));
    act(() => {
      window.history.pushState(null, "", "/models/engines?engine=llamacpp");
    });

    await waitFor(() => expect(tabNamed("Engines")).toHaveAttribute("aria-selected", "true"));
    await waitFor(() => expect(document.getElementById("engine-llamacpp-button")).toHaveFocus());
    expect(document.getElementById("engine-llamacpp-button")).toHaveAttribute("aria-expanded", "true");
  });

  describe("a step through the history", () => {
    // jsdom has no layout. The spy records each move that the page makes to an engine.
    const scrollIntoView = vi.fn();
    const element = Element.prototype as { scrollIntoView?: unknown };

    beforeEach(() => {
      scrollIntoView.mockClear();
      element.scrollIntoView = scrollIntoView;
    });

    afterEach(() => {
      delete element.scrollIntoView;
    });

    test("Back to an engine address opens the row, and the title takes the focus", async () => {
      current.daemon.engines = [fakeEngine, llama];
      renderBrowserAt("/models/engines?engine=llamacpp");
      await waitFor(() => expect(document.getElementById("engine-llamacpp-button")).toHaveFocus());

      fireEvent.click(screen.getByRole("link", { name: "Doctor" }));
      await waitFor(() => expect(window.location.pathname).not.toBe("/models/engines"));
      scrollIntoView.mockClear();

      act(() => {
        window.history.back();
      });
      await waitFor(() =>
        expect(document.getElementById("engine-llamacpp-button")).toHaveAttribute("aria-expanded", "true"),
      );
      await act(async () => {});
      expect(pageHeading()).toHaveFocus();
      expect(scrollIntoView).not.toHaveBeenCalled();
    });

    test("Back between two engine addresses leaves the focus", async () => {
      current.daemon.engines = [fakeEngine, llama];
      renderBrowserAt("/models/engines");
      await screen.findByRole("button", { name: /^llama\.cpp/ });

      act(() => {
        window.history.pushState(null, "", "/models/engines?engine=llamacpp");
      });
      await waitFor(() => expect(document.getElementById("engine-llamacpp-button")).toHaveFocus());
      act(() => {
        window.history.pushState(null, "", "/models/engines?engine=fake");
      });
      const card = document.getElementById("engine-fake");
      await waitFor(() => expect(card).toHaveFocus());

      act(() => {
        window.history.back();
      });
      // The row is open before and after the step, so the address is what shows the step.
      await waitFor(() => expect(window.location.search).toBe("?engine=llamacpp"));
      await act(async () => {});
      expect(document.getElementById("engine-llamacpp-button")).toHaveAttribute("aria-expanded", "true");
      expect(card).toHaveFocus();
    });

    test("a link, then a Back whose popstate listeners run in the order they were added, moves neither the view nor the focus", async () => {
      // Edge runs the listeners of one popstate in the order in which they were added, and it runs
      // microtasks between them. The router's listener is added before the page mounts. This test records
      // the listeners in that order, then calls each one in its own act, so that the render and the effects
      // of the page run before the next listener.
      current.daemon.engines = [fakeEngine, llama];
      const added: EventListener[] = [];
      const spy = vi.spyOn(window, "addEventListener");
      try {
        renderBrowserAt("/models");
        for (const call of spy.mock.calls) {
          const [type, listener] = call as [string, EventListener];
          if (type === "popstate") {
            added.push(listener);
          }
        }
      } finally {
        spy.mockRestore();
      }
      render(<Link href="/models/engines?engine=llamacpp">Open llama.cpp</Link>);
      fireEvent.click(screen.getByRole("link", { name: "Open llama.cpp" }));
      await waitFor(() => expect(document.getElementById("engine-llamacpp-button")).toHaveFocus());
      render(<Link href="/models">Models home</Link>);
      fireEvent.click(screen.getByRole("link", { name: "Models home" }));
      await waitFor(() => expect(window.location.pathname).toBe("/models"));
      await act(async () => {});
      scrollIntoView.mockClear();

      // The address changes as a step does, with no event, and then the listeners of the step run in turn.
      History.prototype.replaceState.call(window.history, null, "", "/models/engines?engine=llamacpp");
      for (const listener of added) {
        await act(async () => {
          listener(new PopStateEvent("popstate"));
        });
      }
      await act(async () => {});
      expect(scrollIntoView).not.toHaveBeenCalled();
      expect(document.getElementById("engine-llamacpp-button")).not.toHaveFocus();
    });

    test("a link to an engine address, then Back to it, moves neither the view nor the focus", async () => {
      current.daemon.engines = [fakeEngine, llama];
      renderBrowserAt("/models");
      // The product has no link to an engine address, so the test renders one beside the page.
      render(<Link href="/models/engines?engine=llamacpp">Open llama</Link>);
      fireEvent.click(screen.getByRole("link", { name: "Open llama" }));
      await waitFor(() => expect(document.getElementById("engine-llamacpp-button")).toHaveFocus());
      fireEvent.click(screen.getByRole("link", { name: "Doctor" }));
      await waitFor(() => expect(window.location.pathname).not.toBe("/models/engines"));
      scrollIntoView.mockClear();

      act(() => {
        window.history.back();
      });
      await waitFor(() => expect(window.location.search).toBe("?engine=llamacpp"));
      await act(async () => {});
      expect(scrollIntoView).not.toHaveBeenCalled();
      expect(pageHeading()).toHaveFocus();
    });

    test("a View link from one engine to another, then Back, moves neither the view nor the focus", async () => {
      current.daemon.engines = [fakeEngine, llama];
      renderBrowserAt("/models/engines?engine=fake");
      await waitFor(() => expect(document.getElementById("engine-fake")).toHaveFocus());
      render(<Link href="/models/engines?engine=llamacpp">View llama</Link>);
      fireEvent.click(screen.getByRole("link", { name: "View llama" }));
      await waitFor(() => expect(document.getElementById("engine-llamacpp-button")).toHaveFocus());
      scrollIntoView.mockClear();

      act(() => {
        window.history.back();
      });
      await waitFor(() => expect(window.location.search).toBe("?engine=fake"));
      await act(async () => {});
      expect(scrollIntoView).not.toHaveBeenCalled();
      expect(document.getElementById("engine-llamacpp-button")).toHaveFocus();
    });

    test("a View link moves the view and the focus to its engine", async () => {
      current.daemon.engines = [fakeEngine, llama];
      renderBrowserAt("/models/engines");
      await screen.findByRole("button", { name: /^llama\.cpp/ });
      render(<Link href="/models/engines?engine=llamacpp">View llama</Link>);
      fireEvent.click(screen.getByRole("link", { name: "View llama" }));
      await waitFor(() => expect(document.getElementById("engine-llamacpp-button")).toHaveFocus());
      await act(async () => {});
      expect(scrollIntoView).toHaveBeenCalled();
    });

    test("a link to another engine address after a Back moves the view and the focus again", async () => {
      current.daemon.engines = [fakeEngine, llama];
      renderBrowserAt("/models/engines?engine=llamacpp");
      await waitFor(() => expect(document.getElementById("engine-llamacpp-button")).toHaveFocus());
      fireEvent.click(screen.getByRole("link", { name: "Doctor" }));
      await waitFor(() => expect(window.location.pathname).not.toBe("/models/engines"));

      act(() => {
        window.history.back();
      });
      await waitFor(() => expect(window.location.search).toBe("?engine=llamacpp"));
      await act(async () => {});
      scrollIntoView.mockClear();

      // The product has no link to an engine address, so the test renders one beside the page.
      render(<Link href="/models/engines?engine=fake">Go to the fake engine</Link>);
      fireEvent.click(screen.getByRole("link", { name: "Go to the fake engine" }));
      await waitFor(() => expect(window.location.search).toBe("?engine=fake"));
      await waitFor(() => expect(document.getElementById("engine-fake")).toHaveFocus());
      await act(async () => {});
      expect(scrollIntoView).toHaveBeenCalledTimes(1);
    });
  });

  test("an address below the Models page that no tab has says that no page has this address", () => {
    renderBrowserAt("/models/no-such-tab");
    expect(pageHeading()).toHaveTextContent("Page not found");
    expect(screen.getByText("No page has this address")).toBeInTheDocument();
  });
});
