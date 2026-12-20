import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { fetchCalls } from "../../test/fetchLog";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeMeta } from "../../test/fakeDaemon";
import { UpdatesCard } from "./UpdatesCard";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the card for a signed-in browser and waits until the setting is read. */
async function renderCard(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <UpdatesCard />
      </ApiProvider>
    </PrefsProvider>,
  );
  // The card shows once the meta says the check exists; then the setting is read.
  await screen.findByRole("group", { name: "Updates" });
  await waitFor(() => expect(screen.queryByText("Reading the update setting")).not.toBeInTheDocument());
}

function withUpdates(): FakeDaemon {
  const daemon = new FakeDaemon();
  daemon.meta = {
    ...fakeMeta,
    features: [...fakeMeta.features, "update_check"],
  };
  return daemon;
}

describe("Settings: Updates", () => {
  test("shows the switch on and no check yet", async () => {
    await renderCard(withUpdates());
    expect(
      screen.getByRole("switch", {
        name: "Check for engine updates once a day",
      }),
    ).toBeChecked();
    expect(screen.getByText("No check since Spork started.")).toBeInTheDocument();
  });

  test("turns the check off", async () => {
    const daemon = withUpdates();
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(
      screen.getByRole("switch", {
        name: "Check for engine updates once a day",
      }),
    );
    await waitFor(() => expect(daemon.updatePuts).toEqual([{ check: false }]));
    await waitFor(() =>
      expect(
        screen.getByRole("switch", {
          name: "Check for engine updates once a day",
        }),
      ).not.toBeChecked(),
    );
  });

  test("shows the last check and a failure", async () => {
    const daemon = withUpdates();
    daemon.updateSettings = {
      check: true,
      checked_at: new Date(Date.now() - 5 * 60_000).toISOString(),
      check_failed: true,
    };
    await renderCard(daemon);
    expect(
      screen.getByText(/^Last check: 5\s.*ago\. Spork could not read a release list and tries again in a day\.$/),
    ).toBeInTheDocument();
  });

  test("a daemon without the check shows no card and asks nothing", async () => {
    const daemon = new FakeDaemon();
    current = await signedInApi(daemon);
    render(
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <UpdatesCard />
        </ApiProvider>
      </PrefsProvider>,
    );
    expect(screen.queryByRole("group", { name: "Updates" })).not.toBeInTheDocument();
    expect(fetchCalls().some((call) => call.url.includes("/settings/updates"))).toBe(false);
  });
});
