import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createRef, useState } from "react";
import { describe, expect, test } from "vitest";

import { TextArea } from "./TextArea";

function Box() {
  const [value, setValue] = useState("");
  return <TextArea label="Message" hint="Enter sends." value={value} onChange={(event) => setValue(event.target.value)} />;
}

describe("TextArea", () => {
  test("is a labelled text box with its hint, and takes several lines", async () => {
    const user = userEvent.setup();
    render(<Box />);
    const box = screen.getByRole("textbox", { name: "Message" });
    expect(box.tagName).toBe("TEXTAREA");
    expect(box).toHaveAccessibleDescription("Enter sends.");
    await user.type(box, "one{Enter}two");
    expect(box).toHaveValue("one\ntwo");
  });

  test("gives the caller the element", () => {
    const ref = createRef<HTMLTextAreaElement>();
    render(<TextArea ref={ref} label="Message" />);
    expect(ref.current).toBe(screen.getByRole("textbox", { name: "Message" }));
  });

  test("holds a row of controls under the text, and a control takes the focus by Tab", async () => {
    const user = userEvent.setup();
    render(<TextArea label="Message" bar={<button type="button">Send</button>} />);
    const box = screen.getByRole("textbox", { name: "Message" });
    await user.click(box);
    await user.tab();
    expect(screen.getByRole("button", { name: "Send" })).toHaveFocus();
  });

  test("leaves no minimum height on the box after a change", async () => {
    const user = userEvent.setup();
    render(<Box />);
    const box = screen.getByRole("textbox", { name: "Message" });
    await user.type(box, "one{Enter}two");
    expect(box.parentElement?.style.minHeight).toBe("");
  });

  test("shows an error in place of the hint", () => {
    render(<TextArea label="Message" hint="A hint." error="Too long." />);
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByText("Too long.")).toBeInTheDocument();
    expect(screen.queryByText("A hint.")).not.toBeInTheDocument();
  });
});
