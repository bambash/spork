import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import type { NotificationEntry } from "../api/types.gen";
import { PrefsProvider } from "../app/prefs";
import { fakeNotification } from "../test/fakeDaemon";
import { INFO_MS, PopupStack } from "./PopupRegion";

// The one-click action of an engine update. The test swaps it for the action below, which keeps its own state, as the card's content does.
vi.mock("./EngineInstallAction", async () => {
  const { useState } = await import("react");
  function SwapAction() {
    const [swapped, setSwapped] = useState(false);
    return swapped ? (
      <p>Installing the engine</p>
    ) : (
      <button type="button" onClick={() => setSwapped(true)}>
        Install now
      </button>
    );
  }
  return { EngineInstallAction: SwapAction };
});

/** The region with a button outside it, as the page has it, and the popups that it shows. */
function regionWith(popups: NotificationEntry[]) {
  return (
    <PrefsProvider>
      <button type="button">Outside</button>
      <PopupStack popups={popups} latest={popups[0] ?? null} onClose={vi.fn()} onExpire={vi.fn()} onOpenList={vi.fn()} />
    </PrefsProvider>
  );
}

/** The region with a button outside it, and the popups in a state, as the page holds them: a popup that closes leaves. */
function Host({ start }: { readonly start: NotificationEntry[] }) {
  const [popups, setPopups] = useState(start);
  return (
    <PrefsProvider>
      <button type="button">Outside</button>
      <PopupStack
        popups={popups}
        latest={popups[0] ?? null}
        onClose={(id) => setPopups((list) => list.filter((entry) => entry.id !== id))}
        onExpire={vi.fn()}
        onOpenList={vi.fn()}
      />
    </PrefsProvider>
  );
}

/** The list item that holds a given title. */
function itemOf(title: string): HTMLElement {
  const item = screen.getByText(title).closest("li");
  if (!item) {
    throw new Error(`no item holds ${title}`);
  }
  return item;
}

function renderStack(popups: NotificationEntry[], latest: NotificationEntry | null = popups[0] ?? null) {
  const onClose = vi.fn();
  const onExpire = vi.fn();
  const onOpenList = vi.fn();
  const { container } = render(
    <PrefsProvider>
      <PopupStack popups={popups} latest={latest} onClose={onClose} onExpire={onExpire} onOpenList={onOpenList} />
    </PrefsProvider>,
  );
  return { onClose, onExpire, onOpenList, container };
}

const info = fakeNotification({
  id: "n-info",
  kind: "download_finished",
  severity: "info",
  target: "models",
  params: { repo: "example/tern-9b", label: "Q4_K_M" },
});

