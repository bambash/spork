import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon } from "../../test/fakeDaemon";
import { settle } from "../../test/sessionEnv";
import { PasswordCard } from "./PasswordCard";

const PASSWORD = "an invented test password";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the card for a signed-in browser and waits until the saved values are there. */
async function renderCard(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <PasswordCard />
      </ApiProvider>
    </PrefsProvider>,
  );
  await waitFor(() => expect(screen.queryByText("Reading the workbench address")).not.toBeInTheDocument());
}

describe("Settings: Workbench password", () => {
  test("sets the password, and says that every device from the network is signed out", async () => {
    const daemon = new FakeDaemon();
    await renderCard(daemon);
    expect(screen.getByText("No workbench password is set. Sign-in from other devices is off.")).toBeInTheDocument();
    const user = userEvent.setup();
    const first = screen.getByLabelText("New password");
    const second = screen.getByLabelText("Type it again");
    await user.type(first, PASSWORD);
    await user.type(second, PASSWORD);
    await user.click(screen.getByRole("button", { name: "Set password" }));

    await waitFor(() => expect(daemon.password).toBe(PASSWORD));
    expect(
      await screen.findByText("The password is set. Every device that signed in from the network is signed out."),
    ).toBeInTheDocument();
    expect(first).toHaveValue("");
    expect(second).toHaveValue("");
    expect(await screen.findByText("A workbench password is set.")).toBeInTheDocument();
  });

  test("checks the rules before it sends", async () => {
    const daemon = new FakeDaemon();
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("New password"), "a".repeat(11));
    await user.type(screen.getByLabelText("Type it again"), "a".repeat(11));
    await user.click(screen.getByRole("button", { name: "Set password" }));
    expect(await screen.findByText("The password needs at least 12 characters.")).toBeInTheDocument();

    await user.clear(screen.getByLabelText("New password"));
    await user.clear(screen.getByLabelText("Type it again"));
    await user.type(screen.getByLabelText("New password"), "a".repeat(12));
    await user.type(screen.getByLabelText("Type it again"), "b".repeat(12));
    await user.click(screen.getByRole("button", { name: "Set password" }));
    expect(await screen.findByText("The two passwords differ.")).toBeInTheDocument();
    expect(daemon.password).toBeNull();
  });

  test("clears the password", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Clear password" }));
    await waitFor(() => expect(daemon.password).toBeNull());
    expect(await screen.findByText("The password is cleared. Sign-in from other devices is off.")).toBeInTheDocument();
  });

  test("says plainly that only the machine can change it", async () => {
    const daemon = new FakeDaemon();
    daemon.localSessions = false;
    await renderCard(daemon);
    expect(screen.getByText("No workbench password is set. Sign-in from other devices is off.")).toBeInTheDocument();
    expect(
      screen.getByText(
        "This browser signed in from another device. Only a workbench that signed in on the machine that runs Spork can set or clear the password.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("New password")).not.toBeInTheDocument();
  });

  test("shows a refusal of another device calmly, with the controls stopped", async () => {
    const daemon = new FakeDaemon();
    await renderCard(daemon);
    // The card loaded as the machine's own. The save is now refused as another device's.
    daemon.refuseLocalSession = true;
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("New password"), PASSWORD);
    await user.type(screen.getByLabelText("Type it again"), PASSWORD);
    await user.click(screen.getByRole("button", { name: "Set password" }));
    expect(await screen.findByText("Only on the machine that runs Spork")).toBeInTheDocument();
    expect(
      screen.getByText(
        "This browser signed in from another device. Only a workbench that signed in on the machine that runs Spork can set or clear the password.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText("The password was not changed")).not.toBeInTheDocument();
    expect(screen.getByLabelText("New password")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Set password" })).toBeDisabled();
    expect(daemon.password).toBeNull();
  });

  test("keeps no mutation with the password in the cache after it is set", async () => {
    const daemon = new FakeDaemon();
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.type(screen.getByLabelText("New password"), PASSWORD);
    await user.type(screen.getByLabelText("Type it again"), PASSWORD);
    await user.click(screen.getByRole("button", { name: "Set password" }));
    await waitFor(() => expect(daemon.password).toBe(PASSWORD));
    await settle(50);
    const holds = current?.api.queries
      .getMutationCache()
      .getAll()
      .some((mutation) => JSON.stringify(mutation.state.variables ?? null).includes(PASSWORD));
    expect(holds).toBe(false);
  });
});
