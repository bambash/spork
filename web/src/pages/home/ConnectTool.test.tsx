import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeGatewaySettings } from "../../test/fakeDaemon";
import { fetchCalls } from "../../test/fetchLog";
import { settle } from "../../test/sessionEnv";
import { ConnectTool } from "./ConnectTool";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  Reflect.deleteProperty(navigator, "clipboard");
});

/** Renders the part signed in to a fake daemon, on a page at the given host. */
async function renderTool(daemon: FakeDaemon, host?: string) {
  current = await signedInApi(daemon);
  const location = memoryLocation({ path: "/", record: true });
  const view = render(
    <Router hook={location.hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <ConnectTool {...(host === undefined ? {} : { host })} />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return { ...view, location };
}

describe("ConnectTool", () => {
  test("shows the address, and copies it", async () => {
    const user = userEvent.setup();
    const writeText = vi.fn<(text: string) => Promise<void>>(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    await renderTool(new FakeDaemon());
    expect(await screen.findByText("http://127.0.0.1:7777/v1")).toBeInTheDocument();
    expect(screen.getByText("Any tool that speaks the OpenAI API can use this address.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Copy" }));
    expect(writeText.mock.calls).toEqual([["http://127.0.0.1:7777/v1"]]);
  });

  test("says that the address works on this machine only, from another device", async () => {
    await renderTool(new FakeDaemon(), "192.0.2.20");
    expect(await screen.findByText("This address works only on the machine that runs Spork.")).toBeInTheDocument();
  });

  test("says when the gateway does not listen, with a link to Settings", async () => {
    const daemon = new FakeDaemon();
    daemon.gatewaySettings = fakeGatewaySettings({ client_urls: [], bound_addr: "" });
    const { location } = await renderTool(daemon);
    expect(
      await screen.findByText("The gateway listens on no address now. Save an address to bind it again."),
    ).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("link", { name: "Open Settings" }));
    expect(location.history.at(-1)).toBe("/settings");
  });

  test("keeps the link to Integrations when the settings cannot be read", async () => {
    const daemon = new FakeDaemon();
    daemon.gatewaySettingsService = "off";
    await renderTool(daemon);
    await act(() => settle());
    expect(await screen.findByRole("link", { name: "Open Integrations" })).toHaveAttribute("href", "/integrations");
    expect(screen.queryByRole("button", { name: "Copy" })).not.toBeInTheDocument();
  });

  test("reads no key", async () => {
    await renderTool(new FakeDaemon());
    await screen.findByText("http://127.0.0.1:7777/v1");
    expect(screen.getByText("A tool needs a key when one exists. Keys are in Settings.")).toBeInTheDocument();
    expect(fetchCalls().some((call) => call.url.includes("/gateway/keys") || call.url.includes("/keys"))).toBe(false);
  });

  test("keeps the address in one command line of its own", async () => {
    await renderTool(new FakeDaemon());
    const address = await screen.findByText("http://127.0.0.1:7777/v1");
    const figure = address.closest("figure") as HTMLElement;
    expect(figure.className).toMatch(/address/);
    expect(figure.querySelector("code")).toBe(address);
  });

});
