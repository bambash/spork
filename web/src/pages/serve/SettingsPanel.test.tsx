import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";

import { ApiProvider } from "../../api/provider";
import {
  ProposalMachineUnknown,
  ProposalModelUnreadable,
  ProposalNoRule,
  ProposalNotSpark,
  ProposalProposed,
  ProposalRuleResidentBudget30,
  ReplacesDefault,
  ReplacesSaved,
  SettingSourceDefaultContext,
  SettingSourceProposal,
  SettingSourceSaved,
  type ModelSettingsResponse,
  type Setting,
} from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeModelSettings } from "../../test/fakeDaemon";
import { ModelFactsPanel } from "./ModelFacts";
import { LaunchSettings, type LaunchSettingsProps } from "./SettingsPanel";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/**
 * Opens a closed section of the panel by its button. The launch settings and
 * the facts sit in closed sections, so most tests open them first.
 */
async function openSection(user: ReturnType<typeof userEvent.setup>, name: RegExp | string): Promise<void> {
  const button = await screen.findByRole("button", { name });
  if (button.getAttribute("aria-expanded") === "false") {
    await user.click(button);
  }
}

/**
 * The open row of a model: its launch settings, then its facts. Both
 * sections are open unless the test asks for the closed default view.
 */
async function renderPanel(
  overrides: Partial<LaunchSettingsProps> = {},
  daemon = new FakeDaemon(),
  options: { closed?: boolean } = {},
) {
  current = await signedInApi(daemon);
  const props: LaunchSettingsProps = {
    settings: fakeModelSettings,
    readError: null,
    busy: false,
    problems: {},
    loadMessage: null,
    describeError: (error) => (error instanceof Error ? error.message : "unknown"),
    onLoad: vi.fn(),
    ...overrides,
  };
  render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <LaunchSettings {...props} />
        <ModelFactsPanel model="demo-chat" describeError={(error) => (error instanceof Error ? error.message : "unknown")} />
      </ApiProvider>
    </PrefsProvider>,
  );
  if (options.closed !== true) {
    const user = userEvent.setup();
    if (props.settings !== undefined && props.readError === null) {
      await openSection(user, /^Advanced settings/);
      const more = screen.queryByRole("button", { name: /^More engine settings/ });
      if (more !== null && more.getAttribute("aria-expanded") === "false") {
        await user.click(more);
      }
    }
    await openSection(user, "What clients are told");
  }
  return { props, daemon };
}

// The demo model with a proposed load time, in place of the default of the engine. Invented values.
const proposedSettings: ModelSettingsResponse = {
  ...fakeModelSettings,
  proposal: {
    status: ProposalProposed,
    reason: "",
    ignored: false,
    applies: true,
    values: [
      {
        key: "load-time", value: 0.5, rule: ProposalRuleResidentBudget30, note: "FN-46", verified: true,
        reason: "A sample reason.", replaces: 2, replaces_source: ReplacesDefault,
      },
    ],
  },
};

