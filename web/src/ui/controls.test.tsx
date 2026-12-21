import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { Button, IconButton } from "./Button";
import { Checkbox } from "./Checkbox";
import { describedBy, joinIds } from "./Field";
import { IconCopy } from "./icons";
import { Link } from "./Link";
import { Segmented } from "./Segmented";
import { Select } from "./Select";
import { Switch } from "./Switch";
import { TextField } from "./TextField";
import { Tooltip } from "./Tooltip";

describe("Button", () => {
  test("is a button that does not submit a form by default", () => {
    render(<Button>Load</Button>);
    expect(screen.getByRole("button", { name: "Load" })).toHaveAttribute("type", "button");
  });

  test("calls its handler on a click", async () => {
    const user = userEvent.setup();
    const onClick = vi.fn();
    render(<Button onClick={onClick}>Load</Button>);
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  test("ignores clicks while it is busy, and says so", async () => {
    const user = userEvent.setup();
    const onClick = vi.fn();
    render(
      <Button busy onClick={onClick}>
        Load
      </Button>,
    );
    const button = screen.getByRole("button", { name: /Load/ });
    await user.click(button);
    expect(onClick).not.toHaveBeenCalled();
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveTextContent("Working");
    // A busy button keeps the focus, so it is not disabled.
    expect(button).toBeEnabled();
  });

  test("does not submit a form while it is busy", async () => {
    const user = userEvent.setup();
    const onSubmit = vi.fn((event: { preventDefault: () => void }) => event.preventDefault());
    render(
      <form onSubmit={onSubmit}>
        <Button type="submit" busy>
          Save
        </Button>
      </form>,
    );
    await user.click(screen.getByRole("button", { name: /Save/ }));
    expect(onSubmit).not.toHaveBeenCalled();
  });

  test("does nothing while it is disabled", async () => {
    const user = userEvent.setup();
    const onClick = vi.fn();
    render(
      <Button disabled onClick={onClick}>
        Load
      </Button>,
    );
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(onClick).not.toHaveBeenCalled();
  });

  test("an icon button takes its name from the label", () => {
    render(
      <IconButton label="Copy the command">
        <IconCopy />
      </IconButton>,
    );
    const button = screen.getByRole("button", { name: "Copy the command" });
    // The tooltip repeats the name, so it must not also be a description.
    expect(button).not.toHaveAttribute("aria-describedby");
  });

  test("an icon button with hideTooltip shows no tooltip on focus and keeps its name", async () => {
    const user = userEvent.setup();
    render(
      <IconButton label="Stop" hideTooltip>
        <IconCopy />
      </IconButton>,
    );
    await user.tab();
    const button = screen.getByRole("button", { name: "Stop" });
    expect(button).toHaveFocus();
    expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
  });
});

describe("Switch", () => {
  function Setting() {
    const [on, setOn] = useState(false);
    return (
      <Switch
        label="Keep the model loaded"
        hint="The model stays in memory when it is idle."
        checked={on}
        onChange={(event) => setOn(event.target.checked)}
      />
    );
  }

  test("is a switch with a name and a description", () => {
    render(<Setting />);
    const control = screen.getByRole("switch", { name: "Keep the model loaded" });
    expect(control).not.toBeChecked();
    expect(control).toHaveAccessibleDescription("The model stays in memory when it is idle.");
  });

  test("turns on and off with a click and with the space bar", async () => {
    const user = userEvent.setup();
    render(<Setting />);
    const control = screen.getByRole("switch");
    await user.click(control);
    expect(control).toBeChecked();
    await user.keyboard(" ");
    expect(control).not.toBeChecked();
  });

  test("turns on with a click on its label", async () => {
    const user = userEvent.setup();
    render(<Setting />);
    await user.click(screen.getByText("Keep the model loaded"));
    expect(screen.getByRole("switch")).toBeChecked();
  });

  test("does not change while it is disabled", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Switch label="Keep the model loaded" checked={false} onChange={onChange} disabled />);
    await user.click(screen.getByRole("switch"));
    expect(onChange).not.toHaveBeenCalled();
  });

  test("keeps a description that the caller gives, after its own hint", () => {
    render(
      <>
        <Switch label="Plain speech" hint="Shows the literal twin." aria-describedby="more" />
        <p id="more">Stored in this browser.</p>
      </>,
    );
    expect(screen.getByRole("switch")).toHaveAccessibleDescription(
      "Shows the literal twin. Stored in this browser.",
    );
  });
});

