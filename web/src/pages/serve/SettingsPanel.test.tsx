import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";

import { PrefsProvider } from "../../app/prefs";
import { fakeModel, fakeModelSettings } from "../../test/fakeDaemon";
import { SettingsPanel, type SettingsPanelProps } from "./SettingsPanel";

function renderPanel(overrides: Partial<SettingsPanelProps> = {}) {
  const props: SettingsPanelProps = {
    model: fakeModel,
    settings: fakeModelSettings,
    readError: null,
    last: {},
    busy: false,
    problems: {},
    loadMessage: null,
    onLoad: vi.fn(),
    onClose: vi.fn(),
    ...overrides,
  };
  render(
    <PrefsProvider>
      <SettingsPanel {...props} />
    </PrefsProvider>,
  );
  return props;
}

describe("SettingsPanel", () => {
  test("renders a control for each type of setting", () => {
    renderPanel();
    expect(screen.getByRole("dialog", { name: "Launch settings for Demo Chat 1B" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Context" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Load time" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Chat template" })).toBeInTheDocument();
    expect(screen.getByLabelText("Warm start")).toBeInTheDocument();
    const fail = screen.getByRole("combobox", { name: "Fail" });
    expect(Array.from(fail.querySelectorAll("option")).map((o) => o.textContent)).toEqual(["none", "load", "crash"]);
    expect(screen.getByRole("group", { name: "Common settings" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Advanced settings" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Context" })).toHaveAccessibleDescription(
      expect.stringContaining("The model states a context of 8,192 tokens."),
    );
  });

  test("loads with the changed values", async () => {
    const user = userEvent.setup();
    const props = renderPanel();
    const context = screen.getByRole("textbox", { name: "Context" });
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(screen.getByLabelText("Warm start"));
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).toHaveBeenCalledTimes(1);
    expect(props.onLoad).toHaveBeenCalledWith({ context: 4096, "warm-start": true });
  });

  test("shows a refused value beside its field", () => {
    const message = 'option "context" must be at least 256 tokens';
    renderPanel({ problems: { context: message } });
    const context = screen.getByRole("textbox", { name: "Context" });
    expect(context).toHaveAttribute("aria-invalid", "true");
    expect(context).toHaveAccessibleDescription(expect.stringContaining(message));
  });

  test("refuses a text that is no number", async () => {
    const user = userEvent.setup();
    const props = renderPanel();
    const context = screen.getByRole("textbox", { name: "Context" });
    await user.clear(context);
    await user.type(context, "lots");
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).not.toHaveBeenCalled();
    expect(screen.getByText("Enter a number, or leave the field empty for the default.")).toBeInTheDocument();
  });

  test("fills in the last values again", () => {
    renderPanel({ last: { context: 4096, fail: "crash" } });
    expect(screen.getByRole("textbox", { name: "Context" })).toHaveValue("4096");
    expect(screen.getByRole("combobox", { name: "Fail" })).toHaveValue("crash");
  });

  test("says that it reads the settings", () => {
    renderPanel({ settings: undefined });
    expect(screen.getByText("Reading the launch settings")).toBeInTheDocument();
  });
});
