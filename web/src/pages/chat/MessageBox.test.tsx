import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createRef, useState } from "react";
import { describe, expect, test, vi } from "vitest";

import { NO_SETTINGS } from "./chatSettings";
import { MessageBox, type MessageBoxProps } from "./MessageBox";
import { ModelList, type ModelRow } from "./ModelChoice";

// A row of the list, with no facts and no reason. The list itself is drawn by the test, not by the page.
function row(id: string, name: string, chosen: boolean): ModelRow {
  return { id, name, chosen, badge: null, facts: [], blocked: null, locked: false, load: null };
}
const alpha = row("alpha", "Alpha 1B", true);
const bravo = row("bravo", "Bravo 3B", false);

// The props of the box with the rows given. The callbacks are fresh mocks.
function props(models: readonly ModelRow[]): MessageBoxProps {
  const chosen = models.find((entry) => entry.chosen);
  return {
    named: { name: chosen === undefined ? null : chosen.name, loading: false },
    lineId: "line-test",
    inputRef: createRef<HTMLTextAreaElement>(),
    draft: "",
    onDraftChange: vi.fn(),
    canSend: true,
    streaming: false,
    waiting: false,
    asking: false,
    onSubmit: vi.fn(),
    onStop: vi.fn(),
    picker: (onChoose) => <ModelList rows={models} line={null} onChoose={onChoose} />,
    onChooseModel: vi.fn(),
    settings: NO_SETTINGS,
    onSettings: vi.fn(),
    thinkingSwitch: false,
    editing: false,
    onCancelEdit: vi.fn(),
  };
}

describe("MessageBox", () => {
  test("a press on a row that is chosen gives the row to the page, and closes the list", async () => {
    const user = userEvent.setup();
    const onChooseModel = vi.fn();
    render(<MessageBox {...props([alpha, bravo])} onChooseModel={onChooseModel} />);
    await user.click(screen.getByRole("button", { name: "Model: Alpha 1B" }));
    await user.click(screen.getByRole("menuitemradio", { name: "Bravo 3B" }));

    expect(onChooseModel).toHaveBeenCalledWith(bravo);
    expect(screen.queryByRole("menu", { name: "Model" })).not.toBeInTheDocument();
  });
});

describe("MessageBox settings", () => {
  // The settings button, by its name when no value is refused.
  const settingsButton = () => screen.getByRole("button", { name: "Settings" });
  const temperature = () => screen.getByRole("textbox", { name: "Temperature" });

  test("the settings panel is closed until its button is pressed, and every field starts empty", async () => {
    const user = userEvent.setup();
    render(<MessageBox {...props([alpha])} />);
    expect(screen.queryByRole("dialog", { name: "Settings of this conversation" })).not.toBeInTheDocument();

    await user.click(settingsButton());
    expect(screen.getByRole("dialog", { name: "Settings of this conversation" })).toHaveFocus();
    expect(temperature()).toHaveValue("");
    expect(temperature()).toHaveAttribute("placeholder", "Model default");
    expect(screen.getByRole("textbox", { name: "Longest reply" })).toHaveValue("");
  });

  test("a bad temperature shows its error, is not sent, and is marked on the button", async () => {
    const user = userEvent.setup();
    const p = props([alpha]);
    render(<MessageBox {...p} />);
    await user.click(settingsButton());
    await user.type(temperature(), "9");
    expect(screen.getByText("Use a number from 0 to 2.")).toBeInTheDocument();

    await user.keyboard("{Escape}");
    expect(p.onSettings).toHaveBeenCalledWith({ instructions: "", temperature: null, max_tokens: null, thinking_off: false });
    expect(screen.getByRole("button", { name: "Settings: a value is not used" })).toBeInTheDocument();

    // The text stays for the next opening, and the mark stays until a good value applies.
    await user.click(screen.getByRole("button", { name: "Settings: a value is not used" }));
    expect(temperature()).toHaveValue("9");
  });

  test("values apply when the panel closes: a comma counts, and a temperature of 0 is sent", async () => {
    const user = userEvent.setup();
    const p = props([alpha]);
    render(<MessageBox {...p} />);
    await user.click(settingsButton());
    await user.type(temperature(), "0");
    await user.type(screen.getByRole("textbox", { name: "Longest reply" }), "12");
    expect(p.onSettings).not.toHaveBeenCalled();

    await user.click(settingsButton());
    expect(p.onSettings).toHaveBeenCalledWith({ instructions: "", temperature: 0, max_tokens: 12, thinking_off: false });
    expect(screen.queryByRole("dialog", { name: "Settings of this conversation" })).not.toBeInTheDocument();
  });

  test("Enter in a settings field sends no message", async () => {
    const user = userEvent.setup();
    const p = props([alpha]);
    render(<MessageBox {...p} />);
    await user.click(settingsButton());
    await user.type(screen.getByRole("textbox", { name: "Longest reply" }), "5{Enter}");
    expect(p.onSubmit).not.toHaveBeenCalled();
  });

  test("Tab from the last field closes the panel, applies its value and goes to the message box", async () => {
    const user = userEvent.setup();
    const p = props([alpha]);
    render(<MessageBox {...p} />);
    await user.click(settingsButton());
    await user.type(screen.getByRole("textbox", { name: "Longest reply" }), "64");

    await user.tab();
    expect(screen.queryByRole("dialog", { name: "Settings of this conversation" })).not.toBeInTheDocument();
    expect(p.onSettings).toHaveBeenCalledWith({ instructions: "", temperature: null, max_tokens: 64, thinking_off: false });
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveFocus();
  });

  test("Escape in the settings during a reply closes the panel and does not stop the reply; a second Escape stops it", async () => {
    const user = userEvent.setup();
    const p = { ...props([alpha]), streaming: true };
    render(<MessageBox {...p} />);
    await user.click(settingsButton());
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Settings of this conversation" })).not.toBeInTheDocument();
    expect(p.onStop).not.toHaveBeenCalled();

    await user.keyboard("{Escape}");
    expect(p.onStop).toHaveBeenCalledTimes(1);
  });

  test("opening the model list closes the settings and applies them", async () => {
    const user = userEvent.setup();
    const p = props([alpha, bravo]);
    render(<MessageBox {...p} />);
    await user.click(settingsButton());
    await user.type(temperature(), "0,4");

    await user.click(screen.getByRole("button", { name: "Model: Alpha 1B" }));
    expect(p.onSettings).toHaveBeenCalledWith({ instructions: "", temperature: 0.4, max_tokens: null, thinking_off: false });
    expect(screen.queryByRole("dialog", { name: "Settings of this conversation" })).not.toBeInTheDocument();
    expect(screen.getByRole("menu", { name: "Model" })).toBeInTheDocument();
  });

  test("after a close with a bad value, a loaded instruction is not replaced by the old text", async () => {
    const user = userEvent.setup();
    const p = props([alpha]);
    const { rerender } = render(<MessageBox {...p} />);
    await user.click(settingsButton());
    await user.type(screen.getByRole("textbox", { name: "Instructions for this conversation" }), "Old text.");
    await user.type(temperature(), "9");
    await user.click(screen.getByRole("button", { name: /^Settings/ }));

    // Another window saves new instructions, and the page loads them.
    rerender(<MessageBox {...p} settings={{ instructions: "Loaded text.", temperature: null, max_tokens: null, thinking_off: false }} />);
    await user.click(screen.getByRole("button", { name: /^Settings/ }));
    expect(screen.getByRole("textbox", { name: "Instructions for this conversation" })).toHaveValue("Loaded text.");
    expect(temperature()).toHaveValue("9");

    await user.click(screen.getByRole("button", { name: /^Settings/ }));
    expect(p.onSettings).toHaveBeenLastCalledWith({ instructions: "Loaded text.", temperature: null, max_tokens: null, thinking_off: false });
  });
});

