import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { testApi, type TestApi } from "../../test/api";
import { FakeDaemon } from "../../test/fakeDaemon";
import { settle } from "../../test/sessionEnv";
import { PrefsProvider } from "../../app/prefs";
import { SessionGate } from "../../app/SessionGate";

const PASSWORD = "an invented test password";
const NETWORK_HOST = "192.0.2.10:7776";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Starts the API with no session and renders the gate around a stand-in workbench. */
async function renderGate(daemon: FakeDaemon, host = "127.0.0.1:7776") {
  current = testApi(daemon);
  current.api.start();
  const { api } = current;
  const { hook } = memoryLocation({ path: "/" });
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={api}>
          <SessionGate host={host}>
            <p>The workbench</p>
          </SessionGate>
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  // The gate asks the daemon whether it takes a password. Let that answer reach the page
  // before a test looks for the field, or for its absence.
  await settle(50);
}

describe("the password form of the sign-in page", () => {
  test("shows no password field when the daemon takes no password", async () => {
    await renderGate(new FakeDaemon());
    expect(await screen.findByText("spork open")).toBeInTheDocument();
    expect(screen.queryByLabelText("Workbench password")).not.toBeInTheDocument();
  });

  test("shows the field and the sign-in button when the daemon takes a password", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderGate(daemon);
    const field = await screen.findByLabelText("Workbench password");
    expect(field).toHaveAttribute("type", "password");
    expect(field).toHaveAttribute("autocomplete", "current-password");
    expect(screen.getByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });

  test("shows no notice about the transport on an address of the network", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderGate(daemon, NETWORK_HOST);
    await screen.findByLabelText("Workbench password");
    expect(screen.queryByText("This connection is not encrypted")).not.toBeInTheDocument();
  });

  test("shows no notice about the transport on this machine", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderGate(daemon, "127.0.0.1:7776");
    await screen.findByLabelText("Workbench password");
    expect(screen.queryByText("This connection is not encrypted")).not.toBeInTheDocument();
  });

  test("signs in with the password and shows the workbench", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderGate(daemon);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Workbench password"), PASSWORD);
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("The workbench")).toBeInTheDocument();
  });

  test("says when the password does not work, and empties the field", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderGate(daemon);
    const user = userEvent.setup();
    const field = await screen.findByLabelText("Workbench password");
    await user.type(field, "a wrong invented password");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("Password refused. Check it and try again.")).toBeInTheDocument();
    expect(field).toHaveValue("");
  });

  test("says how long to wait after too many tries", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    daemon.tooManyTries = true;
    await renderGate(daemon);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Workbench password"), PASSWORD);
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("Too many wrong passwords in the last minute. Try again in 42 seconds.")).toBeInTheDocument();
  });

  test("asks for a password before it sends one", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderGate(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("Type the workbench password.")).toBeInTheDocument();
    await waitFor(() => expect(daemon.passwordTries).toEqual([]));
  });

  test("shows the https state, not 'no response', when the password is answered with https_required", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderGate(daemon);
    const user = userEvent.setup();
    const field = await screen.findByLabelText("Workbench password");
    // The daemon now answers over HTTPS only, as after a change of the address.
    daemon.mode = "plainHttp";
    await user.type(field, PASSWORD);
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Open Spork over HTTPS" })).toBeInTheDocument();
    expect(screen.queryByText("No response from Spork. Try again.")).not.toBeInTheDocument();
    expect(screen.queryByText("Another program answers at this address")).not.toBeInTheDocument();
  });

  test("says that the daemon is busy, not that the password is wrong", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    daemon.passwordBusy = true;
    await renderGate(daemon);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Workbench password"), PASSWORD);
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("Spork is checking another password. Try again in a moment.")).toBeInTheDocument();
    expect(screen.queryByText("Password refused. Check it and try again.")).not.toBeInTheDocument();
  });

  test("reports no response when the request gets no answer", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderGate(daemon);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Workbench password"), PASSWORD);
    daemon.mode = "down";
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("No response from Spork. Try again.")).toBeInTheDocument();
  });

  test("two submits in a row send one request", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    let release: () => void = () => {};
    daemon.passwordGate = new Promise<void>((resolve) => {
      release = resolve;
    });
    await renderGate(daemon);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Workbench password"), PASSWORD);
    const button = screen.getByRole("button", { name: "Sign in" });
    await user.click(button);
    await user.click(button);
    await settle(20);
    expect(daemon.passwordTries).toHaveLength(1);
    release();
    expect(await screen.findByText("The workbench")).toBeInTheDocument();
  });
});

