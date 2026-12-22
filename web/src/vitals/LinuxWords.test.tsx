import { render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, test } from "vitest";

import { ApiProvider } from "../api/provider";
import { PrefsProvider } from "../app/prefs";
import { useT } from "../strings";
import { signedInApi, type TestApi } from "../test/api";
import { FakeDaemon, fakeVitals } from "../test/fakeDaemon";
import { settle } from "../test/sessionEnv";
import { LinuxWords } from "./LinuxWords";
import { useVitalsHistory } from "./vitalsData";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Shows the RAM word of the strings, and the number of samples in the history. */
function Reader() {
  const t = useT();
  const { samples } = useVitalsHistory();
  return (
    <>
      <p>{t("machine.ram")}</p>
      <p>{`samples ${samples.length}`}</p>
    </>
  );
}

const linux = { ...fakeVitals().memory, system: "linux" };

async function renderWith(daemon: FakeDaemon) {
  current = await signedInApi(daemon);
  return render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <LinuxWords>
          <Reader />
        </LinuxWords>
      </ApiProvider>
    </PrefsProvider>,
  );
}

describe("LinuxWords", () => {
  test("gives the Windows word on a Windows daemon", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    await renderWith(daemon);
    await waitFor(() => expect(screen.getByText("samples 1")).toBeInTheDocument());
    expect(screen.getByText("Windows RAM")).toBeInTheDocument();
  });

  test("gives the Linux word on a Linux daemon", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: linux })];
    await renderWith(daemon);
    expect(await screen.findByText("RAM")).toBeInTheDocument();
    expect(screen.queryByText("Windows RAM")).not.toBeInTheDocument();
  });

  test("keeps the Linux word when a sample without a system arrives", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: linux })];
    await renderWith(daemon);
    expect(await screen.findByText("RAM")).toBeInTheDocument();

    daemon.addVitals(fakeVitals({ at: "2026-01-01T00:10:02Z", memory: fakeVitals().memory }));
    await waitFor(() => expect(screen.getByText("samples 2")).toBeInTheDocument());
    expect(screen.getByText("RAM")).toBeInTheDocument();
    expect(screen.queryByText("Windows RAM")).not.toBeInTheDocument();
    expect(daemon.historyReads).toBe(1);
  });

  test("sends no request of its own", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: linux })];
    current = await signedInApi(daemon);
    render(
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <LinuxWords>
            <p>page</p>
          </LinuxWords>
        </ApiProvider>
      </PrefsProvider>,
    );
    await settle();
    expect(daemon.historyReads).toBe(0);
  });
});
