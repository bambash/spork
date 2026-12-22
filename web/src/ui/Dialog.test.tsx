import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useRef, useState } from "react";
import { describe, expect, test, vi } from "vitest";

import { Button } from "./Button";
import { Dialog, type DialogProps } from "./Dialog";
import { focusableWithin } from "./focus";
import { TextField } from "./TextField";

interface HarnessProps {
  readonly kind?: DialogProps["kind"];
  readonly focusField?: boolean;
  readonly onClose?: () => void;
}

// A page with one button that opens a dialog with a field and two buttons.
function Harness({ kind = "dialog", focusField = false, onClose }: HarnessProps) {
  const [open, setOpen] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const close = (): void => {
    onClose?.();
    setOpen(false);
  };
  return (
    <>
      <Button onClick={() => setOpen(true)}>Rename</Button>
      <Button>Another control</Button>
      <Dialog
        open={open}
        onClose={close}
        title="Rename the model"
        kind={kind}
        {...(focusField ? { initialFocus: field } : {})}
        actions={
          <>
            <Button onClick={close}>Cancel</Button>
            <Button variant="primary" onClick={close}>
              Save
            </Button>
          </>
        }
      >
        <TextField ref={field} label="Alias" defaultValue="sample-chat" />
      </Dialog>
    </>
  );
}

async function openDialog(props: HarnessProps = {}) {
  const user = userEvent.setup();
  render(<Harness {...props} />);
  const opener = screen.getByRole("button", { name: "Rename" });
  await user.click(opener);
  return { user, opener };
}

