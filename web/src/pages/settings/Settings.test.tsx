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

/** How the gateway route answers: the values, a refused read, and a refused save. */
interface GatewayRoute {
  readonly gateway?: GatewaySettings;
  readonly failRead?: boolean;
  readonly failSave?: boolean;
}

/** An answer of the workbench as JSON. */
function answer(status: number, value: unknown): Response {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}

/** Renders the Settings page signed in to a fake daemon. The gateway route keeps the values it saves. */
async function renderSettings(daemon: FakeDaemon, route: GatewayRoute = {}): Promise<GatewayRoute> {
  window.localStorage.setItem(SESSION_KEY, daemon.newSession());
  let gateway = route.gateway ?? localGateway;
  const fetch = async (input: string, init: RequestInit): Promise<Response> => {
    const url = new URL(input, "http://workbench.invalid");
    if (url.pathname === "/api/v1/settings/gateway") {
      await Promise.resolve();
      if ((init.method ?? "GET") === "GET") {
        return route.failRead
          ? answer(500, { error: { code: "internal", message: "The read failed." } })
          : answer(200, gateway);
      }
      if (route.failSave) {
        return answer(500, { error: { code: "internal", message: "The save failed." } });
      }
      const body = JSON.parse(typeof init.body === "string" ? init.body : "{}") as { host: string; port: number };
      gateway = { ...gateway, host: body.host, port: body.port, lan: body.host !== "127.0.0.1", bound_addr: `${body.host}:${body.port}`, lan_fallback: false };
      return answer(200, gateway);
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
  return route;
}

/** The button that opens the network settings. */
function networkButton(): Promise<HTMLElement> {
  return screen.findByRole("button", { name: /Gateway and network settings/ });
}

describe("the Settings page", () => {
  test("links to Run setup in one line", async () => {
    await renderSettings(new FakeDaemon());
    expect(await screen.findByRole("link", { name: "Run setup" })).toHaveAttribute("href", "/setup");
    expect(screen.getByText(/To go through the first-run steps again, use the Setup page\./)).toBeInTheDocument();
  });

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
    await renderSettings(daemon, { gateway: { ...localGateway, host: "0.0.0.0", lan: true, bound_addr: "0.0.0.0:7777" } });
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

  test("a saved address on the network with a fallback to this machine: no line, the section open, the notice shown", async () => {
    const daemon = new FakeDaemon();
    await renderSettings(daemon, {
      gateway: { ...localGateway, host: "0.0.0.0", lan: true, lan_fallback: true, bound_addr: "127.0.0.1:7777" },
    });
    await waitFor(async () => expect(await networkButton()).toHaveAttribute("aria-expanded", "true"));
    expect(screen.queryByText("Other devices can reach this Spork. The gateway or the workbench listens on the network.")).not.toBeInTheDocument();
    expect(await screen.findByText("The gateway listens on this machine only")).toBeInTheDocument();
  });

  test("a failed read opens the section, and its button names the one problem", async () => {
    const daemon = new FakeDaemon();
    await renderSettings(daemon, { failRead: true });
    const button = await networkButton();
    await waitFor(() => expect(button).toHaveAttribute("aria-expanded", "true"));
    expect(button).toHaveAccessibleName(expect.stringMatching(/Gateway and network settings.*1 to fix/));
  });

  test("a save that succeeds from a section opened by itself keeps it open, and shows the result", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    await renderSettings(daemon, {
      gateway: { ...localGateway, host: "0.0.0.0", lan: true, bound_addr: "0.0.0.0:7777" },
    });
    const button = await networkButton();
    await waitFor(() => expect(button).toHaveAttribute("aria-expanded", "true"));
    const gateway = await screen.findByRole("group", { name: "Gateway" });
    await user.click(within(gateway).getByRole("radio", { name: "This machine only" }));
    await user.click(within(gateway).getByRole("button", { name: "Save" }));
    expect(await within(gateway).findByText("Saved. The gateway listens on the new address.")).toBeInTheDocument();
    expect(button).toHaveAttribute("aria-expanded", "true");
  });

  test("a failed save keeps the section open and shows the failure", async () => {
    const user = userEvent.setup();
    await renderSettings(new FakeDaemon(), { failSave: true });
    const button = await networkButton();
    await user.click(button);
    const gateway = await screen.findByRole("group", { name: "Gateway" });
    await user.click(within(gateway).getByRole("button", { name: "Save" }));
    expect(await within(gateway).findByText("The gateway settings were not saved.")).toBeInTheDocument();
    expect(button).toHaveAttribute("aria-expanded", "true");
  });
});