describe("Checkbox", () => {
  test("is a checkbox with a name and a description", () => {
    render(<Checkbox label="Pin" hint="A pinned model is never unloaded to make room." />);
    const box = screen.getByRole("checkbox", { name: "Pin" });
    expect(box).toHaveAccessibleDescription("A pinned model is never unloaded to make room.");
  });

  test("ticks on a click", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Checkbox label="Pin" onChange={onChange} />);
    await user.click(screen.getByRole("checkbox"));
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("checkbox")).toBeChecked();
  });

  test("shows the mixed state, and leaves it", () => {
    const { rerender } = render(<Checkbox label="All variants" indeterminate readOnly />);
    expect(screen.getByRole("checkbox")).toBePartiallyChecked();
    rerender(<Checkbox label="All variants" readOnly />);
    expect(screen.getByRole("checkbox")).not.toBePartiallyChecked();
  });

  test("stays mixed after a click that the caller does not answer", async () => {
    // The browser clears the mixed state at every click. The caller still
    // says "mixed", so the box must show it.
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Checkbox label="All variants" indeterminate checked={false} onChange={onChange} />);
    const box = screen.getByRole("checkbox");
    await user.click(box);
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(box).toBePartiallyChecked();
  });

  test("stays mixed when the caller renders again with the same state", async () => {
    const user = userEvent.setup();
    function Parent() {
      const [clicks, setClicks] = useState(0);
      return (
        <Checkbox
          label={`All variants, ${clicks} clicks`}
          indeterminate
          checked={false}
          onChange={() => setClicks((count) => count + 1)}
        />
      );
    }
    render(<Parent />);
    await user.click(screen.getByRole("checkbox"));
    expect(screen.getByRole("checkbox", { name: "All variants, 1 clicks" })).toBePartiallyChecked();
  });

  test("leaves the mixed state when the caller says so after a click", async () => {
    const user = userEvent.setup();
    function Parent() {
      const [all, setAll] = useState(false);
      return (
        <Checkbox
          label="All variants"
          indeterminate={!all}
          checked={all}
          onChange={() => setAll(true)}
        />
      );
    }
    render(<Parent />);
    const box = screen.getByRole("checkbox");
    await user.click(box);
    expect(box).not.toBePartiallyChecked();
    expect(box).toBeChecked();
  });

  test("keeps a description that the caller gives, after its own hint", () => {
    render(
      <>
        <Checkbox label="Pin" hint="Never unloaded to make room." aria-describedby="more" />
        <p id="more">Applies to this model.</p>
      </>,
    );
    expect(screen.getByRole("checkbox")).toHaveAccessibleDescription(
      "Never unloaded to make room. Applies to this model.",
    );
  });

  test("gives the caller the element", () => {
    const ref = { current: null as HTMLInputElement | null };
    render(<Checkbox label="Pin" ref={ref} />);
    expect(ref.current).toBe(screen.getByRole("checkbox"));
  });
});

