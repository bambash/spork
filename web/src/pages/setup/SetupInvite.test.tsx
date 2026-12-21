import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon } from "../../test/fakeDaemon";
import { SetupInvite } from "./SetupInvite";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the invite in demo mode, signed in to the fake daemon, once it shows. */
async function renderInvite(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  const { hook, history } = memoryLocation({ path: "/", record: true });
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <SetupInvite view={{ kind: "hidden" }} />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  await screen.findByRole("region", { name: "Set up Spork" });
  return history;
}

describe("the invite to setup", () => {
  test("Not now saves dismissed and hides the invite", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    await renderInvite(daemon);
    await user.click(screen.getByRole("button", { name: "Not now" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "Set up Spork" })).not.toBeInTheDocument());
    expect(daemon.setupSaves).toEqual([{ dismissed: true, finished: false, replied: false, skipped: [] }]);
    expect(daemon.setupState.dismissed).toBe(true);
  });

  test("Start setup opens the setup page", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const history = await renderInvite(daemon);
    await user.click(screen.getByRole("button", { name: "Start setup" }));
    expect(history[history.length - 1]).toBe("/setup");
    expect(daemon.setupSaves).toEqual([]);
  });

  test("a failed Not now says so, and the invite stays", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    await renderInvite(daemon);
    daemon.refuseSetupSave = { status: 500, code: "internal_error", message: "Spork could not save the setup state." };
    await user.click(screen.getByRole("button", { name: "Not now" }));
    expect(await screen.findByText("Spork could not save this choice.")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Set up Spork" })).toBeInTheDocument();
  });

  test("Start setup is primary and Not now is plain", async () => {
    await renderInvite(new FakeDaemon());
    expect(screen.getByRole("button", { name: "Start setup" })).toHaveAttribute("data-variant", "primary");
    expect(screen.getByRole("button", { name: "Not now" })).toHaveAttribute("data-variant", "plain");
  });
});