describe("Dialog", () => {
  test("renders nothing while it is closed", () => {
    render(<Harness />);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  test("opens as a modal dialog that its title names", async () => {
    await openDialog();
    const dialog = screen.getByRole("dialog", { name: "Rename the model" });
    expect(dialog).toHaveAttribute("aria-modal", "true");
    expect(dialog).toHaveAttribute("open");
  });

  test("takes the focus when it opens", async () => {
    await openDialog();
    expect(screen.getByRole("dialog")).toHaveFocus();
  });

  test("gives the focus to the element the caller names", async () => {
    await openDialog({ focusField: true });
    expect(screen.getByRole("textbox", { name: "Alias" })).toHaveFocus();
  });

  test("keeps Tab inside: after the last control comes the first", async () => {
    await openDialog();
    const dialog = screen.getByRole("dialog");
    const items = focusableWithin(dialog);
    const first = items[0];
    const last = items[items.length - 1];
    expect(items.length).toBe(4);
    expect(first).toHaveAccessibleName("Close");
    expect(last).toHaveAccessibleName("Save");

    last?.focus();
    fireEvent.keyDown(dialog, { key: "Tab" });
    expect(first).toHaveFocus();
  });

  test("keeps Shift+Tab inside: before the first control comes the last", async () => {
    await openDialog();
    const dialog = screen.getByRole("dialog");
    const items = focusableWithin(dialog);

    items[0]?.focus();
    fireEvent.keyDown(dialog, { key: "Tab", shiftKey: true });
    expect(items[items.length - 1]).toHaveFocus();

    // The dialog itself has the focus right after it opens.
    dialog.focus();
    fireEvent.keyDown(dialog, { key: "Tab", shiftKey: true });
    expect(items[items.length - 1]).toHaveFocus();
  });

  test("leaves Tab alone between two controls inside", async () => {
    await openDialog();
    const dialog = screen.getByRole("dialog");
    const items = focusableWithin(dialog);
    items[1]?.focus();
    const event = fireEvent.keyDown(dialog, { key: "Tab" });
    // fireEvent returns false when the handler prevented the default action.
    expect(event).toBe(true);
    expect(items[1]).toHaveFocus();
  });

  test("closes on Escape and returns the focus to the control that opened it", async () => {
    const onClose = vi.fn();
    const { user, opener } = await openDialog({ onClose });
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(opener).toHaveFocus();
  });

  test("closes from the close button and returns the focus", async () => {
    const { user, opener } = await openDialog();
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(opener).toHaveFocus();
  });

  test("gives the focus back without a scroll", async () => {
    const { user, opener } = await openDialog();
    const focus = vi.spyOn(opener, "focus");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(focus).toHaveBeenLastCalledWith({ preventScroll: true });
    expect(opener).toHaveFocus();
  });

  test("closes when the browser asks to cancel", async () => {
    const onClose = vi.fn();
    await openDialog({ onClose });
    fireEvent(screen.getByRole("dialog"), new Event("cancel", { cancelable: true }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  test("closes on a click outside", async () => {
    const onClose = vi.fn();
    await openDialog({ onClose });
    const dialog = screen.getByRole("dialog");
    // A click on the backdrop lands on the dialog element itself.
    fireEvent.pointerDown(dialog);
    fireEvent.click(dialog);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  test("stays open when a drag starts inside and ends outside", async () => {
    const onClose = vi.fn();
    await openDialog({ onClose });
    const dialog = screen.getByRole("dialog");
    fireEvent.pointerDown(screen.getByRole("textbox", { name: "Alias" }));
    fireEvent.click(dialog);
    expect(onClose).not.toHaveBeenCalled();
  });

  test("a confirmation is an alert dialog that a click outside does not close", async () => {
    const onClose = vi.fn();
    await openDialog({ kind: "confirm", onClose });
    const dialog = screen.getByRole("alertdialog", { name: "Rename the model" });
    fireEvent.pointerDown(dialog);
    fireEvent.click(dialog);
    expect(onClose).not.toHaveBeenCalled();
    expect(dialog).toBeInTheDocument();
  });

  test("a confirmation points at its content as its description", () => {
    render(
      <Dialog
        open
        onClose={() => {}}
        title="Delete sample-chat-12b?"
        kind="confirm"
        actions={<Button variant="destructive">Delete</Button>}
      >
        <p>This removes 19.6 GB from the disk. It cannot be undone.</p>
      </Dialog>,
    );
    const dialog = screen.getByRole("alertdialog", { name: "Delete sample-chat-12b?" });
    expect(dialog).toHaveAccessibleDescription(
      "This removes 19.6 GB from the disk. It cannot be undone.",
    );
    // The description is the content only: not the title, and not the buttons.
    const described = document.getElementById(dialog.getAttribute("aria-describedby") ?? "");
    expect(described).toHaveTextContent(/^This removes 19\.6 GB from the disk\. It cannot be undone\.$/);
  });

  test("a plain dialog has no description, because its content is a form", async () => {
    await openDialog();
    const dialog = screen.getByRole("dialog", { name: "Rename the model" });
    expect(dialog).not.toHaveAttribute("aria-describedby");
  });

  test("stops the page behind it from scrolling, and lets it scroll again", async () => {
    const { user } = await openDialog();
    expect(document.documentElement.style.overflow).toBe("hidden");
    await user.keyboard("{Escape}");
    expect(document.documentElement.style.overflow).toBe("");
    expect(document.documentElement.hasAttribute("style")).toBe(false);
  });

  test("keeps a style that the root element had before", async () => {
    document.documentElement.style.overflow = "clip";
    const { user } = await openDialog();
    expect(document.documentElement.style.overflow).toBe("hidden");
    await user.keyboard("{Escape}");
    expect(document.documentElement.style.overflow).toBe("clip");
  });
});

describe("two dialogs, one opened from the other", () => {
  interface TwoProps {
    readonly first: boolean;
    readonly second: boolean;
  }

  function Two({ first, second }: TwoProps) {
    return (
      <>
        <Dialog open={first} onClose={() => {}} title="Model details">
          <p>The first dialog.</p>
        </Dialog>
        <Dialog open={second} onClose={() => {}} title="Delete the model" kind="confirm">
          <p>The second dialog.</p>
        </Dialog>
      </>
    );
  }

  const root = document.documentElement;

  test("keep the page still until the last one closes", () => {
    const { rerender } = render(<Two first second={false} />);
    rerender(<Two first second />);
    expect(root.style.overflow).toBe("hidden");

    rerender(<Two first second={false} />);
    expect(root.style.overflow).toBe("hidden");

    rerender(<Two first={false} second={false} />);
    expect(root.style.overflow).toBe("");
    expect(root.hasAttribute("style")).toBe(false);
  });

  test("keep the page still when the one that opened first closes first", () => {
    const { rerender } = render(<Two first second={false} />);
    rerender(<Two first second />);

    rerender(<Two first={false} second />);
    expect(root.style.overflow).toBe("hidden");

    rerender(<Two first={false} second={false} />);
    expect(root.style.overflow).toBe("");
    expect(root.hasAttribute("style")).toBe(false);
  });

  test("let the page scroll again when both close together", () => {
    const { rerender, unmount } = render(<Two first second={false} />);
    rerender(<Two first second />);
    unmount();
    expect(root.style.overflow).toBe("");
    expect(root.hasAttribute("style")).toBe(false);
  });

  test("give back the style that the root element had before the first one", () => {
    root.style.overflow = "clip";
    const { rerender } = render(<Two first second={false} />);
    rerender(<Two first second />);
    rerender(<Two first={false} second />);
    rerender(<Two first={false} second={false} />);
    expect(root.style.overflow).toBe("clip");
  });

  test("close one at a time on Escape, the inner one first", async () => {
    const user = userEvent.setup();
    const closeFirst = vi.fn();
    const closeSecond = vi.fn();
    render(
      <Dialog open onClose={closeFirst} title="Model details">
        <Dialog open onClose={closeSecond} title="Delete the model" kind="confirm">
          <p>The second dialog.</p>
        </Dialog>
      </Dialog>,
    );
    screen.getByRole("alertdialog").focus();
    await user.keyboard("{Escape}");
    expect(closeSecond).toHaveBeenCalledTimes(1);
    expect(closeFirst).not.toHaveBeenCalled();
  });
});

describe("focusableWithin", () => {
  test("returns what Tab can reach, in document order", () => {
    render(
      <div data-testid="root">
        <a href="/models">A link</a>
        <button type="button">A button</button>
        <button type="button" disabled>
          Disabled
        </button>
        <input aria-label="A field" />
        <input type="hidden" />
        <div tabIndex={0}>A panel</div>
        <div tabIndex={-1}>Focus by script only</div>
        <div hidden>
          <button type="button">Hidden</button>
        </div>
      </div>,
    );
    const names = focusableWithin(screen.getByTestId("root")).map(
      (element) => element.getAttribute("aria-label") ?? element.textContent,
    );
    expect(names).toEqual(["A link", "A button", "A field", "A panel"]);
  });

  function names(root: HTMLElement): (string | null)[] {
    return focusableWithin(root).map(
      (element) => element.getAttribute("aria-label") ?? element.textContent,
    );
  }

  test("stops once at a group of radio buttons: at the chosen one", () => {
    render(
      <div data-testid="root">
        <input type="radio" name="rows" aria-label="Comfortable" />
        <input type="radio" name="rows" aria-label="Compact" defaultChecked />
        <input type="radio" name="rows" aria-label="Dense" />
        <button type="button">Save</button>
      </div>,
    );
    expect(names(screen.getByTestId("root"))).toEqual(["Compact", "Save"]);
  });

  test("stops at the first radio button of a group without a choice", () => {
    render(
      <div data-testid="root">
        <input type="radio" name="rows" aria-label="Comfortable" />
        <input type="radio" name="rows" aria-label="Compact" />
        <button type="button">Save</button>
      </div>,
    );
    expect(names(screen.getByTestId("root"))).toEqual(["Comfortable", "Save"]);
  });

  test("keeps two groups of radio buttons apart", () => {
    render(
      <div data-testid="root">
        <input type="radio" name="rows" aria-label="Comfortable" />
        <input type="radio" name="rows" aria-label="Compact" defaultChecked />
        <input type="radio" name="theme" aria-label="Linen" defaultChecked />
        <input type="radio" name="theme" aria-label="Cast iron" />
      </div>,
    );
    expect(names(screen.getByTestId("root"))).toEqual(["Compact", "Linen"]);
  });

  test("skips a disabled radio button when it looks for the stop of a group", () => {
    render(
      <div data-testid="root">
        <input type="radio" name="rows" aria-label="Comfortable" disabled />
        <input type="radio" name="rows" aria-label="Compact" />
        <input type="radio" name="rows" aria-label="Dense" />
      </div>,
    );
    expect(names(screen.getByTestId("root"))).toEqual(["Compact"]);
  });

  test("leaves out an element that the browser does not draw", () => {
    render(
      <div data-testid="root">
        <button type="button">Shown</button>
        <button type="button">Not drawn</button>
      </div>,
    );
    // The test environment has no layout, so the test answers for the browser.
    screen.getByRole("button", { name: "Not drawn" }).checkVisibility = () => false;
    screen.getByRole("button", { name: "Shown" }).checkVisibility = () => true;
    expect(names(screen.getByTestId("root"))).toEqual(["Shown"]);
  });
});
