import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { SESSION_KEY } from "../../api/session";
import type { GatewayKey, GatewaySettings } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { testApi, type TestApi } from "../../test/api";
import { FakeDaemon } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { Settings } from "./Settings";

function answer(status: number, value: unknown): Response {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}

/** The gateway settings routes in front of the fake daemon. Invented values. */
class FakeGateway {
  readonly daemon = new FakeDaemon();
  settings: GatewaySettings = {
    host: "127.0.0.1",
    port: 7777,
    lan: false,
    bound_addr: "127.0.0.1:7777",
    client_urls: ["http://127.0.0.1:7777/v1"],
    on_demand_engines: ["basalt"],
    on_demand_choices: [
      { id: "basalt", name: "Basalt" },
      { id: "llamacpp", name: "llama.cpp" },
      { id: "vllm", name: "vLLM" },
    ],
  };
  readonly puts: unknown[] = [];
  refusal: { status: number; code: string; message: string; field: string } | null = null;
  service: "on" | "off" = "on";
  keys: GatewayKey[] = [];

  readonly fetch = async (input: string, init: RequestInit): Promise<Response> => {
    const url = new URL(input, "http://workbench.invalid");
    if (url.pathname === "/api/v1/gateway/keys") {
      await Promise.resolve();
      return answer(200, { keys: this.keys });
    }
    if (url.pathname !== "/api/v1/settings/gateway") {
      return this.daemon.fetch(input, init);
    }
    await Promise.resolve();
    if (this.service === "off") {
      return answer(503, {
        error: { code: "not_available", message: "This Spork runs without the service that this route needs: gateway_settings.", detail: { feature: "gateway_settings" } },
      });
    }
    if ((init.method ?? "GET") === "GET") {
      return answer(200, this.settings);
    }
    const body = JSON.parse(typeof init.body === "string" ? init.body : "{}") as {
      host: string;
      port: number;
      on_demand_engines?: string[];
    };
    this.puts.push(body);
    if (this.refusal) {
      const { status, code, message, field } = this.refusal;
      return answer(status, { error: { code, message, detail: { field } } });
    }
    const shown = body.host === "0.0.0.0" ? "192.0.2.10" : body.host;
    this.settings = {
      host: body.host,
      port: body.port,
      lan: body.host !== "127.0.0.1",
      bound_addr: `${body.host}:${body.port}`,
      client_urls: [`http://${shown}:${body.port}/v1`],
      on_demand_engines: body.on_demand_engines ?? this.settings.on_demand_engines,
      on_demand_choices: this.settings.on_demand_choices,
    };
    return answer(200, this.settings);
  };
}

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

async function renderSettings(gateway = new FakeGateway()) {
  window.localStorage.setItem(SESSION_KEY, gateway.daemon.newSession());
  const made = testApi(gateway.daemon, { fetch: gateway.fetch });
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
  await openNetwork();
  return gateway;
}

/** Opens Gateway and network settings, as a person does. Some saved values open it by themselves, so it is opened only when closed. */
async function openNetwork(): Promise<void> {
  const button = await screen.findByRole("button", { name: /Gateway and network settings/ });
  if (button.getAttribute("aria-expanded") === "false") {
    await userEvent.setup().click(button);
  }
}

/** The Gateway card of the page. The workbench cards of the same page have the same controls, so these queries stay inside this card. */
function gatewayCard() {
  return within(screen.getByRole("group", { name: "Gateway" }));
}

