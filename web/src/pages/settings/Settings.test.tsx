import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { SESSION_KEY } from "../../api/session";
import type { GatewaySettings } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { testApi, type TestApi } from "../../test/api";
import { FakeDaemon } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { Settings } from "./Settings";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Gateway settings with invented values, on this machine. */
const localGateway: GatewaySettings = {
  host: "127.0.0.1",
  port: 7777,
  lan: false,
  bound_addr: "127.0.0.1:7777",
  client_urls: ["http://127.0.0.1:7777/v1"],
  on_demand_engines: [],
  on_demand_choices: [],
};

/** Renders the Settings page signed in to a fake daemon, with the gateway settings served as given. */
async function renderSettings(daemon: FakeDaemon, gateway: GatewaySettings = localGateway): Promise<void> {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  const fetch = async (input: string, init: RequestInit): Promise<Response> => {
    const url = new URL(input, "http://workbench.invalid");
    if (url.pathname === "/api/v1/settings/gateway") {
      await Promise.resolve();
      return new Response(JSON.stringify(gateway), { status: 200, headers: { "Content-Type": "application/json" } });
    }
    return daemon.fetch(input, init);
  };
  const made = testApi(daemon, { fetch });
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  current = made;
  const { hook } = memoryLocation({ path: "/settings" });
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={made.api}>
          <Settings />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/** The button that opens the network settings. */
function networkButton(): Promise<HTMLElement> {
  return screen.findByRole("button", { name: /Gateway and network settings/ });
}

describe("the Settings page", () => {
  test("shows the client address, the keys and the updates, with the network settings closed", async () => {
    await renderSettings(new FakeDaemon());
    const connect = await screen.findByRole("region", { name: "Connect a client" });
    expect(await within(connect).findByText("http://127.0.0.1:7777/v1")).toBeInTheDocument();
    expect(within(connect).getByRole("group", { name: "API keys" })).toBeInTheDocument();
    expect(await networkButton()).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("group", { name: "Workbench address" })).not.toBeInTheDocument();
    expect(screen.queryByRole("group", { name: "Certificate" })).not.toBeInTheDocument();
  });

  test("Gateway and network settings opens to the gateway, workbench, password and certificate", async () => {
    const user = userEvent.setup();
    await renderSettings(new FakeDaemon());
    await user.click(await networkButton());
    expect(await screen.findByRole("group", { name: "Gateway" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Workbench address" })).toBeInTheDocument();
    expect(await screen.findByRole("group", { name: "Workbench password" })).toBeInTheDocument();
    expect(await screen.findByRole("group", { name: "Certificate" })).toBeInTheDocument();
  });

  test("opens by itself, and says so at the top, when Spork listens beyond this machine", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, host: "0.0.0.0", lan: true, bound_addr: "0.0.0.0:7776" };
    await renderSettings(daemon, { ...localGateway, host: "0.0.0.0", lan: true, bound_addr: "0.0.0.0:7777" });
    await waitFor(async () => expect(await networkButton()).toHaveAttribute("aria-expanded", "true"));
    expect(screen.getByText("Other devices can reach this Spork. The gateway or the workbench listens on the network.")).toBeInTheDocument();
  });

  test("a fallback notice opens it and counts the problem on its button, which the person can close", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, lan_fallback: true };
    await renderSettings(daemon);
    const button = await networkButton();
    await waitFor(() => expect(button).toHaveAttribute("aria-expanded", "true"));
    expect(button).toHaveTextContent("1 to fix");
    await user.click(button);
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(button).toHaveTextContent("1 to fix");
  });
});
