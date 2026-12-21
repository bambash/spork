import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";

import { ApiProvider } from "../../api/provider";
import type { ControlSettings } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeMeta } from "../../test/fakeDaemon";
import { CertificateCard } from "./CertificateCard";

// Invented values: a fingerprint of repeated hex pairs, and a base64 body that is not a real certificate.
const AUTHORITY = Array(32).fill("BB").join(":");
const LEAF = Array(32).fill("AA").join(":");
const PEM = ["-----BEGIN CERTIFICATE-----", "QUJDREVGR0g=", "-----END CERTIFICATE-----"].join("\n");
const SAVE = "Download the certificate of the authority";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

/** Gives the daemon a certificate with the authority PEM and the given values. */
function withCertificate(daemon: FakeDaemon, overrides: Partial<ControlSettings> = {}, pem = PEM): void {
  const certificate = daemon.control.certificate;
  daemon.control = {
    ...daemon.control,
    ...overrides,
    certificate:
      certificate === null ? null : { ...certificate, authority_fingerprint: AUTHORITY, fingerprint: LEAF, authority_pem: pem },
  };
}

/** Renders the card for a signed-in browser and waits until the control values are there. */
async function renderCard(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <CertificateCard />
      </ApiProvider>
    </PrefsProvider>,
  );
  await waitFor(() => expect(screen.queryByText("Reading the certificate")).not.toBeInTheDocument());
}