describe("Settings: Gateway", () => {
  test("shows the saved values and where clients connect", async () => {
    await renderSettings();
    expect(await gatewayCard().findByRole("radio", { name: "This machine only" })).toBeChecked();
    expect(gatewayCard().getByRole("textbox", { name: "Port" })).toHaveValue("7777");
    expect(await screen.findByText("The gateway listens on 127.0.0.1:7777.")).toBeInTheDocument();
    expect(screen.getByText("http://127.0.0.1:7777/v1")).toBeInTheDocument();
    expect(screen.queryByText("Other machines can use the loaded model")).not.toBeInTheDocument();
  });

  test("saves a new port and shows the new address", async () => {
    const gateway = await renderSettings();
    const user = userEvent.setup();
    const port = await gatewayCard().findByRole("textbox", { name: "Port" });
    await user.clear(port);
    await user.type(port, "7790");
    await user.click(gatewayCard().getByRole("button", { name: "Save" }));
    await waitFor(() => expect(gateway.puts).toEqual([{ host: "127.0.0.1", port: 7790, on_demand_engines: ["basalt"] }]));
    expect(await screen.findByText("Saved. The gateway listens on the new address.")).toBeInTheDocument();
    expect(screen.getByText("http://127.0.0.1:7790/v1")).toBeInTheDocument();
  });

  test("warns before every address is saved, and saves 0.0.0.0", async () => {
    const gateway = new FakeGateway();
    gateway.keys = [
      { id: "a1b2c3d4e5f6", name: "ci-runner", scope: "inference", created_at: "2031-03-04T05:06:07Z", last_used_at: null },
    ];
    await renderSettings(gateway);
    const user = userEvent.setup();
    await screen.findByText("ci-runner");
    await user.click(await gatewayCard().findByRole("radio", { name: "Every address" }));
    expect(screen.getByText("Other machines can use the loaded model")).toBeInTheDocument();
    expect(screen.getByText(/Windows may ask/)).toBeInTheDocument();
    await user.click(gatewayCard().getByRole("button", { name: "Save" }));
    await waitFor(() => expect(gateway.puts).toEqual([{ host: "0.0.0.0", port: 7777, on_demand_engines: ["basalt"] }]));
    expect(await screen.findByText("http://192.0.2.10:7777/v1")).toBeInTheDocument();
  });

  test("says to create a key first before every address is saved", async () => {
    await renderSettings();
    const user = userEvent.setup();
    await screen.findByText("No key yet. Programs on this machine can use the gateway without a key.");
    await user.click(await gatewayCard().findByRole("radio", { name: "Every address" }));
    expect(await screen.findByText("Create an API key first")).toBeInTheDocument();
    expect(screen.queryByText("Other machines can use the loaded model")).not.toBeInTheDocument();
  });

  test("says that the gateway uses plain HTTP when it is open to the network", async () => {
    const gateway = new FakeGateway();
    gateway.settings = { ...gateway.settings, host: "0.0.0.0", lan: true };
    await renderSettings(gateway);
    expect(await screen.findByText("The gateway uses plain HTTP")).toBeInTheDocument();
    expect(screen.getByText("On the network, gateway keys, prompts and replies are not encrypted.")).toBeInTheDocument();
  });

  test("says nothing about plain HTTP while the gateway listens on this machine", async () => {
    const gateway = new FakeGateway();
    await renderSettings(gateway);
    expect(await screen.findByText("The gateway listens on 127.0.0.1:7777.")).toBeInTheDocument();
    expect(screen.queryByText("The gateway uses plain HTTP")).not.toBeInTheDocument();
  });

  test("says when the gateway fell back to this machine", async () => {
    const gateway = new FakeGateway();
    gateway.settings = { ...gateway.settings, host: "0.0.0.0", lan: true, lan_fallback: true };
    await renderSettings(gateway);
    expect(await screen.findByText("The gateway listens on this machine only")).toBeInTheDocument();
    expect(screen.getByText(/The saved address is 0\.0\.0\.0,/)).toBeInTheDocument();
  });

  test("shows a port error beside the port", async () => {
    const gateway = await renderSettings();
    gateway.refusal = {
      status: 409,
      code: "port_in_use",
      message: "Another program holds 127.0.0.1:7790. Close that program, or set gateway.port to a free port.",
      field: "port",
    };
    const user = userEvent.setup();
    const port = await gatewayCard().findByRole("textbox", { name: "Port" });
    await user.clear(port);
    await user.type(port, "7790");
    await user.click(gatewayCard().getByRole("button", { name: "Save" }));
    await waitFor(() => expect(port).toHaveAttribute("aria-invalid", "true"));
    expect(port).toHaveAccessibleDescription(/Another program holds/);
    expect(screen.queryByText("The gateway settings were not saved.")).not.toBeInTheDocument();
  });

  test("shows a host error beside the typed address", async () => {
    const gateway = await renderSettings();
    gateway.refusal = {
      status: 400,
      code: "invalid_host",
      message: 'gateway.host is "gateway.example", which is not an IP address. Use 127.0.0.1 to serve this machine only.',
      field: "host",
    };
    const user = userEvent.setup();
    await user.click(await gatewayCard().findByRole("radio", { name: "One address" }));
    const host = gatewayCard().getByRole("textbox", { name: "IP address" });
    await user.type(host, "gateway.example");
    await user.click(gatewayCard().getByRole("button", { name: "Save" }));
    await waitFor(() => expect(host).toHaveAttribute("aria-invalid", "true"));
    expect(host).toHaveAccessibleDescription(/not an IP address/);
  });

  test("refuses a port that is not a number without a request", async () => {
    const gateway = await renderSettings();
    const user = userEvent.setup();
    const port = await gatewayCard().findByRole("textbox", { name: "Port" });
    await user.clear(port);
    await user.type(port, "seventy");
    await user.click(gatewayCard().getByRole("button", { name: "Save" }));
    expect(await screen.findByText("The port must be a whole number from 1 to 65535.")).toBeInTheDocument();
    expect(gateway.puts).toEqual([]);
  });

  test("ticks the engines whose models load on demand", async () => {
    await renderSettings();
    const group = within(await gatewayCard().findByRole("group", { name: "Load on demand" }));
    expect(group.getByRole("checkbox", { name: "Basalt" })).toBeChecked();
    expect(group.getByRole("checkbox", { name: "llama.cpp" })).not.toBeChecked();
    expect(group.getByRole("checkbox", { name: "vLLM" })).not.toBeChecked();
    expect(group.getByText(/Spork does this only for the engines that are ticked\./)).toBeInTheDocument();
  });

  test("saves the ticked engines with Save", async () => {
    const gateway = await renderSettings();
    const user = userEvent.setup();
    const group = within(await gatewayCard().findByRole("group", { name: "Load on demand" }));
    await user.click(group.getByRole("checkbox", { name: "Basalt" }));
    await user.click(group.getByRole("checkbox", { name: "llama.cpp" }));
    await user.click(gatewayCard().getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(gateway.puts).toEqual([{ host: "127.0.0.1", port: 7777, on_demand_engines: ["llamacpp"] }]),
    );
    expect(
      await screen.findByText("Saved. The gateway loads on demand only the models of the ticked engines."),
    ).toBeInTheDocument();
    expect(gateway.settings.on_demand_engines).toEqual(["llamacpp"]);
  });

  test("shows an error of the list of engines at the group", async () => {
    const gateway = await renderSettings();
    gateway.refusal = {
      status: 400,
      code: "invalid_choice",
      message: 'Entry 2 of gateway.on_demand_engines is "basalt-next". Use one of: basalt, llamacpp, vllm.',
      field: "on_demand_engines",
    };
    const user = userEvent.setup();
    const group = await gatewayCard().findByRole("group", { name: "Load on demand" });
    await user.click(within(group).getByRole("checkbox", { name: "vLLM" }));
    await user.click(gatewayCard().getByRole("button", { name: "Save" }));
    expect(await within(group).findByText(/Entry 2 of gateway\.on_demand_engines/)).toBeInTheDocument();
    expect(screen.queryByText("The gateway settings were not saved.")).not.toBeInTheDocument();
  });

  test("shows no engines when this Spork offers none", async () => {
    const gateway = new FakeGateway();
    gateway.settings = { ...gateway.settings, on_demand_choices: [] };
    await renderSettings(gateway);
    expect(await gatewayCard().findByRole("textbox", { name: "Port" })).toBeInTheDocument();
    expect(gatewayCard().queryByRole("group", { name: "Load on demand" })).not.toBeInTheDocument();
  });

  test("says when this Spork has no gateway settings", async () => {
    const gateway = new FakeGateway();
    gateway.service = "off";
    await renderSettings(gateway);
    expect(await screen.findByText("Gateway settings are not available")).toBeInTheDocument();
  });
});
