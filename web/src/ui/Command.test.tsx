import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, test } from "vitest";

import { Command } from "./Command";

describe("Command", () => {
  const original = Object.getOwnPropertyDescriptor(navigator, "clipboard");

  afterEach(() => {
    if (original) {
      Object.defineProperty(navigator, "clipboard", original);
    } else {
      delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });

  test("selects the command when the page has no clipboard, as on plain HTTP", async () => {
    Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true });
    render(<Command command="spork open" label="Run this on this machine." />);
    // fireEvent, not user-event: user-event installs a clipboard of its own.
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    expect(await screen.findByText("Selected. Copy it with Ctrl+C.")).toBeInTheDocument();
    expect(window.getSelection()?.toString()).toBe("spork open");
  });
});
