import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";

import { ApiProvider } from "../../api/provider";
import type { Instance } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeInstance } from "../../test/fakeDaemon";
import { formatClockTime } from "./fleet";
import { UnloadRules } from "./UnloadRules";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

async function renderRules(daemon: FakeDaemon, instance: Instance | null) {
  current = await signedInApi(daemon);
  return render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <UnloadRules instance={instance} />
      </ApiProvider>
    </PrefsProvider>,
  );
}

const ready = fakeInstance({ state: "ready", progress: 1, ready_at: "2026-01-01T00:00:03Z", load_seconds: 3 });

describe("UnloadRules", () => {
  test("saves the idle time, and offers no pin while nothing runs", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderRules(daemon, null);
    const select = await screen.findByLabelText("Unload when idle");
    expect(select).toHaveValue("0");
    await user.selectOptions(select, "15");
    await waitFor(() => expect(daemon.policySaves).toEqual([{ idle_unload_minutes: 15, pinned: [] }]));
    await waitFor(() => expect(screen.getByLabelText("Unload when idle")).toHaveValue("15"));
    expect(screen.queryByRole("switch")).toBeNull();
  });

  test("pins the running model", async () => {
    const daemon = new FakeDaemon();
    const user = userEvent.setup();
    await renderRules(daemon, ready);
    const pin = await screen.findByRole("switch", { name: "Keep Demo Chat 1B loaded" });
    expect(pin).not.toBeChecked();
    await user.click(pin);
    await waitFor(() => expect(daemon.policySaves).toEqual([{ idle_unload_minutes: 0, pinned: ["demo-chat"] }]));
    await waitFor(() => expect(screen.getByRole("switch", { name: "Keep Demo Chat 1B loaded" })).toBeChecked());
    expect(screen.getByText(/Pinned\. Spork keeps this model loaded\./)).toBeInTheDocument();
  });

  test("says when the ready model unloads and when it was last used", async () => {
    const daemon = new FakeDaemon();
    daemon.policy = { idle_unload_minutes: 15, pinned: [] };
    const used = "2026-01-01T00:05:00Z";
    await renderRules(daemon, { ...ready, last_used_at: used });
    // The matcher has a plain space: the text of the page has a no-break space, and the query folds it.
    expect(
      await screen.findByText(`Unloads after 15 minutes idle. Last used at ${formatClockTime(used) ?? ""}.`),
    ).toBeInTheDocument();
  });

  test("says that no request has reached the model yet", async () => {
    await renderRules(new FakeDaemon(), ready);
    expect(await screen.findByText("No request has reached it yet.")).toBeInTheDocument();
  });

  test("shows that a save failed, with the reason of the daemon", async () => {
    const daemon = new FakeDaemon();
    daemon.refusePolicy = {
      status: 400,
      code: "invalid_request",
      message: "The idle time must be a whole number of minutes from 0 to 1440. 0 turns idle unload off.",
      field: "idle_unload_minutes",
    };
    const user = userEvent.setup();
    await renderRules(daemon, null);
    await user.selectOptions(await screen.findByLabelText("Unload when idle"), "30");
    expect(await screen.findByText("The change was not saved.")).toBeInTheDocument();
    expect(screen.getByText(/whole number of minutes/)).toBeInTheDocument();
  });
});