describe("Settings: Certificate", () => {
  test("shows the fingerprints of the authority and of the workbench certificate as text", async () => {
    const daemon = new FakeDaemon();
    withCertificate(daemon);
    await renderCard(daemon);
    expect(screen.getByRole("group", { name: "Certificate" })).toBeInTheDocument();
    expect(screen.getByText(AUTHORITY)).toBeInTheDocument();
    expect(screen.getByText(LEAF)).toBeInTheDocument();
    expect(screen.getByText("Certificate authority of Spork, SHA-256 fingerprint")).toBeInTheDocument();
    expect(screen.getByText("Workbench certificate, SHA-256 fingerprint")).toBeInTheDocument();
  });

  test("gives each fingerprint its own copy button with a name", async () => {
    const daemon = new FakeDaemon();
    withCertificate(daemon);
    await renderCard(daemon);
    expect(screen.getByRole("button", { name: "Copy the fingerprint of the certificate authority" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy the fingerprint of the workbench certificate" })).toBeInTheDocument();
  });

  test("announces a copy in the status line, and drops it after a while", async () => {
    const original = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    const daemon = new FakeDaemon();
    withCertificate(daemon);
    await renderCard(daemon);
    vi.useFakeTimers();
    // fireEvent, not user-event: user-event installs a clipboard of its own.
    fireEvent.click(screen.getByRole("button", { name: "Copy the fingerprint of the workbench certificate" }));
    expect(writeText).toHaveBeenCalledWith(LEAF);
    await act(async () => {
      await Promise.resolve();
    });
    expect(screen.getByText("Fingerprint copied.")).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(screen.queryByText("Fingerprint copied.")).not.toBeInTheDocument();
    if (original) {
      Object.defineProperty(navigator, "clipboard", original);
    } else {
      delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });

  test("selects the fingerprint when the page has no clipboard", async () => {
    Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true });
    const daemon = new FakeDaemon();
    withCertificate(daemon);
    await renderCard(daemon);
    fireEvent.click(screen.getByRole("button", { name: "Copy the fingerprint of the certificate authority" }));
    expect(await screen.findByText("The fingerprint is selected. Copy it by hand.")).toBeInTheDocument();
    expect(window.getSelection()?.toString()).toBe(AUTHORITY);
    delete (navigator as { clipboard?: unknown }).clipboard;
  });

  test("shows the validity, the addresses and the steps for another device", async () => {
    const daemon = new FakeDaemon();
    withCertificate(daemon);
    await renderCard(daemon);
    expect(screen.getByText(/^Valid until /)).toBeInTheDocument();
    expect(screen.getByText("Addresses: 192.168.1.20")).toBeInTheDocument();
    const items = within(screen.getByRole("list")).getAllByRole("listitem");
    expect(items.map((item) => item.textContent)).toEqual([
      "Install the certificate of the authority on the device as a trusted root.",
      "Compare the authority fingerprint that the device shows with the authority fingerprint on this card.",
      "Open one of the addresses above on the device.",
    ]);
  });

  test("offers each https address to open on another device, with the address in its label", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...fakeMeta, network_urls: ["https://192.168.1.20:7776/", "https://10.0.0.5:7776/"] };
    withCertificate(daemon);
    await renderCard(daemon);
    expect(await screen.findByText("https://192.168.1.20:7776/")).toBeInTheDocument();
    expect(
      screen.getByRole("figure", { name: "Open https://192.168.1.20:7776/ on another device." }),
    ).toBeInTheDocument();
    expect(screen.getByRole("figure", { name: "Open https://10.0.0.5:7776/ on another device." })).toBeInTheDocument();
  });

  test("downloads the authority certificate as the PEM file spork-ca.crt", async () => {
    const blobs: Blob[] = [];
    const clicked: { download: string; href: string }[] = [];
    URL.createObjectURL = vi.fn((blob: Blob) => {
      blobs.push(blob);
      return "blob:spork-card";
    });
    URL.revokeObjectURL = vi.fn();
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push({ download: this.download, href: this.href });
    });
    const daemon = new FakeDaemon();
    withCertificate(daemon);
    await renderCard(daemon);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: SAVE }));
    expect(clicked).toEqual([{ download: "spork-ca.crt", href: "blob:spork-card" }]);
    expect(blobs).toHaveLength(1);
    expect(await blobs[0]?.text()).toBe(`${PEM}\n`);
  });

  test("offers no download and says so when the authority PEM is not one certificate", async () => {
    const daemon = new FakeDaemon();
    withCertificate(daemon, {}, "-----BEGIN PRIVATE KEY-----\nQUJDREVGR0g=\n-----END PRIVATE KEY-----");
    await renderCard(daemon);
    expect(screen.queryByRole("button", { name: SAVE })).not.toBeInTheDocument();
    expect(screen.getByText("The certificate of the authority is not available to download.")).toBeInTheDocument();
  });

  test("shows the reading while the values load", async () => {
    const daemon = new FakeDaemon();
    withCertificate(daemon);
    current = await signedInApi(daemon);
    render(
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <CertificateCard />
        </ApiProvider>
      </PrefsProvider>,
    );
    expect(screen.getByText("Reading the certificate")).toBeInTheDocument();
    expect(await screen.findByText(AUTHORITY)).toBeInTheDocument();
  });

  test("says in a plain line, with no alert, that there is no certificate on this machine", async () => {
    const daemon = new FakeDaemon();
    daemon.control = { ...daemon.control, certificate: null };
    await renderCard(daemon);
    expect(
      screen.getByText(
        "The workbench uses HTTPS when it is opened to the network. Spork makes the certificate when it starts in that mode.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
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
    expect(screen.getByText("Spork has no certificate to show, so other devices cannot connect.")).toBeInTheDocument();
  });

  test("says that the values could not be read, with the reason of the daemon", async () => {
    const daemon = new FakeDaemon();
    daemon.refuseControlRead = { status: 500, code: "internal_error", message: "The control read broke in a test." };
    current = await signedInApi(daemon);
    render(
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <CertificateCard />
        </ApiProvider>
      </PrefsProvider>,
    );
    expect(await screen.findByText("The certificate could not be read.")).toBeInTheDocument();
    expect(screen.getByText("The control read broke in a test.")).toBeInTheDocument();
    expect(screen.queryByText("Reading the certificate")).not.toBeInTheDocument();
  });

  test("shows the new authority when the daemon has made it again", async () => {
    const daemon = new FakeDaemon();
    withCertificate(daemon);
    await renderCard(daemon);
    expect(screen.getByText(AUTHORITY)).toBeInTheDocument();
    cleanup();
    current?.api.stop();

    const replaced = Array(32).fill("CC").join(":");
    const again = new FakeDaemon();
    withCertificate(again);
    again.control = {
      ...again.control,
      certificate: again.control.certificate && { ...again.control.certificate, authority_fingerprint: replaced },
    };
    await renderCard(again);
    expect(screen.getByText(replaced)).toBeInTheDocument();
    expect(screen.queryByText(AUTHORITY)).not.toBeInTheDocument();
  });
});
