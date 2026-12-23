import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";

import { queryKeys } from "../../api/queries";
import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeGatewaySettings } from "../../test/fakeDaemon";
import { WorkbenchCard } from "./WorkbenchCard";

const PASSWORD = "an invented test password";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the card for a signed-in browser and waits until the saved values are there. */
async function renderCard(daemon: FakeDaemon, hostname?: string) {
  current = await signedInApi(daemon);
  // The page address is given only when a test sets it: the card then reads the page it is open through.
  const card = hostname === undefined ? <WorkbenchCard /> : <WorkbenchCard hostname={hostname} />;
  render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        {card}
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

const ADDRESSES = "Other addresses of this machine (optional)";

describe("Settings: further addresses", () => {
  test("hides the field of further addresses by default", async () => {
    await renderCard(new FakeDaemon());
    expect(screen.queryByRole("textbox", { name: ADDRESSES })).not.toBeInTheDocument();
  });

  test("shows the field with every network address selected", async () => {
    await renderCard(new FakeDaemon());
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "Every network address" }));
    const field = screen.getByRole("textbox", { name: ADDRESSES });
    expect(field).toHaveValue("");
    expect(
      screen.getByText("For a forwarded port, such as a port that a router forwards to this machine. Separate addresses with a comma."),
    ).toBeInTheDocument();
  });

  test("shows the field when the saved list is not empty, and the saved entries in it", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, addresses: ["192.168.1.20", "10.0.0.5"] };
    await renderCard(daemon);
    expect(screen.getByRole("textbox", { name: ADDRESSES })).toHaveValue("192.168.1.20, 10.0.0.5");
  });

  test("saves the list as the person typed it, split at commas and white space", async () => {
    const daemon = new FakeDaemon();
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "Every network address" }));
    await user.type(screen.getByRole("textbox", { name: ADDRESSES }), " 192.168.1.20, 10.0.0.5  172.16.0.9 ");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(daemon.controlPuts).toEqual([
        { host: "0.0.0.0", port: 7776, addresses: ["192.168.1.20", "10.0.0.5", "172.16.0.9"] },
      ]),
    );
    expect(await screen.findByText("Saved. Spork uses it at its next start.")).toBeInTheDocument();
  });

  test("sends no list when the field is left alone, so a save cannot clear the saved list", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, addresses: ["192.168.1.20"] };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(daemon.controlPuts).toEqual([{ host: "127.0.0.1", port: 7776 }]));
    expect(daemon.controlPuts[0]).not.toHaveProperty("addresses");
  });

  test("sends an empty list when the person clears the field", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, addresses: ["192.168.1.20"] };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.clear(screen.getByRole("textbox", { name: ADDRESSES }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(daemon.controlPuts).toEqual([{ host: "127.0.0.1", port: 7776, addresses: [] }]));
  });

  test("shows the daemon's message at the field, and keeps the typed text and the other values", async () => {
    const daemon = new FakeDaemon();
    const message = "Entry 1 of network.addresses is \"192.0.2.10\". Use a private IPv4 address without a port.";
    // The field has its label in the place of the setting name, and the page shows no setting name.
    const shown = 'Entry 1 of "Other addresses of this machine" is "192.0.2.10". Use a private IPv4 address without a port.';
    daemon.refuseControl = { status: 400, code: "invalid_address", message, field: "addresses" };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "Every network address" }));
    const field = screen.getByRole("textbox", { name: ADDRESSES });
    await user.type(field, "192.0.2.10");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText(shown)).toBeInTheDocument();
    // The error is linked to the input for a screen reader.
    expect(field).toHaveAttribute("aria-invalid", "true");
    const described = (field.getAttribute("aria-describedby") ?? "")
      .split(" ")
      .map((id) => document.getElementById(id)?.textContent ?? "")
      .join(" ");
    expect(described).toContain(shown);
    // Nothing else moves: the text, the port and the mode stay, and no page-wide notice appears.
    expect(field).toHaveValue("192.0.2.10");
    expect(screen.getByRole("textbox", { name: "Port" })).toHaveValue("7776");
    expect(screen.getByRole("radio", { name: "Every network address" })).toBeChecked();
    expect(screen.queryByText("The address was not saved")).not.toBeInTheDocument();
    expect(screen.queryByText(/network\.addresses/)).not.toBeInTheDocument();
  });

  test("shows a refusal of the further addresses when the field is hidden", async () => {
    const daemon = new FakeDaemon();
    const message = "Entry 1 of network.addresses is \"192.0.2.10\". Use a private IPv4 address without a port.";
    // The field has its label in the place of the setting name, and the page shows no setting name.
    const shown = 'Entry 1 of "Other addresses of this machine" is "192.0.2.10". Use a private IPv4 address without a port.';
    daemon.refuseControl = { status: 400, code: "invalid_address", message, field: "addresses" };
    await renderCard(daemon);
    expect(screen.queryByRole("textbox", { name: ADDRESSES })).not.toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(shown)).toBeInTheDocument();
    expect(screen.getByText("The address was not saved")).toBeInTheDocument();
    expect(screen.queryByText(/network\.addresses/)).not.toBeInTheDocument();
  });

  test("does not send an untouched list that changed behind the page, with another field's save", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, addresses: ["192.168.1.20"] };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "Every network address" }));
    // The list changes on the daemon, and the page reads the settings again without a remount.
    daemon.control = { ...daemon.control, addresses: ["10.0.0.5"] };
    await current!.api.queries.invalidateQueries({ queryKey: queryKeys.controlSettings });
    await waitFor(() => expect(screen.getByRole("textbox", { name: ADDRESSES })).toHaveValue("10.0.0.5"));
    const port = screen.getByRole("textbox", { name: "Port" });
    await user.clear(port);
    await user.type(port, "7790");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(daemon.controlPuts).toHaveLength(1));
    expect(daemon.controlPuts[0]).toEqual({ host: "0.0.0.0", port: 7790 });
    expect(daemon.controlPuts[0]).not.toHaveProperty("addresses");
  });

  test("does not send a list that the daemon emptied behind the page, with another field's save", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, addresses: ["192.168.1.20"] };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "Every network address" }));
    // The list is emptied on the daemon, and the page reads the settings again.
    daemon.control = { ...daemon.control, addresses: [] };
    await current!.api.queries.invalidateQueries({ queryKey: queryKeys.controlSettings });
    await waitFor(() => expect(screen.getByRole("textbox", { name: ADDRESSES })).toHaveValue(""));
    const port = screen.getByRole("textbox", { name: "Port" });
    await user.clear(port);
    await user.type(port, "7790");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(daemon.controlPuts).toHaveLength(1));
    expect(daemon.controlPuts[0]).not.toHaveProperty("addresses");
  });

  test("sends what the person typed when the list changed behind the page after the edit", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, addresses: ["192.168.1.20"] };
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "Every network address" }));
    const field = screen.getByRole("textbox", { name: ADDRESSES });
    await user.clear(field);
    await user.type(field, "172.16.0.9");
    daemon.control = { ...daemon.control, addresses: ["10.0.0.5"] };
    await current!.api.queries.invalidateQueries({ queryKey: queryKeys.controlSettings });
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(daemon.controlPuts).toHaveLength(1));
    expect(daemon.controlPuts[0]).toEqual({ host: "0.0.0.0", port: 7776, addresses: ["172.16.0.9"] });
  });
});

