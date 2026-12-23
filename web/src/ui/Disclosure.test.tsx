import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect, useState } from "react";
import { describe, expect, test, vi } from "vitest";

import { Disclosure } from "./Disclosure";

describe("Disclosure", () => {
  test("a name suffix ends the name of the button and is hidden from the eye", () => {
    render(
      <Disclosure label="Memory fit" status="Tight" nameSuffix="for Heron 7B">
        <p>Field</p>
      </Disclosure>,
    );
    const button = screen.getByRole("button", { name: "Memory fit Tight for Heron 7B" });
    expect(button.querySelector(".visually-hidden")).toHaveTextContent("for Heron 7B");
  });

  test("starts closed and hides its content", () => {
    render(
      <Disclosure label="Advanced settings">
        <p>Hidden field</p>
      </Disclosure>,
    );
    expect(screen.getByRole("button", { name: "Advanced settings" })).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("Hidden field")).not.toBeVisible();
  });

  test("opens and closes with Enter and Space, and says its state", async () => {
    const user = userEvent.setup();
    render(
      <Disclosure label="Advanced settings">
        <p>Field</p>
      </Disclosure>,
    );
    const button = screen.getByRole("button", { name: "Advanced settings" });
    button.focus();
    await user.keyboard("{Enter}");
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("Field")).toBeVisible();
    await user.keyboard(" ");
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("Field")).not.toBeVisible();
  });

  test("keeps its content mounted while closed, so typed values survive", async () => {
    const user = userEvent.setup();
    render(
      <Disclosure label="Advanced settings">
        <input aria-label="Context" />
      </Disclosure>,
    );
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    await user.type(screen.getByRole("textbox", { name: "Context" }), "4096");
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    expect(screen.getByRole("textbox", { name: "Context", hidden: true })).toHaveValue("4096");
  });

  test("lazy content mounts at the first open only", async () => {
    const user = userEvent.setup();
    const query = vi.fn();
    function Lazy() {
      query();
      return <p>Loaded facts</p>;
    }
    render(
      <Disclosure label="What clients are told" lazy>
        <Lazy />
      </Disclosure>,
    );
    expect(query).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "What clients are told" }));
    expect(query).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole("button", { name: "What clients are told" }));
    await user.click(screen.getByRole("button", { name: "What clients are told" }));
    expect(query).toHaveBeenCalledTimes(1);
  });

  test("a controlled lazy section keeps its content mounted after a parent open and a close", async () => {
    const user = userEvent.setup();
    const query = vi.fn();
    function Lazy() {
      useEffect(() => {
        query();
      }, []);
      return <input aria-label="Draft" />;
    }
    function Host() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>
            Open from the parent
          </button>
          <Disclosure label="Prep" lazy open={open} onOpenChange={setOpen}>
            <Lazy />
          </Disclosure>
        </>
      );
    }
    render(<Host />);
    expect(query).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Open from the parent" }));
    await user.type(screen.getByRole("textbox", { name: "Draft" }), "kept");
    await user.click(screen.getByRole("button", { name: "Prep" }));
    expect(screen.getByRole("button", { name: "Prep" })).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByRole("textbox", { name: "Draft", hidden: true })).toHaveValue("kept");
    expect(query).toHaveBeenCalledTimes(1);
  });

  test("opens by itself when a problem arrives, and names the count", () => {
    const { rerender } = render(
      <Disclosure label="Advanced settings" problems={0}>
        <p>Field</p>
      </Disclosure>,
    );
    expect(screen.getByRole("button", { name: "Advanced settings" })).toHaveAttribute("aria-expanded", "false");
    rerender(
      <Disclosure label="Advanced settings" problems={2}>
        <p>Field</p>
      </Disclosure>,
    );
    const button = screen.getByRole("button", { name: /Advanced settings/ });
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(button).toHaveTextContent("2 to fix");
    expect(screen.getByText("Field")).toBeVisible();
  });

  test("is open in the same commit as the problem", () => {
    // The hidden state of the content, read after each commit of the parent: a hidden field takes no focus.
    const seen: unknown[] = [];
    function Host({ problems }: { readonly problems: number }) {
      useEffect(() => {
        seen.push(document.querySelector<HTMLElement>('[role="group"]')?.hidden);
      });
      return (
        <Disclosure label="Advanced settings" problems={problems}>
          <p>Field</p>
        </Disclosure>
      );
    }
    const { rerender } = render(<Host problems={0} />);
    rerender(<Host problems={1} />);
    expect(seen.length).toBeGreaterThanOrEqual(2);
    expect(seen.slice(1).every((hidden) => hidden === false)).toBe(true);
  });

  test("can be closed with a problem, and keeps the count on its button", async () => {
    const user = userEvent.setup();
    render(
      <Disclosure label="Advanced settings" problems={1} defaultOpen>
        <p>Field</p>
      </Disclosure>,
    );
    const button = screen.getByRole("button", { name: /Advanced settings/ });
    await user.click(button);
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("Field")).not.toBeVisible();
    expect(button).toHaveTextContent("1 to fix");
  });

  test("the section variant puts the button in a heading of the given level", () => {
    render(
      <Disclosure label="Gateway and network settings" variant="section" headingLevel={3}>
        <p>Field</p>
      </Disclosure>,
    );
    expect(screen.getByRole("heading", { level: 3, name: "Gateway and network settings" })).toBeInTheDocument();
  });

  test("shows its description only while it is closed", async () => {
    const user = userEvent.setup();
    render(
      <Disclosure label="What clients are told" description="The context that a request gets.">
        <p>Field</p>
      </Disclosure>,
    );
    expect(screen.getByText("The context that a request gets.")).toBeVisible();
    await user.click(screen.getByRole("button", { name: "What clients are told" }));
    expect(screen.queryByText("The context that a request gets.")).not.toBeInTheDocument();
  });

  test("moves no focus when it opens", async () => {
    const user = userEvent.setup();
    render(
      <Disclosure label="Advanced settings">
        <input aria-label="Context" />
      </Disclosure>,
    );
    const button = screen.getByRole("button", { name: "Advanced settings" });
    await user.click(button);
    expect(button).toHaveFocus();
  });

  test("a controlled disclosure follows its caller", async () => {
    const user = userEvent.setup();
    function Host() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <p>{open ? "Caller says open" : "Caller says closed"}</p>
          <Disclosure label="Advanced settings" open={open} onOpenChange={setOpen}>
            <p>Field</p>
          </Disclosure>
        </>
      );
    }
    render(<Host />);
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    expect(screen.getByText("Caller says open")).toBeInTheDocument();
    expect(screen.getByText("Field")).toBeVisible();
  });
});
