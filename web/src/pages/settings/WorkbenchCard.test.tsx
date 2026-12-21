import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon } from "../../test/fakeDaemon";
import { WorkbenchCard } from "./WorkbenchCard";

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
        <WorkbenchCard />
      </ApiProvider>
    </PrefsProvider>,
  );
  await waitFor(() => expect(screen.queryByText("Reading the workbench address")).not.toBeInTheDocument());
}

describe("Settings: Workbench address", () => {
  test("shows the saved address and where the workbench listens", async () => {
    await renderCard(new FakeDaemon());
    expect(screen.getByRole("radio", { name: "This machine only" })).toBeChecked();
    expect(screen.getByRole("textbox", { name: "Port" })).toHaveValue("7776");
    expect(screen.getByText("Listening now at 127.0.0.1:7776.")).toBeInTheDocument();
    expect(screen.getByText("http://127.0.0.1:7776/")).toBeInTheDocument();
  });

  test("saves every network address for the next start, with the notice that it uses HTTPS", async () => {
    const daemon = new FakeDaemon();
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "Every network address" }));
    expect(screen.getByText("Other devices use HTTPS")).toBeInTheDocument();
    expect(screen.queryByText("The connection is not encrypted")).not.toBeInTheDocument();
    expect(screen.getByText("Set a workbench password first")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(daemon.controlPuts).toEqual([{ host: "0.0.0.0", port: 7776 }]));
    expect(await screen.findByText("Saved. Spork uses it at its next start.")).toBeInTheDocument();
  });

  test("does not warn about the password when one is set", async () => {
    const daemon = new FakeDaemon();
    daemon.password = PASSWORD;
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "Every network address" }));
    expect(screen.queryByText("Set a workbench password first")).not.toBeInTheDocument();
  });

  test("shows a refusal of the port beside the field", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseControl = {
      status: 400,
      code: "ports_equal",
      message: "control.port and gateway.port are both 7775. Give each listener its own port.",
      field: "port",
    };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(
      await screen.findByText("control.port and gateway.port are both 7775. Give each listener its own port."),
    ).toBeInTheDocument();
  });

  test("checks the port before it sends", async () => {
    const daemon = new FakeDaemon();
    await renderCard(daemon);
    const user = userEvent.setup();
    const port = screen.getByRole("textbox", { name: "Port" });
    await user.clear(port);
    await user.type(port, "abc");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Type the port as a whole number, such as 8765.")).toBeInTheDocument();
    expect(daemon.controlPuts).toEqual([]);
  });

  test("reports the fallback to this machine", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, host: "0.0.0.0", lan: true, lan_fallback: true };
    await renderCard(daemon);
    expect(screen.getByText("The workbench listens on this machine only")).toBeInTheDocument();
  });

  test("says that other devices cannot connect when the certificate could not be made", async () => {
    const daemon = new FakeDaemon();
    daemon.control = {
      ...daemon.control,
      host: "0.0.0.0",
      lan: true,
      lan_fallback: true,
      lan_fallback_reason: "certificate",
      certificate: null,
    };
    await renderCard(daemon);
    expect(screen.getByText("The workbench cannot use HTTPS on the network")).toBeInTheDocument();
    expect(
      screen.getByText(
        "Other devices cannot connect until Spork can make its certificate. This machine still reaches the workbench. The log of Spork in the logs folder has the reason.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText("The workbench listens on this machine only")).not.toBeInTheDocument();
  });

  test("keeps the password fallback text when no password was set", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, host: "0.0.0.0", lan: true, lan_fallback: true, lan_fallback_reason: "no_password" };
    await renderCard(daemon);
    expect(screen.getByText("The workbench listens on this machine only")).toBeInTheDocument();
  });

  test("shows the values and no form to a browser of another device", async () => {
    const daemon = new FakeDaemon();
    daemon.localSessions = false;
    await renderCard(daemon);
    expect(screen.getByText("Only on the machine that runs Spork")).toBeInTheDocument();
    expect(screen.getByText("Saved address: this machine only (127.0.0.1), port 7776.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  test("keeps a saved loopback host such as 127.0.0.2 when only the port changes", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, host: "127.0.0.2", bound_addr: "127.0.0.2:7776", workbench_urls: ["http://127.0.0.2:7776/"] };
    await renderCard(daemon);
    expect(screen.getByText("Saved address: this machine only (127.0.0.2), port 7776.")).toBeInTheDocument();
    const user = userEvent.setup();
    const port = screen.getByRole("textbox", { name: "Port" });
    await user.clear(port);
    await user.type(port, "7790");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(daemon.controlPuts).toEqual([{ host: "127.0.0.2", port: 7790 }]));
  });

  test("shows a refusal of another device calmly, with the controls stopped", async () => {
    const daemon = new FakeDaemon();
    await renderCard(daemon);
    // The card loaded as the machine's own. The save is now refused as another device's.
    daemon.refuseLocalSession = true;
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Only on the machine that runs Spork")).toBeInTheDocument();
    expect(screen.queryByText("The address was not saved")).not.toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Port" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });
});