/** The card that holds a given title. */
function cardOf(title: string): HTMLElement {
  const article = screen.getByText(title).closest("article");
  if (!article) {
    throw new Error(`no card holds ${title}`);
  }
  return article;
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("PopupStack", () => {
  test("an info card leaves after 12 seconds", () => {
    const { onExpire } = renderStack([info]);
    act(() => {
      vi.advanceTimersByTime(INFO_MS - 1);
    });
    expect(onExpire).not.toHaveBeenCalled();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(onExpire).toHaveBeenCalledTimes(1);
    expect(onExpire).toHaveBeenCalledWith("n-info");
  });

  test("the pointer holds an info card", () => {
    const { onExpire } = renderStack([info]);
    const article = cardOf("Download finished: example/tern-9b");
    fireEvent.pointerEnter(article);
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(onExpire).not.toHaveBeenCalled();
    fireEvent.pointerLeave(article);
    act(() => {
      vi.advanceTimersByTime(INFO_MS);
    });
    expect(onExpire).toHaveBeenCalledWith("n-info");
  });

  test("the focus holds an info card", () => {
    const { onExpire } = renderStack([info]);
    const close = screen.getByRole("button", { name: "Close" });
    act(() => close.focus());
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(onExpire).not.toHaveBeenCalled();
    act(() => (document.activeElement as HTMLElement).blur());
    act(() => {
      vi.advanceTimersByTime(INFO_MS);
    });
    expect(onExpire).toHaveBeenCalledWith("n-info");
  });

  test("a problem card and a card with an action stay", () => {
    const withAction = fakeNotification({ ...info, id: "n-action", severity: "info", action: "a_later_action" });
    const { onExpire } = renderStack([fakeNotification(), withAction]);
    act(() => {
      vi.advanceTimersByTime(10 * 60_000);
    });
    expect(onExpire).not.toHaveBeenCalled();
  });

  test("Close closes the card and asks to mark it read", () => {
    const { onClose } = renderStack([fakeNotification()]);
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledWith("n-1a2b3c4d");
  });

  test("Escape closes the card that has the focus", () => {
    const newer = fakeNotification({ id: "n-newer", params: { model_name: "Heron 4B", class: "crash" } });
    const { onClose } = renderStack([newer, fakeNotification()]);
    const buttons = screen.getAllByRole("button", { name: "Close" });
    const second = buttons[1];
    if (!second) {
      throw new Error("two cards need two Close buttons");
    }
    act(() => second.focus());
    // The tooltip of Close takes the first Escape, as it does everywhere. The second closes the card that has the focus.
    fireEvent.keyDown(second, { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.keyDown(second, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledWith("n-1a2b3c4d");
  });

  test("without focus, the newest popup is the shown one", () => {
    const newer = fakeNotification({ id: "n-newer", params: { model_name: "Heron 4B", class: "crash" } });
    renderStack([newer, fakeNotification()]);
    expect(itemOf("Heron 4B did not load").hasAttribute("data-shown")).toBe(true);
    expect(itemOf("Mirepoix 9B did not load").hasAttribute("data-shown")).toBe(false);
  });

  test("a newer popup does not hide the one that has the focus", () => {
    const first = fakeNotification({ id: "n-first" });
    const second = fakeNotification({ id: "n-second", params: { model_name: "Heron 4B", class: "crash" } });
    const { rerender } = render(regionWith([first]));
    const close = screen.getByRole("button", { name: "Close" });
    act(() => close.focus());

    rerender(regionWith([second, first]));
    expect(itemOf("Mirepoix 9B did not load").hasAttribute("data-shown")).toBe(true);
    expect(itemOf("Heron 4B did not load").hasAttribute("data-shown")).toBe(false);
    expect(close).toHaveFocus();

    act(() => screen.getByRole("button", { name: "Outside" }).focus());
    expect(itemOf("Heron 4B did not load").hasAttribute("data-shown")).toBe(true);
    expect(itemOf("Mirepoix 9B did not load").hasAttribute("data-shown")).toBe(false);
  });

  test("a card that leaves by a click gives the focus back to the element before it", async () => {
    // user-event waits on a real timer, which a fake one does not fire. The card has no timer of its own.
    vi.useRealTimers();
    const user = userEvent.setup();
    render(<Host start={[fakeNotification()]} />);
    const outside = screen.getByRole("button", { name: "Outside" });
    act(() => outside.focus());
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(outside).toHaveFocus();
  });

  test("a card that leaves by Enter gives the focus back to the element before it", async () => {
    // user-event waits on a real timer, which a fake one does not fire. The card has no timer of its own.
    vi.useRealTimers();
    const user = userEvent.setup();
    render(<Host start={[fakeNotification()]} />);
    const outside = screen.getByRole("button", { name: "Outside" });
    act(() => outside.focus());
    act(() => screen.getByRole("button", { name: "Close" }).focus());
    await user.keyboard("{Enter}");
    expect(outside).toHaveFocus();
  });

  test("a card that leaves by Escape gives the focus back to the element before it", async () => {
    // user-event waits on a real timer, which a fake one does not fire. The card has no timer of its own.
    vi.useRealTimers();
    const user = userEvent.setup();
    render(<Host start={[fakeNotification()]} />);
    const outside = screen.getByRole("button", { name: "Outside" });
    act(() => outside.focus());
    act(() => screen.getByRole("button", { name: "Close" }).focus());
    // The tooltip of Close takes the first Escape, as it does everywhere. The second closes the card.
    await user.keyboard("{Escape}");
    expect(screen.getByText("Mirepoix 9B did not load")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(outside).toHaveFocus();
  });

  test("a focused control that React removes does not keep its card shown", () => {
    // An unknown kind has an Open the list button. The known kind has none, so the re-render removes the focused button.
    const unknown = fakeNotification({ id: "n-first", kind: "from_the_future", params: {} });
    const known = fakeNotification({ id: "n-first" });
    const newer = fakeNotification({ id: "n-second", params: { model_name: "Heron 4B", class: "crash" } });
    const { rerender } = render(regionWith([unknown]));
    act(() => screen.getByRole("button", { name: "Open the list" }).focus());

    rerender(regionWith([known]));
    expect(screen.queryByRole("button", { name: "Open the list" })).not.toBeInTheDocument();

    rerender(regionWith([newer, known]));
    expect(itemOf("Heron 4B did not load").hasAttribute("data-shown")).toBe(true);
    expect(itemOf("Mirepoix 9B did not load").hasAttribute("data-shown")).toBe(false);
    expect(document.querySelector("[data-popups]")?.contains(document.activeElement)).toBe(false);
  });

  test("a focus that came from the body gives back to nothing that was before the region", async () => {
    // user-event waits on a real timer, which a fake one does not fire. The card has no timer of its own.
    vi.useRealTimers();
    const user = userEvent.setup({ delay: null });
    render(<Host start={[fakeNotification()]} />);
    const outside = screen.getByRole("button", { name: "Outside" });
    act(() => outside.focus());
    act(() => screen.getByRole("button", { name: "Close" }).focus());
    // The focus goes to the body, which names no element as the related one. Then it comes back into the card.
    act(() => (document.activeElement as HTMLElement).blur());
    act(() => screen.getByRole("button", { name: "Close" }).focus());
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(outside).not.toHaveFocus();
    expect(document.activeElement).toBe(document.body);
  });


  test("a card whose own content removes its focused button does not hand the focus back when it leaves", async () => {
    const swap = fakeNotification({
      id: "n-swap",
      kind: "engine_update",
      action: "engine_install",
      params: { engine: "tern", engine_name: "Tern", version: "2.0" },
    });
    const { rerender } = render(regionWith([swap]));
    const outside = screen.getByRole("button", { name: "Outside" });
    act(() => outside.focus());
    const install = screen.getByRole("button", { name: "Install now" });
    act(() => install.focus());
    fireEvent.click(install);
    expect(screen.queryByRole("button", { name: "Install now" })).not.toBeInTheDocument();
    // The observer's callback is a microtask: it runs before the card leaves.
    await act(async () => {
      await Promise.resolve();
    });

    rerender(regionWith([]));
    expect(outside).not.toHaveFocus();
    expect(document.querySelector("[data-popups]")).toBeNull();
  });

  test("after its own content removes its focused button, a newer popup is the shown one", async () => {
    const swap = fakeNotification({
      id: "n-swap",
      kind: "engine_update",
      action: "engine_install",
      params: { engine: "tern", engine_name: "Tern", version: "2.0" },
    });
    const newer = fakeNotification({ id: "n-second", params: { model_name: "Heron 4B", class: "crash" } });
    const { rerender } = render(regionWith([swap]));
    act(() => screen.getByRole("button", { name: "Outside" }).focus());
    const install = screen.getByRole("button", { name: "Install now" });
    act(() => install.focus());
    fireEvent.click(install);
    await act(async () => {
      await Promise.resolve();
    });

    rerender(regionWith([newer, swap]));
    expect(itemOf("Heron 4B did not load").hasAttribute("data-shown")).toBe(true);
    expect(document.querySelector("[data-popups]")?.contains(document.activeElement) ?? false).toBe(false);
  });

  test("a card that leaves while the focus is elsewhere moves nothing", () => {
    const { rerender } = render(regionWith([fakeNotification()]));
    const outside = screen.getByRole("button", { name: "Outside" });
    act(() => screen.getByRole("button", { name: "Close" }).focus());
    act(() => outside.focus());
    rerender(regionWith([]));
    expect(outside).toHaveFocus();
  });

  test("the region is named and the focus stays where it was", () => {
    renderStack([fakeNotification()]);
    expect(screen.getByRole("region", { name: "New notifications" })).toBeInTheDocument();
    expect(document.activeElement).toBe(document.body);
    for (const article of document.querySelectorAll("article")) {
      expect(article.hasAttribute("tabindex")).toBe(false);
    }
  });

  test("a problem is read out at once, other news politely", () => {
    const { container } = renderStack([fakeNotification()]);
    const assertive = container.querySelector('[data-live="assertive"]');
    const polite = container.querySelector('[data-live="polite"]');
    expect(assertive).toHaveAttribute("aria-live", "assertive");
    expect(polite).toHaveAttribute("aria-live", "polite");
    expect(assertive).toHaveTextContent(
      "Mirepoix 9B did not load. The Models page has the cause and the next step.",
    );
    expect(polite).toBeEmptyDOMElement();
  });

  test("other news is read out politely and not at once", () => {
    const { container } = renderStack([info]);
    const assertive = container.querySelector('[data-live="assertive"]');
    const polite = container.querySelector('[data-live="polite"]');
    expect(polite).toHaveTextContent("Download finished: example/tern-9b. The model is in the library now.");
    expect(assertive).toBeEmptyDOMElement();
  });

  test("the severity has a name, not only a colour", () => {
    renderStack([fakeNotification()]);
    expect(cardOf("Mirepoix 9B did not load")).toContainElement(screen.getByRole("img", { name: "Failure" }));
  });

  test("an unknown kind shows the general card and opens the list", () => {
    const unknown = fakeNotification({ kind: "from_the_future", params: {} });
    const { onClose, onOpenList } = renderStack([unknown]);
    expect(screen.getByText("Spork has a notice")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "View" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Open the list" }));
    expect(onClose).toHaveBeenCalledWith("n-1a2b3c4d");
    expect(onOpenList).toHaveBeenCalledTimes(1);
  });

  test("a second notification with the same text is read out after the first popup has left", () => {
    const first = fakeNotification({ id: "n-first" });
    const second = fakeNotification({ id: "n-second" });
    const handlers = { onClose: vi.fn(), onExpire: vi.fn(), onOpenList: vi.fn() };
    const view = (popups: NotificationEntry[], latest: NotificationEntry | null) => (
      <PrefsProvider>
        <PopupStack popups={popups} latest={latest} {...handlers} />
      </PrefsProvider>
    );
    const { container, rerender } = render(view([first], first));
    const assertive = (): HTMLElement => container.querySelector('[data-live="assertive"]') as HTMLElement;
    expect(assertive()).toHaveTextContent("Mirepoix 9B did not load.");

    rerender(view([], first));
    expect(assertive()).toBeEmptyDOMElement();

    rerender(view([second], second));
    expect(assertive()).toHaveTextContent("Mirepoix 9B did not load.");
  });

  test("a second notification with the same text while the first is still shown is a new text", () => {
    const first = fakeNotification({ id: "n-first" });
    const second = fakeNotification({ id: "n-second" });
    const handlers = { onClose: vi.fn(), onExpire: vi.fn(), onOpenList: vi.fn() };
    const view = (popups: NotificationEntry[], latest: NotificationEntry | null) => (
      <PrefsProvider>
        <PopupStack popups={popups} latest={latest} {...handlers} />
      </PrefsProvider>
    );
    const { container, rerender } = render(view([first], first));
    const assertive = (): HTMLElement => container.querySelector('[data-live="assertive"]') as HTMLElement;
    const text = assertive().querySelector("span");

    rerender(view([second, first], second));
    expect(assertive()).toHaveTextContent("Mirepoix 9B did not load.");
    expect(assertive().querySelector("span")).not.toBe(text);
  });
});
