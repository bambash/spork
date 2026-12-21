// The parts of the Engines page that start closed. A test that reads the
// content of the page opens them first, as a person does, by a click on each
// closed button. The rows open first, then the details that they hold.

import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

/** Opens each closed part of the page, in up to three passes. */
export async function openParts(): Promise<void> {
  const user = userEvent.setup();
  for (let pass = 0; pass < 3; pass++) {
    const closed = screen.queryAllByRole("button", { expanded: false });
    if (closed.length === 0) {
      return;
    }
    for (const button of closed) {
      await user.click(button);
    }
  }
}