describe("MessageBox edit", () => {
  // The box of the edit, with its callbacks as mocks.
  function editing(overrides: Partial<MessageBoxProps> = {}): MessageBoxProps {
    return { ...props([alpha]), draft: "Changed text", editing: true, ...overrides };
  }

  test("during an edit the box has its own name and hint, and Cancel ends the edit", async () => {
    const user = userEvent.setup();
    const p = editing();
    render(<MessageBox {...p} />);

    expect(screen.getByRole("textbox", { name: "Edit your last message" })).toHaveValue("Changed text");
    expect(screen.queryByRole("textbox", { name: "Message" })).not.toBeInTheDocument();
    expect(screen.getByText("Enter sends the message again. Shift+Enter starts a new line. Escape cancels the edit.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(p.onCancelEdit).toHaveBeenCalledTimes(1);
  });

  test("Escape cancels the edit from the text and from Send, with one key press", async () => {
    const user = userEvent.setup();
    const p = editing();
    render(<MessageBox {...p} />);

    await user.click(screen.getByRole("textbox", { name: "Edit your last message" }));
    await user.keyboard("{Escape}");
    expect(p.onCancelEdit).toHaveBeenCalledTimes(1);

    screen.getByRole("button", { name: "Send" }).focus();
    await user.keyboard("{Escape}");
    expect(p.onCancelEdit).toHaveBeenCalledTimes(2);
    expect(p.onStop).not.toHaveBeenCalled();
  });

  test("Escape in an open settings panel closes the panel and keeps the edit", async () => {
    const user = userEvent.setup();
    const p = editing();
    render(<MessageBox {...p} />);
    await user.click(screen.getByRole("button", { name: "Settings" }));
    expect(screen.getByRole("dialog", { name: "Settings of this conversation" })).toBeInTheDocument();

    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Settings of this conversation" })).not.toBeInTheDocument();
    expect(p.onCancelEdit).not.toHaveBeenCalled();
  });

  test("an Escape that ends a composition keeps the edit", () => {
    const p = editing();
    render(<MessageBox {...p} />);
    const box = screen.getByRole("textbox", { name: "Edit your last message" });

    fireEvent.keyDown(box, { key: "Escape", isComposing: true });
    expect(p.onCancelEdit).not.toHaveBeenCalled();
  });

  test("during a reply Escape stops the reply", async () => {
    const user = userEvent.setup();
    const p = props([alpha]);
    render(<MessageBox {...p} streaming />);

    await user.click(screen.getByRole("textbox", { name: "Message" }));
    await user.keyboard("{Escape}");
    expect(p.onStop).toHaveBeenCalledTimes(1);
  });
});

describe("MessageBox thinking", () => {
  const thinking = () => screen.queryByRole("switch", { name: "Thinking" });

  test("the switch is not drawn for a model that cannot turn thinking off", () => {
    render(<MessageBox {...props([alpha])} thinkingSwitch={false} />);
    expect(thinking()).not.toBeInTheDocument();
  });

  test("the switch is on at first, with its description", () => {
    render(<MessageBox {...props([alpha])} thinkingSwitch />);
    expect(thinking()).toBeChecked();
    expect(thinking()).toHaveAccessibleDescription("Off asks the model to answer without thinking first.");
  });

  test("a press turns thinking off and keeps the other settings", async () => {
    const user = userEvent.setup();
    const p = props([alpha]);
    const settings = { instructions: "Be brief.", temperature: 0.5, max_tokens: 20, thinking_off: false };
    render(<MessageBox {...p} settings={settings} thinkingSwitch />);

    await user.click(thinking() as HTMLElement);
    expect(p.onSettings).toHaveBeenCalledWith({ ...settings, thinking_off: true });
  });

  test("Enter on the switch sends nothing", async () => {
    const user = userEvent.setup();
    const p = props([alpha]);
    render(<MessageBox {...p} thinkingSwitch />);

    thinking()?.focus();
    await user.keyboard("{Enter}");
    expect(p.onSubmit).not.toHaveBeenCalled();
  });

  test("the model icon is a direct child of the content of the button, with or without the switch", () => {
    // Button.module.css centres an icon that is a direct child of the content: `.content > svg`.
    for (const thinkingSwitch of [false, true]) {
      const { unmount } = render(<MessageBox {...props([alpha])} thinkingSwitch={thinkingSwitch} />);
      const button = screen.getByRole("button", { name: "Model: Alpha 1B" });
      const content = button.firstElementChild;
      expect(content?.tagName).toBe("SPAN");
      expect(button.querySelector("svg")?.parentElement).toBe(content);
      unmount();
    }
  });

  test("the switch is disabled during a reply", () => {
    render(<MessageBox {...props([alpha])} thinkingSwitch streaming />);
    expect(thinking()).toBeDisabled();
  });

  test("a press while the settings panel is open keeps the typed temperature", async () => {
    const user = userEvent.setup();
    const p = props([alpha]);
    // The page keeps what the box sends, as the session does, so the next render has the new values.
    function Page() {
      const [settings, setSettings] = useState(NO_SETTINGS);
      return (
        <MessageBox
          {...p}
          settings={settings}
          onSettings={(next) => {
            setSettings(next);
            p.onSettings(next);
          }}
          thinkingSwitch
        />
      );
    }
    render(<Page />);

    await user.click(screen.getByRole("button", { name: "Settings" }));
    await user.type(screen.getByRole("textbox", { name: "Temperature" }), "0.4");
    await user.click(thinking() as HTMLElement);

    expect(p.onSettings).toHaveBeenLastCalledWith({ instructions: "", temperature: 0.4, max_tokens: null, thinking_off: true });
  });

  test("Stop cancels the default action of its click, so the form is not submitted", () => {
    const streamingProps = { ...props([alpha]), streaming: true };
    const { unmount } = render(<MessageBox {...streamingProps} />);
    expect(fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 1 })).toBe(false);
    expect(streamingProps.onStop).toHaveBeenCalledTimes(1);
    expect(streamingProps.onSubmit).not.toHaveBeenCalled();
    unmount();

    const waitingProps = { ...props([alpha]), waiting: true };
    render(<MessageBox {...waitingProps} />);
    expect(fireEvent.click(screen.getByRole("button", { name: "Stop" }), { detail: 1 })).toBe(false);
    expect(waitingProps.onStop).toHaveBeenCalledTimes(1);
    expect(waitingProps.onSubmit).not.toHaveBeenCalled();
  });

  test("the model button names the model that gets the next message, and is off while a load is that model", () => {
    const { unmount } = render(<MessageBox {...props([alpha])} named={{ name: "Loading 2B", loading: true }} />);
    const button = screen.getByRole("button", { name: "Model: Loading 2B" });
    expect(button).toBeDisabled();
    unmount();

    render(<MessageBox {...props([])} named={{ name: null, loading: false }} />);
    expect(screen.getByRole("button", { name: "Choose a model" })).toBeEnabled();
  });

  test("a waiting box is described by the line above it, not by the key hint", () => {
    render(
      <>
        <p id="line-test">Your message goes to Loading 2B when it is ready.</p>
        <MessageBox {...props([alpha])} waiting />
      </>,
    );
    const box = screen.getByRole("textbox", { name: "Message" });
    expect(box).toHaveAttribute("readonly");
    expect(box).toHaveAccessibleDescription("Your message goes to Loading 2B when it is ready.");
  });
});
