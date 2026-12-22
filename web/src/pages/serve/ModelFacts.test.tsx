import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";

import { ApiProvider } from "../../api/provider";
import { ContextSourceInstance, FactSourceDefault, FactSourceOwner } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeModel, fakeModelFacts } from "../../test/fakeDaemon";
import { ModelFactsPanel } from "./ModelFacts";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the facts panel. Its section opens first, unless the test asks for the closed view. */
async function renderFacts(daemon = new FakeDaemon(), options: { closed?: boolean } = {}): Promise<FakeDaemon> {
  current = await signedInApi(daemon);
  render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <ModelFactsPanel model="demo-chat" describeError={(error) => (error instanceof Error ? error.message : "unknown")} />
      </ApiProvider>
    </PrefsProvider>,
  );
  if (options.closed !== true) {
    await userEvent.setup().click(await screen.findByRole("button", { name: "What clients are told" }));
  }
  return daemon;
}

describe("ModelFactsPanel", () => {
  test("What clients are told is closed and opens to its form", async () => {
    const user = userEvent.setup();
    await renderFacts(new FakeDaemon(), { closed: true });
    const button = screen.getByRole("button", { name: "What clients are told" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText(/^The model list of the gateway states these facts/)).toBeVisible();
    expect(screen.queryByRole("textbox", { name: "Longest reply" })).not.toBeInTheDocument();
    await user.click(button);
    expect(await screen.findByRole("textbox", { name: "Longest reply" })).toBeVisible();
  });

  test("shows the context that the list states and the default reply", async () => {
    await renderFacts();
    expect(await screen.findByText("262,144 tokens, from the model file")).toBeInTheDocument();
    const reply = screen.getByRole("textbox", { name: "Longest reply" });
    expect(reply).toHaveAttribute("placeholder", "32,768");
    expect(reply).toHaveAccessibleDescription(expect.stringContaining("Empty: 32,768 tokens"));
    expect(within(screen.getByRole("group", { name: "Takes images" })).getByRole("radio", { name: "As detected: no" })).toBeChecked();
    expect(within(screen.getByRole("group", { name: "Reasons" })).getByRole("radio", { name: "As detected: not known" })).toBeChecked();
    expect(screen.queryByRole("button", { name: "Clear what clients are told" })).not.toBeInTheDocument();
  });

  test("names the loaded model as the source of the context", async () => {
    const daemon = new FakeDaemon();
    daemon.modelFacts = { ...fakeModelFacts, context_length: 8192, context_source: ContextSourceInstance };
    await renderFacts(daemon);
    expect(await screen.findByText("8,192 tokens, from the loaded model")).toBeInTheDocument();
  });

  test("saves the facts with its own Save", async () => {
    const user = userEvent.setup();
    const daemon = await renderFacts();
    await user.type(await screen.findByRole("textbox", { name: "Longest reply" }), "4096");
    await user.click(within(screen.getByRole("group", { name: "Takes images" })).getByRole("radio", { name: "Yes" }));
    expect(screen.queryByRole("group", { name: "Reasoning levels" })).not.toBeInTheDocument();
    await user.click(within(screen.getByRole("group", { name: "Reasons" })).getByRole("radio", { name: "Yes" }));
    const levels = screen.getByRole("group", { name: "Reasoning levels" });
    await user.click(within(levels).getByRole("checkbox", { name: "high" }));
    await user.click(within(levels).getByRole("checkbox", { name: "low" }));
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    await waitFor(() =>
      expect(daemon.factsSaves).toEqual([
        {
          model: "demo-chat",
          facts: { max_output_tokens: 4096, vision: true, reasoning: true, reasoning_levels: ["low", "high"] },
        },
      ]),
    );
    expect(await screen.findByText("Saved. The model list states it from the next request.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Clear what clients are told" })).toBeInTheDocument();
    expect(daemon.settingsSaves).toEqual([]);
  });

  test("shows the reply limit that the list states, and says why the default is stated over a saved value", async () => {
    const daemon = new FakeDaemon();
    daemon.modelFacts = {
      ...fakeModelFacts,
      max_output_tokens: 2048,
      max_output_source: FactSourceDefault,
      max_output_default: 2048,
      owner: { max_output_tokens: 8192, vision: null, reasoning: null, reasoning_levels: [] },
    };
    await renderFacts(daemon);
    expect(await screen.findByText("2,048 tokens, from the default")).toBeInTheDocument();
    expect(screen.getByText("The list states the default, because a reply limit must be below the context.")).toBeInTheDocument();
  });

  test("does not say why the default is stated when no reply limit is saved", async () => {
    await renderFacts();
    expect(await screen.findByText("32,768 tokens, from the default")).toBeInTheDocument();
    expect(screen.queryByText("The list states the default, because a reply limit must be below the context.")).not.toBeInTheDocument();
  });

  test("refuses a number too long to send, with no request", async () => {
    const user = userEvent.setup();
    const daemon = await renderFacts();
    const reply = await screen.findByRole("textbox", { name: "Longest reply" });
    await user.type(reply, "12345678901234567890");
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    expect(reply).toHaveAccessibleDescription(expect.stringContaining("Enter a whole number of tokens"));
    expect(daemon.factsSaves).toEqual([]);
  });

  test("shows a refusal without a field as a notice in the group", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.refuseFactsSave = { status: 500, code: "internal_error", message: "The disk is full." };
    await renderFacts(daemon);
    await user.type(await screen.findByRole("textbox", { name: "Longest reply" }), "5");
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    expect(await screen.findByText("What clients are told was not saved.")).toBeInTheDocument();
    expect(screen.getByText("The disk is full.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Longest reply" })).not.toHaveAttribute("aria-invalid", "true");
  });

  test("opening the panel for another model shows its facts, and none of the text typed for the first", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.models = [fakeModel, { ...fakeModel, id: "demo-other", name: "Demo Other 1B" }];
    const api = await signedInApi(daemon);
    current = api;
    const panel = (model: string) => (
      <PrefsProvider>
        <ApiProvider api={api.api}>
          <ModelFactsPanel model={model} describeError={(error) => (error instanceof Error ? error.message : "unknown")} />
        </ApiProvider>
      </PrefsProvider>
    );
    const view = render(panel("demo-chat"));
    await user.click(await screen.findByRole("button", { name: "What clients are told" }));
    await user.type(await screen.findByRole("textbox", { name: "Longest reply" }), "4096");
    view.rerender(panel("demo-other"));
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Longest reply" })).toHaveValue(""));
    expect(daemon.factsSaves).toEqual([]);
  });

  test("sends no reasoning levels when Reasons is not Yes", async () => {
    const user = userEvent.setup();
    const daemon = await renderFacts();
    const reasons = within(await screen.findByRole("group", { name: "Reasons" }));
    await user.click(reasons.getByRole("radio", { name: "Yes" }));
    await user.click(within(screen.getByRole("group", { name: "Reasoning levels" })).getByRole("checkbox", { name: "high" }));
    await user.click(reasons.getByRole("radio", { name: "No" }));
    expect(screen.queryByRole("group", { name: "Reasoning levels" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    await waitFor(() => expect(daemon.factsSaves).toHaveLength(1));
    expect(daemon.factsSaves[0]?.facts).toEqual({ max_output_tokens: null, vision: null, reasoning: false, reasoning_levels: [] });
  });

  test("shows a refused reply at its field", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const message = "The longest reply must be a whole number from 1 to 262144 tokens: the context that the model list states. Nothing was saved.";
    daemon.refuseFactsSave = { status: 400, code: "fact_invalid", message, detail: { field: "max_output_tokens" } };
    await renderFacts(daemon);
    const reply = await screen.findByRole("textbox", { name: "Longest reply" });
    await user.type(reply, "999999");
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    await waitFor(() => expect(reply).toHaveAttribute("aria-invalid", "true"));
    expect(reply).toHaveAccessibleDescription(expect.stringContaining("from 1 to 262144 tokens"));
    expect(screen.queryByText("What clients are told was not saved.")).not.toBeInTheDocument();
  });

  test("refuses a reply that is no whole number and sends nothing", async () => {
    const user = userEvent.setup();
    const daemon = await renderFacts();
    const reply = await screen.findByRole("textbox", { name: "Longest reply" });
    await user.type(reply, "12.5");
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    expect(reply).toHaveAccessibleDescription(expect.stringContaining("Enter a whole number of tokens"));
    expect(daemon.factsSaves).toEqual([]);
  });

  test("clears what the owner set with its own Clear", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.modelFacts = {
      ...fakeModelFacts,
      vision: true,
      vision_source: FactSourceOwner,
      owner: { ...fakeModelFacts.owner, vision: true },
    };
    await renderFacts(daemon);
    const images = within(await screen.findByRole("group", { name: "Takes images" }));
    expect(images.getByRole("radio", { name: "Yes" })).toBeChecked();
    await user.click(screen.getByRole("button", { name: "Clear what clients are told" }));
    await waitFor(() => expect(daemon.factsClears).toEqual(["demo-chat"]));
    expect(await screen.findByText("Cleared. The model list states what Spork detects.")).toBeInTheDocument();
    expect(images.getByRole("radio", { name: "As detected: no" })).toBeChecked();
    expect(daemon.settingsClears).toEqual([]);
  });

  test("keeps the alias when another fact is saved", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.modelFacts = { ...fakeModelFacts, owner: { ...fakeModelFacts.owner, alias: "demo-short" } };
    await renderFacts(daemon);
    await user.type(await screen.findByRole("textbox", { name: "Longest reply" }), "4096");
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    await waitFor(() => expect(daemon.factsSaves).toHaveLength(1));
    expect(daemon.factsSaves[0]?.facts).toEqual({
      alias: "demo-short",
      max_output_tokens: 4096,
      vision: null,
      reasoning: null,
      reasoning_levels: [],
    });
    expect(screen.getByRole("textbox", { name: "Short name" })).toHaveValue("demo-short");
  });

  test("sends no short name when the field is empty, which clears it", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.modelFacts = { ...fakeModelFacts, owner: { ...fakeModelFacts.owner, alias: "demo-short" } };
    await renderFacts(daemon);
    const field = await screen.findByRole("textbox", { name: "Short name" });
    await user.clear(field);
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    await waitFor(() => expect(daemon.factsSaves).toHaveLength(1));
    expect(daemon.factsSaves[0]?.facts).not.toHaveProperty("alias");
  });

  test("shows the refusal of a taken short name at its field, with the model that has it", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const message = "Another model has this name: demo-other. Choose another short name.";
    daemon.refuseFactsSave = { status: 400, code: "fact_invalid", message, detail: { field: "alias" } };
    await renderFacts(daemon);
    const field = await screen.findByRole("textbox", { name: "Short name" });
    await user.type(field, "demo-other");
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    await waitFor(() => expect(field).toHaveAttribute("aria-invalid", "true"));
    expect(field).toHaveAccessibleDescription(expect.stringContaining("Another model has this name: demo-other."));
    expect(screen.queryByText("What clients are told was not saved.")).not.toBeInTheDocument();
  });

  test("shows the refusal of a name in the wrong form at its field", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const message = "The short name must be 1 to 64 lower case letters, digits, dots or dashes.";
    daemon.refuseFactsSave = { status: 400, code: "fact_invalid", message, detail: { field: "alias" } };
    await renderFacts(daemon);
    const field = await screen.findByRole("textbox", { name: "Short name" });
    await user.type(field, "Demo Other");
    await user.click(screen.getByRole("button", { name: "Save what clients are told" }));
    await waitFor(() => expect(field).toHaveAttribute("aria-invalid", "true"));
    expect(field).toHaveAccessibleDescription(expect.stringContaining(message));
  });

  test("the short name field does not capitalize, complete or spell-check its text", async () => {
    await renderFacts();
    const field = await screen.findByRole("textbox", { name: "Short name" });
    expect(field).toHaveAttribute("autocapitalize", "none");
    expect(field).toHaveAttribute("autocomplete", "off");
    expect(field).toHaveAttribute("spellcheck", "false");
  });

  test("Clear removes the short name with the other facts", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.modelFacts = { ...fakeModelFacts, owner: { ...fakeModelFacts.owner, alias: "demo-short" } };
    await renderFacts(daemon);
    expect(await screen.findByRole("textbox", { name: "Short name" })).toHaveValue("demo-short");
    await user.click(screen.getByRole("button", { name: "Clear what clients are told" }));
    await waitFor(() => expect(daemon.factsClears).toEqual(["demo-chat"]));
    expect(await screen.findByRole("textbox", { name: "Short name" })).toHaveValue("");
  });
});