describe("LaunchSettings", () => {
  test("renders a control for each type of setting", async () => {
    await renderPanel();
    expect(screen.getByRole("textbox", { name: "Context length" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Load time" })).toBeInTheDocument();
    expect(screen.getByLabelText("Warm start")).toBeInTheDocument();
    const fail = screen.getByRole("combobox", { name: "Fail" });
    expect(screen.getByRole("textbox", { name: "Chat template" })).toBeInTheDocument();
    expect(Array.from(fail.querySelectorAll("option")).map((o) => o.textContent)).toEqual(["none", "load", "crash"]);
    expect(screen.getByRole("group", { name: "Common settings" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "More engine settings (2)" })).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveAccessibleDescription(
      expect.stringContaining("The model states a context of 262,144 tokens."),
    );
  });

  test("shows what clients are told under the launch settings", async () => {
    await renderPanel();
    expect(screen.getByRole("button", { name: "What clients are told" })).toHaveAttribute("aria-expanded", "true");
    expect(await screen.findByText("262,144 tokens, from the model file")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save what clients are told" })).toBeInTheDocument();
  });

  test("saving the launch settings sends no facts, and saving the facts sends no launch settings", async () => {
    const user = userEvent.setup();
    const { daemon } = await renderPanel();
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(screen.getByRole("button", { name: "Save for this model" }));
    await waitFor(() => expect(daemon.settingsSaves).toHaveLength(1));
    expect(daemon.factsSaves).toEqual([]);
    expect(daemon.factsClears).toEqual([]);

    await user.click(await screen.findByRole("button", { name: "Save what clients are told" }));
    await waitFor(() => expect(daemon.factsSaves).toHaveLength(1));
    expect(daemon.settingsSaves).toHaveLength(1);
    expect(daemon.settingsClears).toEqual([]);
  });

  test("an unsaved launch setting survives a save of the facts, and an unsaved fact survives a save of the launch settings", async () => {
    const user = userEvent.setup();
    const { daemon } = await renderPanel();
    const context = screen.getByRole("textbox", { name: "Context length" });
    const reply = await screen.findByRole("textbox", { name: "Longest reply" });

    await user.clear(context);
    await user.type(context, "4096");
    await user.type(reply, "1000");
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    await waitFor(() => expect(daemon.factsSaves).toHaveLength(1));
    expect(context).toHaveValue("4096");
    expect(daemon.settingsSaves).toEqual([]);

    await user.clear(reply);
    await user.type(reply, "1500");
    await user.click(screen.getByRole("button", { name: "Save for this model" }));
    await waitFor(() => expect(daemon.settingsSaves).toEqual([{ model: "demo-chat", options: { context: 4096 } }]));
    expect(reply).toHaveValue("1500");
    expect(daemon.factsSaves).toHaveLength(1);
  });

  test("loads with the changed values", async () => {
    const user = userEvent.setup();
    const { props } = await renderPanel();
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(screen.getByLabelText("Warm start"));
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).toHaveBeenCalledTimes(1);
    expect(props.onLoad).toHaveBeenCalledWith({ context: 4096, "warm-start": true }, true);
  });

  test("shows a refused value beside its field", async () => {
    const message = 'option "context" must be at least 256 tokens';
    await renderPanel({ problems: { context: message } });
    const context = screen.getByRole("textbox", { name: "Context length" });
    expect(context).toHaveAttribute("aria-invalid", "true");
    expect(context).toHaveAccessibleDescription(expect.stringContaining(message));
  });

  test("refuses a text that is no number", async () => {
    const user = userEvent.setup();
    const { props } = await renderPanel();
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.clear(context);
    await user.type(context, "lots");
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).not.toHaveBeenCalled();
    expect(screen.getByText("Enter a number, or leave the field empty for the default.")).toBeInTheDocument();
  });

  test("fills in the saved values", async () => {
    await renderPanel({ settings: { ...fakeModelSettings, saved: { context: 4096, fail: "crash" } } });
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveValue("4096");
    expect(screen.getByRole("combobox", { name: "Fail" })).toHaveValue("crash");
  });

  test("says that it reads the settings", async () => {
    await renderPanel({ settings: undefined });
    expect(screen.getByText("Reading the launch settings")).toBeInTheDocument();
  });

  test("saves the values of the form and loads nothing", async () => {
    const user = userEvent.setup();
    const { props, daemon } = await renderPanel();
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(screen.getByRole("button", { name: "Save for this model" }));
    await waitFor(() => expect(daemon.settingsSaves).toEqual([{ model: "demo-chat", options: { context: 4096 } }]));
    expect(await screen.findByText("The settings are saved. A load uses them unless you change a field first.")).toBeInTheDocument();
    expect(props.onLoad).not.toHaveBeenCalled();
  });

  test("clears the saved settings and empties the fields", async () => {
    const user = userEvent.setup();
    const settings = {
      ...fakeModelSettings,
      saved: { context: 4096 },
      effective: [{ key: "context", value: 4096, source: SettingSourceSaved }],
    };
    const { daemon } = await renderPanel({ settings });
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveValue("4096");
    await user.click(screen.getByRole("button", { name: "Clear saved settings" }));
    await waitFor(() => expect(daemon.settingsClears).toEqual(["demo-chat"]));
    expect(await screen.findByText("The saved settings are cleared.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveValue("");
  });

  test("offers no clear when nothing is saved", async () => {
    await renderPanel();
    expect(screen.queryByRole("button", { name: "Clear saved settings" })).not.toBeInTheDocument();
  });

  test("says what a load uses and where each value comes from", async () => {
    const user = userEvent.setup();
    const settings = {
      ...fakeModelSettings,
      saved: { "load-time": 1 },
      effective: [
        { key: "load-time", value: 1, source: SettingSourceSaved },
        { key: "context", value: 8192, source: SettingSourceDefaultContext },
      ],
    };
    await renderPanel({ settings });
    const plan = screen.getByRole("region", { name: "Settings for this load" });
    expect(plan).toHaveTextContent(/load-time1\ss, saved setting/);
    expect(plan).toHaveTextContent(/context8,192\stokens, full context of the model/);

    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.type(context, "4096");
    expect(plan).toHaveTextContent(/context4,096\stokens, changed here/);
    expect(plan).not.toHaveTextContent(/full context of the model/);
  });

  test("lists the saved values that the engine no longer takes", async () => {
    const message = 'The engine no longer takes the setting "warp-drive", so a start leaves the saved value out.';
    await renderPanel({
      settings: {
        ...fakeModelSettings,
        saved: { "warp-drive": true },
        saved_problems: [{ code: "option_unknown", key: "warp-drive", message }],
      },
    });
    expect(screen.getByText("Some saved settings are left out, because the engine no longer takes them.")).toBeInTheDocument();
    expect(screen.getByText(`warp-drive: ${message}`)).toBeInTheDocument();
  });

  test("shows a refused save beside its field", async () => {
    const user = userEvent.setup();
    const message = 'option "context" must be at least 256 tokens';
    const daemon = new FakeDaemon();
    daemon.refuseSettingsSave = {
      status: 400,
      code: "option_value_invalid",
      message: "Spork cannot save these launch settings.",
      detail: { key: "context", problems: [{ code: "option_value_invalid", key: "context", message }] },
    };
    await renderPanel({}, daemon);
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.type(context, "64");
    await user.click(screen.getByRole("button", { name: "Save for this model" }));
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(context).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByText("The settings were not saved.")).toBeInTheDocument();
  });

  test("an untouched form with nothing saved loads the engine's full context and saves no context", async () => {
    const user = userEvent.setup();
    const { props, daemon } = await renderPanel();
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveValue("");
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveAttribute(
      "placeholder",
      expect.stringContaining("262,144"),
    );
    const plan = screen.getByRole("region", { name: "Settings for this load" });
    expect(plan).toHaveTextContent(/context262,144\stokens, full context of the model/);
    expect(plan).not.toHaveTextContent(/changed here/);

    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).toHaveBeenCalledWith({}, false);

    await user.click(screen.getByRole("button", { name: "Save for this model" }));
    await waitFor(() => expect(daemon.settingsSaves).toEqual([{ model: "demo-chat", options: {} }]));
    expect(daemon.settingsSaves[0]?.options).not.toHaveProperty("context");
  });

  test("a typed context is sent even when it equals the engine default, and is labelled as changed here", async () => {
    const user = userEvent.setup();
    const { props } = await renderPanel();
    await user.type(screen.getByRole("textbox", { name: "Context length" }), "8192");
    expect(screen.getByRole("region", { name: "Settings for this load" })).toHaveTextContent(
      /context8,192\stokens, changed here/,
    );
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).toHaveBeenCalledWith({ context: 8192 }, true);
  });

  test("a saved context fills the field and is sent", async () => {
    const user = userEvent.setup();
    const settings = {
      ...fakeModelSettings,
      saved: { context: 4096 },
      effective: [{ key: "context", value: 4096, source: SettingSourceSaved }],
    };
    const { props } = await renderPanel({ settings });
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveValue("4096");
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).toHaveBeenCalledWith({ context: 4096 }, false);
  });

  test("says that the load uses the saved settings when the form names none", async () => {
    const user = userEvent.setup();
    const settings = {
      ...fakeModelSettings,
      saved: { context: 4096 },
      effective: [{ key: "context", value: 4096, source: SettingSourceSaved }],
    };
    const { props } = await renderPanel({ settings });
    expect(screen.queryByText(/names no setting/)).not.toBeInTheDocument();
    await user.clear(screen.getByRole("textbox", { name: "Context length" }));
    expect(
      screen.getByText(
        "The form names no setting, so the load uses the saved settings of the model. To load without them, clear the saved settings first.",
      ),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).toHaveBeenCalledWith({}, true);
  });

  test("an edit removes the mark of a refused save", async () => {
    const user = userEvent.setup();
    const message = 'option "context" must be at least 256 tokens';
    const daemon = new FakeDaemon();
    daemon.refuseSettingsSave = {
      status: 400,
      code: "option_value_invalid",
      message: "Spork cannot save these launch settings.",
      detail: { key: "context", problems: [{ code: "option_value_invalid", key: "context", message }] },
    };
    await renderPanel({}, daemon);
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.type(context, "64");
    await user.click(screen.getByRole("button", { name: "Save for this model" }));
    expect(await screen.findByText(message)).toBeInTheDocument();
    await user.type(context, "0");
    expect(screen.queryByText(message)).not.toBeInTheDocument();
    expect(context).not.toHaveAttribute("aria-invalid", "true");
    expect(screen.queryByText("The settings were not saved.")).not.toBeInTheDocument();
  });

  test("while a save runs, Load and Clear are disabled", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    let release: () => void = () => undefined;
    daemon.settingsGate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const settings = {
      ...fakeModelSettings,
      saved: { context: 4096 },
      effective: [{ key: "context", value: 4096, source: SettingSourceSaved }],
    };
    await renderPanel({ settings }, daemon);
    await user.click(screen.getByRole("button", { name: "Save for this model" }));
    expect(screen.getByRole("button", { name: "Load" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Clear saved settings" })).toBeDisabled();
    release();
    await waitFor(() => expect(daemon.settingsSaves).toHaveLength(1));
  });

  test("a refused clear keeps the form values and the saved state", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.refuseSettingsClear = { status: 500, code: "internal", message: "The clear failed." };
    const settings = {
      ...fakeModelSettings,
      saved: { context: 4096 },
      effective: [{ key: "context", value: 4096, source: SettingSourceSaved }],
    };
    await renderPanel({ settings }, daemon);
    await user.click(screen.getByRole("button", { name: "Clear saved settings" }));
    expect(await screen.findByText("The settings were not saved.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveValue("4096");
    expect(screen.getByRole("button", { name: "Clear saved settings" })).toBeInTheDocument();
    expect(daemon.settingsClears).toEqual([]);
  });

  test("saved values of each type fill the form and are sent with their types", async () => {
    const user = userEvent.setup();
    const threads: Setting = {
      key: "threads", label: "Threads", help: "The threads.", type: "int", group: "advanced", unit: "",
      min: null, max: null, choices: [], default: null,
    };
    const settings = {
      ...fakeModelSettings,
      settings: [...fakeModelSettings.settings, threads],
      saved: { "load-time": 0.6, context: 32_000_000_000, threads: 0, "warm-start": true },
      effective: [],
    };
    const { props } = await renderPanel({ settings });
    expect(screen.getByRole("textbox", { name: "Load time" })).toHaveValue("0.6");
    expect(screen.getByRole("textbox", { name: "Context length" })).toHaveValue("32000000000");
    expect(screen.getByRole("textbox", { name: "Threads" })).toHaveValue("0");
    expect(screen.getByLabelText("Warm start")).toBeChecked();

    await user.type(screen.getByRole("textbox", { name: "Chat template" }), "chatml");
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).toHaveBeenCalledWith({
      "load-time": 0.6,
      context: 32_000_000_000,
      threads: 0,
      "warm-start": true,
      "chat-template": "chatml",
    }, true);
  });

  test("shows each proposed value beside its field, with what it replaces and why", async () => {
    await renderPanel({ settings: proposedSettings });
    expect(screen.getByRole("textbox", { name: "Load time" })).toHaveAccessibleDescription(
      expect.stringMatching(/Proposed for this machine: 0\.5\ss, in place of the engine default, 2\ss\./),
    );
    expect(screen.getByRole("textbox", { name: "Load time" })).toHaveAccessibleDescription(
      expect.stringContaining("Measured on the reference machine with 96 GB given to the GPU:"),
    );
    expect(
      screen.getByText("A load that names no settings uses the proposed values. Each field shows its proposal and why."),
    ).toBeInTheDocument();
  });

  test("Use the proposed settings fills the fields, and Load sends them", async () => {
    const user = userEvent.setup();
    const { props, daemon } = await renderPanel({ settings: proposedSettings });
    await user.click(screen.getByRole("button", { name: "Use the proposed settings" }));
    expect(screen.getByRole("textbox", { name: "Load time" })).toHaveValue("0.5");
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(props.onLoad).toHaveBeenCalledWith({ "load-time": 0.5 }, true);
    expect(daemon.proposalChoices).toEqual([]);
    expect(daemon.settingsSaves).toEqual([]);
  });

  test("Ignore the proposal records the choice and loads nothing", async () => {
    const user = userEvent.setup();
    const { props, daemon } = await renderPanel({ settings: proposedSettings });
    await user.click(screen.getByRole("button", { name: "Ignore the proposal" }));
    await waitFor(() => expect(daemon.proposalChoices).toEqual([{ model: "demo-chat", ignored: true }]));
    expect(props.onLoad).not.toHaveBeenCalled();
  });

  test("an ignored proposal leaves the fields alone and offers to show it again", async () => {
    const user = userEvent.setup();
    const settings = { ...proposedSettings, proposal: { ...proposedSettings.proposal, ignored: true, applies: false } };
    const { daemon } = await renderPanel({ settings });
    expect(screen.getByText("Proposal ignored")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Use the proposed settings" })).not.toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Load time" })).not.toHaveAccessibleDescription(
      expect.stringMatching(/Proposed for this machine/),
    );
    await user.click(screen.getByRole("button", { name: "Show the proposal again" }));
    await waitFor(() => expect(daemon.proposalChoices).toEqual([{ model: "demo-chat", ignored: false }]));
  });

  test("says that saved settings come before the proposal", async () => {
    const [value] = proposedSettings.proposal.values;
    const settings = {
      ...proposedSettings,
      saved: { "load-time": 1 },
      effective: [{ key: "load-time", value: 1, source: SettingSourceSaved }],
      proposal: {
        ...proposedSettings.proposal,
        applies: false,
        values: value ? [{ ...value, replaces: 1, replaces_source: ReplacesSaved }] : [],
      },
    };
    await renderPanel({ settings });
    expect(
      screen.getByText(
        "The saved settings of this model come first, so a load does not use the proposed values. Each field shows its proposal and why.",
      ),
    ).toBeInTheDocument();
  });

  test("the plan names a proposed value", async () => {
    const settings = {
      ...proposedSettings,
      effective: [
        { key: "load-time", value: 0.5, source: SettingSourceProposal },
        { key: "context", value: 262_144, source: SettingSourceDefaultContext },
      ],
    };
    await renderPanel({ settings });
    expect(screen.getByRole("region", { name: "Settings for this load" })).toHaveTextContent(
      /load-time0\.5\ss, proposed for this machine/,
    );
  });

  test.each([
    [
      ProposalMachineUnknown,
      "Spork could not tell whether this machine is an RTX Spark, so it proposes no launch settings. Doctor shows what it could not read.",
    ],
    [ProposalModelUnreadable, "Spork could not read the format of the model files, so it proposes no launch settings."],
  ])("says in one sentence why there is no proposal: %s", async (status, sentence) => {
    await renderPanel({
      settings: { ...fakeModelSettings, proposal: { status, reason: "", ignored: false, applies: false, values: [] } },
    });
    expect(screen.getByText(sentence)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Use the proposed settings" })).not.toBeInTheDocument();
  });

  test.each([ProposalNotSpark, ProposalNoRule])("shows nothing for a model without a proposal: %s", async (status) => {
    await renderPanel({
      settings: { ...fakeModelSettings, proposal: { status, reason: "", ignored: false, applies: false, values: [] } },
    });
    expect(await screen.findByRole("button", { name: "What clients are told" })).toBeInTheDocument();
    expect(screen.queryByText(/RTX Spark/)).not.toBeInTheDocument();
    expect(screen.queryByText(/no proposed settings/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Use the proposed settings" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Ignore the proposal" })).not.toBeInTheDocument();
  });
});