describe("Segmented", () => {
  type Density = "comfortable" | "compact" | "dense";
  const options = [
    { value: "comfortable", label: "Comfortable" },
    { value: "compact", label: "Compact" },
    { value: "dense", label: "Dense" },
  ] as const;

  function Rows({ onChange }: { readonly onChange?: (value: Density) => void }) {
    const [value, setValue] = useState<Density>("compact");
    return (
      <Segmented
        label="Rows"
        options={options}
        value={value}
        onChange={(next) => {
          setValue(next);
          onChange?.(next);
        }}
      />
    );
  }

  test("is a group of radio buttons with a name", () => {
    render(<Rows />);
    expect(screen.getByRole("group", { name: "Rows" })).toBeInTheDocument();
    expect(screen.getAllByRole("radio")).toHaveLength(3);
    expect(screen.getByRole("radio", { name: "Compact" })).toBeChecked();
  });

  test("reports the option the user picks", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Rows onChange={onChange} />);
    await user.click(screen.getByRole("radio", { name: "Dense" }));
    expect(onChange).toHaveBeenCalledWith("dense");
    expect(screen.getByRole("radio", { name: "Dense" })).toBeChecked();
    expect(screen.getByRole("radio", { name: "Compact" })).not.toBeChecked();
  });

  test("moves the choice with the arrow keys", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Rows onChange={onChange} />);
    await user.click(screen.getByRole("radio", { name: "Compact" }));
    await user.keyboard("{ArrowRight}");
    expect(onChange).toHaveBeenLastCalledWith("dense");
    await user.keyboard("{ArrowLeft}{ArrowLeft}");
    expect(onChange).toHaveBeenLastCalledWith("comfortable");
  });

  test("keeps its own radio group when two controls share a page", () => {
    render(
      <>
        <Rows />
        <Rows />
      </>,
    );
    const names = new Set(screen.getAllByRole<HTMLInputElement>("radio").map((radio) => radio.name));
    expect(names.size).toBe(2);
    expect(screen.getAllByRole("radio", { checked: true })).toHaveLength(2);
  });

  test("disables every option together", () => {
    render(<Segmented label="Rows" options={options} value="compact" onChange={vi.fn()} disabled />);
    for (const radio of screen.getAllByRole("radio")) {
      expect(radio).toBeDisabled();
    }
  });
});

describe("TextField", () => {
  test("ties the label and the hint to the input", () => {
    render(<TextField label="Alias" hint="Clients ask for the model by this name." />);
    const input = screen.getByRole("textbox", { name: "Alias" });
    expect(input).toHaveAccessibleDescription("Clients ask for the model by this name.");
    expect(input).not.toHaveAttribute("aria-invalid");
  });

  test("shows the error in place of the hint, and marks the input", () => {
    render(
      <TextField
        label="Port"
        hint="A port that is free."
        error="Enter a port from 1024 to 65535."
        defaultValue="80000"
      />,
    );
    const input = screen.getByRole("textbox", { name: "Port" });
    expect(input).toBeInvalid();
    expect(input).toHaveAccessibleDescription(/Enter a port from 1024 to 65535\./);
    // The icon of the error has a name, so the kind does not depend on colour.
    expect(screen.getByRole("img", { name: "Error" })).toBeInTheDocument();
    expect(screen.queryByText("A port that is free.")).not.toBeInTheDocument();
  });

  test("keeps a hidden label for a screen reader", () => {
    render(<TextField label="Search models" hideLabel />);
    expect(screen.getByRole("textbox", { name: "Search models" })).toBeInTheDocument();
  });

  test("gives the caller the element", () => {
    const ref = { current: null as HTMLInputElement | null };
    render(<TextField label="Alias" ref={ref} />);
    expect(ref.current).toBe(screen.getByRole("textbox"));
  });

  test.each([
    [{ hint: "A hint" }, "hint-id"],
    [{ hint: "A hint", error: "An error" }, "error-id"],
    [{ error: "An error" }, "error-id"],
    [{}, undefined],
  ])("describedBy(%o) is %s", (parts, expected) => {
    expect(describedBy(parts, "hint-id", "error-id")).toBe(expected);
  });

  test.each([
    [{ hint: "A hint" }, "hint-id other-id"],
    [{ error: "An error" }, "error-id other-id"],
    [{}, "other-id"],
  ])("describedBy(%o) puts the description of the caller last: %s", (parts, expected) => {
    expect(describedBy(parts, "hint-id", "error-id", "other-id")).toBe(expected);
  });

  test("joinIds leaves out what is missing", () => {
    expect(joinIds("a", undefined, "b")).toBe("a b");
    expect(joinIds(undefined, "")).toBeUndefined();
    expect(joinIds()).toBeUndefined();
  });

  test("keeps the text of a tooltip as a second description", () => {
    render(
      <Tooltip text="Clients ask for the model by this name.">
        <TextField label="Alias" hint="Letters, digits and dashes." />
      </Tooltip>,
    );
    expect(screen.getByRole("textbox", { name: "Alias" })).toHaveAccessibleDescription(
      "Letters, digits and dashes. Clients ask for the model by this name.",
    );
  });

  test("keeps the text of a tooltip as its only description", () => {
    render(
      <Tooltip text="Clients ask for the model by this name.">
        <TextField label="Alias" />
      </Tooltip>,
    );
    expect(screen.getByRole("textbox", { name: "Alias" })).toHaveAccessibleDescription(
      "Clients ask for the model by this name.",
    );
  });
});

