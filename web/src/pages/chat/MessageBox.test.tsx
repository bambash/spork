import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createRef } from "react";
import { describe, expect, test, vi } from "vitest";

import { MessageBox, type MessageBoxProps } from "./MessageBox";
import type { ModelRow } from "./ModelChoice";

const alpha: ModelRow = { id: "alpha", name: "Alpha 1B", chosen: true };
const bravo: ModelRow = { id: "bravo", name: "Bravo 3B", chosen: false };

// The props of the box with the rows given. The callbacks are fresh mocks.
function props(models: readonly ModelRow[]): MessageBoxProps {
  return {
    inputRef: createRef<HTMLTextAreaElement>(),
    draft: "",
    onDraftChange: vi.fn(),
    canSend: true,
    streaming: false,
    onSubmit: vi.fn(),
    onStop: vi.fn(),
    models,
    onChooseModel: vi.fn(),
  };
}

describe("MessageBox", () => {
  test("when the focused row goes while the list is open, the focus goes to the checked row", async () => {
    const user = userEvent.setup();
    const { rerender } = render(<MessageBox {...props([alpha, bravo])} />);
    await user.click(screen.getByRole("button", { name: "Model: Alpha 1B" }));
    await user.keyboard("{ArrowDown}");
    expect(screen.getByRole("menuitemradio", { name: "Bravo 3B" })).toHaveFocus();

    // Bravo unloads, and Alpha stays ready: the row with the focus is gone.
    rerender(<MessageBox {...props([alpha])} />);

    expect(screen.queryByRole("menuitemradio", { name: "Bravo 3B" })).not.toBeInTheDocument();
    expect(screen.getByRole("menuitemradio", { name: "Alpha 1B" })).toHaveFocus();
    expect(screen.getByRole("menu", { name: "Model" })).toBeInTheDocument();
  });
});