describe("LaunchSettings in an open row", () => {
  test("the advanced settings are closed, and their engine settings are one step further", async () => {
    const user = userEvent.setup();
    await renderPanel({}, undefined, { closed: true });
    const disclosure = screen.getByRole("button", { name: "Advanced settings" });
    expect(disclosure).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("textbox", { name: "Context length" })).not.toBeInTheDocument();
    await user.click(disclosure);
    expect(screen.getByRole("button", { name: "More engine settings (2)" })).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("textbox", { name: "Chat template" })).not.toBeInTheDocument();
  });

  test("the advanced settings open by themselves when one of them is refused", async () => {
    await renderPanel({ problems: { fail: "x" } });
    expect(screen.getByRole("button", { name: /Advanced settings/ })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("combobox", { name: "Fail" })).toBeInTheDocument();
  });

  test("Use the proposed settings opens the advanced settings when it fills one", async () => {
    const user = userEvent.setup();
    const proposal: ModelSettingsResponse = {
      ...fakeModelSettings,
      proposal: {
        ...proposedSettings.proposal,
        values: [
          {
            key: "chat-template", value: "chatml", rule: ProposalRuleResidentBudget30, note: "FN-46", verified: true,
            reason: "A sample reason.", replaces: 2, replaces_source: ReplacesDefault,
          },
        ],
      },
    };
    await renderPanel({ settings: proposal }, undefined, { closed: true });
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    await user.click(screen.getByRole("button", { name: "Use the proposed settings" }));
    await user.click(screen.getByRole("button", { name: "More engine settings (2)" }));
    expect(screen.getByRole("textbox", { name: "Chat template" })).toHaveValue("chatml");
  });

  test("an unchanged Load reports no change", async () => {
    const user = userEvent.setup();
    const onLoad = vi.fn();
    await renderPanel({ onLoad });
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(onLoad).toHaveBeenCalledTimes(1);
    expect(onLoad.mock.calls[0]?.[1]).toBe(false);
  });

  test("Load after a change reports the change", async () => {
    const user = userEvent.setup();
    const onLoad = vi.fn();
    await renderPanel({ onLoad });
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.clear(context);
    await user.type(context, "4096");
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(onLoad).toHaveBeenCalledWith({ context: 4096 }, true);
  });

  test("a field changed back counts as unchanged", async () => {
    const user = userEvent.setup();
    const onLoad = vi.fn();
    await renderPanel({ onLoad });
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.clear(context);
    await user.type(context, "4096");
    await user.clear(context);
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(onLoad.mock.calls[0]?.[1]).toBe(false);
  });

  test("the actions are Load, Save and Clear, with no Cancel", async () => {
    const saved: ModelSettingsResponse = { ...fakeModelSettings, saved: { context: 4096 } };
    await renderPanel({ settings: saved });
    const names = screen
      .getAllByRole("button")
      .map((button) => button.textContent)
      .filter((name) => ["Load", "Save for this model", "Clear saved settings", "Cancel"].includes(name ?? ""));
    expect(names).toEqual(["Load", "Save for this model", "Clear saved settings"]);
  });

  test("Load works while the settings are read", async () => {
    const user = userEvent.setup();
    const onLoad = vi.fn();
    await renderPanel({ settings: undefined, onLoad });
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(onLoad).toHaveBeenCalledWith({}, false);
  });

  test("the plan of an unchanged form shows the effective values", async () => {
    const saved: ModelSettingsResponse = {
      ...fakeModelSettings,
      saved: { context: 4096 },
      effective: [{ key: "context", value: 4096, source: SettingSourceSaved }],
    };
    await renderPanel({ settings: saved });
    const plan = screen.getByRole("heading", { name: "Settings for this load" }).closest("section");
    expect(plan).not.toBeNull();
    expect(within(plan as HTMLElement).getByText(/4,096/)).toBeInTheDocument();
  });

  test("the load failure shows above the actions", async () => {
    await renderPanel({ loadMessage: "The engine refused a launch setting." });
    const alert = screen.getByRole("alert");
    const load = screen.getByRole("button", { name: "Load" });
    expect(alert.compareDocumentPosition(load) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test("an open row shows the summary and Load, and no field", async () => {
    await renderPanel({}, undefined, { closed: true });
    expect(screen.getByText(/Spork loads this model with the default settings of Fake engine\./)).toBeVisible();
    expect(screen.getByText(/Context length: 262,144/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Load" })).toBeVisible();
    expect(screen.queryByRole("textbox", { name: "Context length" })).not.toBeInTheDocument();
  });

  test("Load with Advanced settings closed sends no options", async () => {
    const user = userEvent.setup();
    const onLoad = vi.fn();
    await renderPanel({ onLoad }, undefined, { closed: true });
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(onLoad).toHaveBeenCalledTimes(1);
    expect(onLoad.mock.calls[0]?.[1]).toBe(false);
  });

  test("Advanced settings opens to the fields with plain labels and engine names", async () => {
    const user = userEvent.setup();
    await renderPanel({}, undefined, { closed: true });
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    const context = screen.getByRole("textbox", { name: "Context length" });
    expect(context).toBeVisible();
    expect(context).toHaveAccessibleName("Context length");
    expect(context).toHaveAccessibleDescription(expect.stringContaining("context"));
    expect(screen.getByRole("textbox", { name: "Load time" })).toBeVisible();
  });

  test("Save and Clear sit inside Advanced settings", async () => {
    const user = userEvent.setup();
    await renderPanel({ settings: { ...fakeModelSettings, saved: { context: 4096 } } }, undefined, { closed: true });
    // Saved settings are not a surprise: the section stays closed for them.
    expect(screen.getByRole("button", { name: "Advanced settings" })).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("button", { name: "Save for this model" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    expect(screen.getByRole("button", { name: "Save for this model" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Clear saved settings" })).toBeVisible();
  });

  test("a refused field opens Advanced settings, and its button counts the problem", async () => {
    await renderPanel({ problems: { fail: "The engine does not take this value." } }, undefined, { closed: true });
    const button = screen.getByRole("button", { name: /Advanced settings/ });
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(button).toHaveTextContent("1 to fix");
  });

  test("saved settings that the engine no longer takes show outside Advanced settings", async () => {
    const settings: ModelSettingsResponse = {
      ...fakeModelSettings,
      saved_problems: [{ code: "option_unknown", key: "warp-drive", message: "The engine no longer takes it." }],
    } as ModelSettingsResponse;
    await renderPanel({ settings }, undefined, { closed: true });
    expect(screen.getByText("Some saved settings are left out, because the engine no longer takes them.")).toBeVisible();
    expect(screen.getByRole("button", { name: "Advanced settings" })).toHaveAttribute("aria-expanded", "false");
  });

  test("after an edit and a close, the summary says that changed values are used", async () => {
    const user = userEvent.setup();
    await renderPanel({}, undefined, { closed: true });
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    await user.type(screen.getByRole("textbox", { name: "Context length" }), "4096");
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    expect(
      screen.getByText(/^Spork loads this model with the values that you changed under Advanced settings\./),
    ).toBeVisible();
  });

  test("a model whose engine does not work shows the caution with Open Engines, and Load stays on", async () => {
    await renderPanel({ settings: { ...fakeModelSettings, engine: "missing", engine_name: "Missing engine" } }, undefined, {
      closed: true,
    });
    expect(await screen.findByText("Missing engine is not installed, so this model cannot load yet.")).toBeVisible();
    expect(screen.getByRole("link", { name: "Open Engines" })).toHaveAttribute("href", "/models/engines");
    expect(screen.getByRole("button", { name: "Load" })).toBeEnabled();
  });

  test("a typed value is sent by Load after Advanced settings closes", async () => {
    const user = userEvent.setup();
    const onLoad = vi.fn();
    await renderPanel({ onLoad }, undefined, { closed: true });
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    await user.type(screen.getByRole("textbox", { name: "Context length" }), "4096");
    await user.click(screen.getByRole("button", { name: "Advanced settings" }));
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(onLoad).toHaveBeenCalledTimes(1);
    expect(onLoad.mock.calls[0]?.[0]).toEqual({ context: 4096 });
    expect(onLoad.mock.calls[0]?.[1]).toBe(true);
  });

  test("Advanced settings says how many values changed: none, one, two, and none again", async () => {
    const user = userEvent.setup();
    await renderPanel({}, undefined, { closed: true });
    const advanced = screen.getByRole("button", { name: "Advanced settings" });
    const count = () => screen.queryByText(/^\d+ changed$/);
    expect(count()).not.toBeInTheDocument();
    await user.click(advanced);
    await user.type(screen.getByRole("textbox", { name: "Context length" }), "4096");
    expect(screen.getByText("1 changed")).toBeVisible();
    const loadTime = screen.getByRole("textbox", { name: "Load time" });
    await user.clear(loadTime);
    await user.type(loadTime, "3");
    expect(screen.getByText("2 changed")).toBeVisible();
    await user.clear(screen.getByRole("textbox", { name: "Context length" }));
    expect(screen.getByText("1 changed")).toBeVisible();
    await user.clear(loadTime);
    await user.type(loadTime, "2");
    expect(count()).not.toBeInTheDocument();
  });

  test("endActions come last in the action row", async () => {
    await renderPanel({ endActions: <button type="button">Keep open</button> });
    const end = screen.getByRole("button", { name: "Keep open" });
    const load = screen.getByRole("button", { name: "Load" });
    expect(load.compareDocumentPosition(end) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(end.parentElement?.parentElement?.lastElementChild).toBe(end.parentElement);
  });
});

// A JSON setting of the simple group: the closed object of the demo model. Invented values.
const kernelConfig: Setting = {
  key: "kernel-config", label: "Kernel config", help: "Kernel choices.", type: "json", group: "simple", unit: "",
  min: null, max: null, choices: [], default: null,
  json: {
    max_bytes: 1024, max_depth: 1, max_keys: 8, open: false, key_pattern: "", denied: [], scalars: false,
    value_pattern: "", value_no_double_dot: false,
    fields: [
      { key: "mode", type: "choice", min: null, max: null, choices: ["fast", "safe"], max_len: 0, pattern: "" },
      { key: "steps", type: "int", min: 1, max: 16, choices: [], max_len: 0, pattern: "" },
    ],
  },
};

// The demo model with a JSON setting and a path setting in its simple group.
const withJSON: ModelSettingsResponse = {
  ...fakeModelSettings,
  settings: [
    ...fakeModelSettings.settings,
    kernelConfig,
    {
      key: "hf-config-path", label: "Config path", help: "The config folder.", type: "path", group: "simple", unit: "",
      min: null, max: null, choices: [], default: null,
    },
  ],
};

/** Replaces the text of a text area by a paste, so braces are typed as they are. */
async function replaceText(user: ReturnType<typeof userEvent.setup>, area: HTMLElement, text: string): Promise<void> {
  await user.click(area);
  await user.clear(area);
  await user.paste(text);
}

describe("JSON and path launch settings", () => {
  test("renders a JSON setting as a text area", async () => {
    await renderPanel({ settings: withJSON });
    const area = screen.getByRole("textbox", { name: "Kernel config" });
    expect(area.tagName).toBe("TEXTAREA");
    expect(area).toHaveAttribute("rows", "4");
    expect(area).toHaveAttribute("spellcheck", "false");
    expect(area).toHaveAttribute("autocomplete", "off");
    expect(area).toHaveAccessibleDescription(expect.stringContaining("Kernel choices."));
    expect(area).toHaveAccessibleDescription(expect.stringContaining("A JSON object. Allowed keys: mode, steps."));
    expect(screen.getByRole("button", { name: "Check" })).toHaveAttribute("type", "button");
  });

  test("Check shows the first problem under the field", async () => {
    const user = userEvent.setup();
    await renderPanel({ settings: withJSON });
    const area = screen.getByRole("textbox", { name: "Kernel config" });
    await replaceText(user, area, '{"mode":"slow","steps":99}');
    await user.click(screen.getByRole("button", { name: "Check" }));
    const message = "The value of mode is not allowed in this setting.";
    expect(await screen.findByText(message)).toBeInTheDocument();
    expect(area).toHaveAccessibleDescription(expect.stringContaining(message));
  });

  test("a clean check shows a short plain confirmation in the same place", async () => {
    const user = userEvent.setup();
    await renderPanel({ settings: withJSON });
    const area = screen.getByRole("textbox", { name: "Kernel config" });
    await replaceText(user, area, '{"mode":"fast","steps":4}');
    await user.click(screen.getByRole("button", { name: "Check" }));
    const confirmation = "The JSON is valid. Spork checks it again when you save.";
    expect(await screen.findByText(confirmation)).toBeInTheDocument();
    expect(area).toHaveAccessibleDescription(expect.stringContaining(confirmation));
  });

  test("typing clears the result of a check", async () => {
    const user = userEvent.setup();
    await renderPanel({ settings: withJSON });
    const area = screen.getByRole("textbox", { name: "Kernel config" });
    await replaceText(user, area, '{"mode":"fast","steps":4}');
    await user.click(screen.getByRole("button", { name: "Check" }));
    expect(await screen.findByText("The JSON is valid. Spork checks it again when you save.")).toBeInTheDocument();
    await user.type(area, " ");
    expect(screen.queryByText("The JSON is valid. Spork checks it again when you save.")).not.toBeInTheDocument();
    expect(area).not.toHaveAccessibleDescription(expect.stringContaining("The JSON is valid"));
  });

  test("a refusal of the daemon shows under the field by key", async () => {
    const message = 'option "kernel-config" must be an object of the listed keys';
    await renderPanel({ settings: withJSON, problems: { "kernel-config": message } });
    const area = screen.getByRole("textbox", { name: "Kernel config" });
    expect(area).toHaveAttribute("aria-invalid", "true");
    expect(area).toHaveAccessibleDescription(expect.stringContaining(message));
  });

  test("renders a path setting with the model folder hint", async () => {
    await renderPanel({ settings: withJSON });
    const field = screen.getByRole("textbox", { name: "Config path" });
    expect(field).toHaveAttribute("type", "text");
    expect(field).toHaveAccessibleDescription(expect.stringContaining("The folder of a model in your library."));
  });

  test("an unchanged Load with a saved JSON text sends no options", async () => {
    const user = userEvent.setup();
    const onLoad = vi.fn();
    await renderPanel({ settings: { ...withJSON, saved: { "kernel-config": '{"a":1}' } }, onLoad });
    const area = screen.getByRole("textbox", { name: "Kernel config" });
    expect(area).toHaveValue('{"a":1}');
    await user.click(screen.getByRole("button", { name: "Load" }));
    expect(onLoad).toHaveBeenCalledTimes(1);
    expect(onLoad.mock.calls[0]?.[1]).toBe(false);
  });

  test("Check does not submit the form", async () => {
    const user = userEvent.setup();
    const onLoad = vi.fn();
    await renderPanel({ settings: withJSON, onLoad });
    const area = screen.getByRole("textbox", { name: "Kernel config" });
    await replaceText(user, area, '{"mode":"slow"}');
    await user.click(screen.getByRole("button", { name: "Check" }));
    expect(await screen.findByText("The value of mode is not allowed in this setting.")).toBeInTheDocument();
    expect(onLoad).not.toHaveBeenCalled();
  });

  test("a clean check does not show beside a refusal of the daemon", async () => {
    const user = userEvent.setup();
    const message = 'option "kernel-config" must be an object of the listed keys';
    await renderPanel({ settings: withJSON, problems: { "kernel-config": message } });
    const area = screen.getByRole("textbox", { name: "Kernel config" });
    await replaceText(user, area, '{"mode":"fast","steps":4}');
    await user.click(screen.getByRole("button", { name: "Check" }));
    expect(screen.queryByText("The JSON is valid. Spork checks it again when you save.")).not.toBeInTheDocument();
    expect(area).toHaveAttribute("aria-invalid", "true");
    expect(area).toHaveAccessibleDescription(expect.stringContaining(message));
  });
});

describe("LaunchSettings fit and draft", () => {
  test("the fit slot sits above Load", async () => {
    await renderPanel({ fit: <p>Fit slot of the test</p> });
    const slot = screen.getByText("Fit slot of the test");
    const load = screen.getByRole("button", { name: "Load" });
    expect(slot.compareDocumentPosition(load) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test("reports the form when it opens, and after an edit", async () => {
    const user = userEvent.setup();
    const onDraftChange = vi.fn();
    await renderPanel({ onDraftChange });
    expect(onDraftChange).toHaveBeenLastCalledWith(expect.any(Object), false);
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.clear(context);
    await user.type(context, "4096");
    expect(onDraftChange).toHaveBeenLastCalledWith(expect.objectContaining({ context: 4096 }), true);
  });

  test("reports null while a field holds no number", async () => {
    const user = userEvent.setup();
    const onDraftChange = vi.fn();
    await renderPanel({ onDraftChange });
    const context = screen.getByRole("textbox", { name: "Context length" });
    await user.clear(context);
    await user.type(context, "abc");
    expect(onDraftChange).toHaveBeenLastCalledWith(null, true);
  });
});
