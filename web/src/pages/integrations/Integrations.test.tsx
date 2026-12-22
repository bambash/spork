import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeIntegration, fakeIntegrationList } from "../../test/fakeDaemon";
import { Integrations } from "./Integrations";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.restoreAllMocks();
});

/** Renders the Integrations page signed in to a fake daemon. */
async function renderIntegrations(daemon = new FakeDaemon()): Promise<FakeDaemon> {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/integrations" });
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Integrations />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return daemon;
}

/** The card of one tool, found by its title. */
function card(title: string): Promise<HTMLElement> {
  return screen.findByRole("group", { name: title });
}

/** Opens the disclosure of the agents that are not on this machine, as a person does. */
async function openNotFound(user: ReturnType<typeof userEvent.setup>): Promise<void> {
  const button = await screen.findByRole("button", { name: /Agents that are not on this machine/ });
  expect(button).toHaveAttribute("aria-expanded", "false");
  await user.click(button);
}

describe("the Integrations page", () => {
  test("shows the agents on this machine first, and the missing ones in a closed disclosure with their count", async () => {
    const user = userEvent.setup();
    await renderIntegrations();
    const claude = await card("Claude Code");
    expect(within(claude).getByText("Found, not set up")).toBeInTheDocument();
    expect(within(claude).getByText("/home/example/.claude/settings.json")).toBeInTheDocument();
    expect(within(claude).getByRole("link", { name: /Checked against the documentation on 2026-12-19/ })).toHaveAttribute(
      "href",
      "https://code.claude.com/docs/en/env-vars",
    );
    expect(within(claude).getByText(/ANTHROPIC_AUTH_TOKEN/)).toBeInTheDocument();
    expect(within(claude).getByRole("button", { name: /copy/i })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Agents that are not on this machine (1)" })).toBeInTheDocument();
    expect(screen.queryByRole("group", { name: "Example Tool" })).not.toBeInTheDocument();
    await openNotFound(user);
    const example = await card("Example Tool");
    expect(within(example).getByText("Not found")).toBeInTheDocument();
  });

  test("the card of the agents on this machine shows its state, and the page says to load a model first", async () => {
    await renderIntegrations();
    const claude = await card("Claude Code");
    expect(within(claude).getByText("/home/example/.claude/settings.json")).toBeInTheDocument();
    expect(
      await screen.findByText("Load a model on Models first. The setup writes the name of the loaded model."),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Models" })).toHaveAttribute("href", "/models");
  });

  test("the not-found card has no Preview and no Apply", async () => {
    const user = userEvent.setup();
    await renderIntegrations();
    await openNotFound(user);
    const example = await card("Example Tool");
    expect(within(example).queryByRole("button", { name: "Preview" })).toBeNull();
    expect(within(example).queryByRole("button", { name: "Apply" })).toBeNull();
  });

  test("Preview shows the diff with the key masked, then Apply sends its token and the card reads Set up", async () => {
    const user = userEvent.setup();
    const daemon = await renderIntegrations();
    const claude = await card("Claude Code");
    await user.click(within(claude).getByRole("button", { name: "Preview" }));

    const preview = await within(claude).findByRole("group", { name: "Preview of the change for Claude Code" });
    expect(within(preview).getByLabelText("The change as a diff")).toHaveTextContent("spork_********");
    await user.click(within(preview).getByRole("button", { name: "Apply" }));

    expect(await within(claude).findByText("The change is applied.")).toBeInTheDocument();
    expect(daemon.integrationApplies).toEqual([expect.objectContaining({ token: expect.any(String) })]);
    await waitFor(() => expect(within(claude).getByText("Set up")).toBeInTheDocument());
  });

  test("an apply refused with integration_token_invalid says the preview is no longer valid", async () => {
    const user = userEvent.setup();
    const daemon = await renderIntegrations();
    daemon.refuseIntegration = {
      status: 400,
      code: "integration_token_invalid",
      message: "The file changed after the preview.",
    };
    const claude = await card("Claude Code");
    await user.click(within(claude).getByRole("button", { name: "Preview" }));
    const preview = await within(claude).findByRole("group", { name: "Preview of the change for Claude Code" });
    await user.click(within(preview).getByRole("button", { name: "Apply" }));
    expect(await within(claude).findByText("The preview is no longer valid.")).toBeInTheDocument();
  });

  test("an undo refused with integration_file_changed says the change was not undone and gives the reason", async () => {
    const user = userEvent.setup();
    const daemon = await renderIntegrations();
    daemon.integrationList = fakeIntegrationList();
    daemon.integrationList.integrations[0] = fakeIntegration({
      state: "applied",
      key_name: "Claude Code",
      backup: "/home/example/.claude/settings.json.spork-backup-20260101T120000Z",
    });
    daemon.refuseIntegration = {
      status: 409,
      code: "integration_file_changed",
      message: "The file changed after Spork wrote it, so Spork does not put the old file back.",
    };
    const claude = await card("Claude Code");
    await user.click(within(claude).getByRole("button", { name: "Undo" }));
    expect(await within(claude).findByText("The change was not undone.")).toBeInTheDocument();
    expect(within(claude).getByText(/does not put the old file back/)).toBeInTheDocument();
  });

  test("a test shows its message, and a failed test says so", async () => {
    const user = userEvent.setup();
    const daemon = await renderIntegrations();
    daemon.integrationList.integrations[0] = fakeIntegration({ state: "applied" });
    const claude = await card("Claude Code");
    await user.click(within(claude).getByRole("button", { name: "Test" }));
    expect(await within(claude).findByText("The test passed.")).toBeInTheDocument();
    expect(within(claude).getByText("The gateway answered with the model example-model-7b.")).toBeInTheDocument();

    daemon.integrationTest = { ...daemon.integrationTest, ok: false, status: 401, message: "The gateway refused the key." };
    await user.click(within(claude).getByRole("button", { name: "Test" }));
    expect(await within(claude).findByText("The test failed.")).toBeInTheDocument();
  });

  test("read-only shows the demo notice and offers no Apply after a preview", async () => {
    const user = userEvent.setup();
    const daemon = await renderIntegrations();
    daemon.integrationList = { ...fakeIntegrationList(), read_only: true };
    expect(await screen.findByText("Demo mode")).toBeInTheDocument();
    const claude = await card("Claude Code");
    await user.click(within(claude).getByRole("button", { name: "Preview" }));
    const preview = await within(claude).findByRole("group", { name: "Preview of the change for Claude Code" });
    expect(within(preview).queryByRole("button", { name: "Apply" })).toBeNull();
  });

  test("without the integrations service the page says they are not available", async () => {
    const daemon = new FakeDaemon();
    daemon.integrationService = "off";
    await renderIntegrations(daemon);
    expect(await screen.findByText("Integrations are not available")).toBeInTheDocument();
  });

  test("no text of the page holds a key value", async () => {
    await renderIntegrations();
    await card("Claude Code");
    const text = document.body.textContent ?? "";
    expect(text).not.toMatch(/spork_(?!\*{8})/);
  });
});