describe("Select", () => {
  const options = [
    { value: "q5", label: "Q5_K_M, 8.6 GB" },
    { value: "q8", label: "Q8_0, 12.9 GB" },
    { value: "f16", label: "F16, 24.1 GB", disabled: true },
  ];

  test("is the system's select, with a name and its options", () => {
    render(<Select label="Variant" options={options} defaultValue="q5" />);
    const select = screen.getByRole("combobox", { name: "Variant" });
    expect(select).toHaveValue("q5");
    expect(screen.getAllByRole("option")).toHaveLength(3);
    expect(screen.getByRole("option", { name: "F16, 24.1 GB" })).toBeDisabled();
  });

  test("reports the option the user picks", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Select label="Variant" options={options} defaultValue="q5" onChange={onChange} />);
    await user.selectOptions(screen.getByRole("combobox"), "q8");
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(screen.getByRole("combobox")).toHaveValue("q8");
  });

  test("shows an error and marks the select", () => {
    render(
      <Select
        label="Variant"
        options={options}
        defaultValue="q8"
        error="This variant does not fit in the GPU memory share."
      />,
    );
    const select = screen.getByRole("combobox", { name: "Variant" });
    expect(select).toBeInvalid();
    expect(select).toHaveAccessibleDescription(
      /This variant does not fit in the GPU memory share\./,
    );
  });

  test("keeps the text of a tooltip as a second description", () => {
    render(
      <Tooltip text="The variant sets the size and the quality.">
        <Select label="Variant" options={options} defaultValue="q5" hint="Pick one that fits." />
      </Tooltip>,
    );
    expect(screen.getByRole("combobox", { name: "Variant" })).toHaveAccessibleDescription(
      "Pick one that fits. The variant sets the size and the quality.",
    );
  });
});

describe("Link", () => {
  test("changes the page without a reload for a path inside the workbench", async () => {
    const user = userEvent.setup();
    const { hook, history } = memoryLocation({ path: "/", record: true });
    render(
      <Router hook={hook}>
        <Link href="/models">Open Models</Link>
      </Router>,
    );
    const link = screen.getByRole("link", { name: "Open Models" });
    expect(link).toHaveAttribute("href", "/models");
    await user.click(link);
    expect(history).toEqual(["/", "/models"]);
  });

  test("opens an external address in a new window, and says so", () => {
    render(
      <Link href="https://example.com/card" external>
        Model card
      </Link>,
    );
    const link = screen.getByRole("link", { name: "Model card External link" });
    expect(link).toHaveAttribute("target", "_blank");
    expect(link.getAttribute("rel")).toContain("noopener");
    expect(link.getAttribute("rel")).toContain("noreferrer");
  });
});

describe("a control with its engine name", () => {
  test("a field shows its code as secondary text, apart from its name", () => {
    render(<TextField label="Context length" code="max-context" />);
    const field = screen.getByRole("textbox", { name: "Context length" });
    expect(field).toHaveAccessibleName("Context length");
    expect(field).toHaveAccessibleDescription("max-context");
    expect(screen.getByText("max-context")).toBeInTheDocument();
  });

  test("a switch shows its code as secondary text, apart from its name", () => {
    render(<Switch label="Warm start" code="warm-start" />);
    const toggle = screen.getByRole("switch", { name: "Warm start" });
    expect(toggle).toHaveAccessibleName("Warm start");
    expect(toggle).toHaveAccessibleDescription("warm-start");
  });
});