describe("Settings: further addresses for a gateway on the network", () => {
  test("shows the field when only the gateway listens on the network", async () => {
    const daemon = new FakeDaemon();
    daemon.gatewaySettings = fakeGatewaySettings({ host: "0.0.0.0" });
    await renderCard(daemon);
    const user = userEvent.setup();
    const field = await screen.findByRole("textbox", { name: ADDRESSES });
    // The workbench keeps its mode: the field is for the forwarded port of the gateway.
    expect(screen.getByRole("radio", { name: "This machine only" })).toBeChecked();
    await user.type(field, "192.168.1.20");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(daemon.controlPuts).toEqual([{ host: "127.0.0.1", port: 7776, addresses: ["192.168.1.20"] }]),
    );
  });
});

describe("Settings: the address of the page in the further addresses", () => {
  test("warns when the address of the page leaves the list", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, addresses: ["192.168.1.20"] };
    await renderCard(daemon, "192.168.1.20");
    const user = userEvent.setup();
    const field = screen.getByRole("textbox", { name: ADDRESSES });
    const title = "This page is open through 192.168.1.20";
    expect(screen.queryByText(title)).not.toBeInTheDocument();
    await user.clear(field);
    expect(screen.getByText(title)).toBeInTheDocument();
    // Save stays on: the person may still choose to leave the address out.
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    await user.type(field, "192.168.1.20");
    expect(screen.queryByText(title)).not.toBeInTheDocument();
  });
});
