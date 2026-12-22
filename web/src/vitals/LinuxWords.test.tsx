import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";

import { ApiProvider, useSignOut } from "../api/provider";
import { SESSION_KEY } from "../api/session";
import { PrefsProvider } from "../app/prefs";
import { useT } from "../strings";
import { signedInApi, testApi, type TestApi } from "../test/api";
import { FakeDaemon, fakeVitals } from "../test/fakeDaemon";
import { settleUntil } from "../test/sessionEnv";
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

/** Shows the RAM word only: a page that reads no history of its own. */
function Words() {
  const t = useT();
  return <p>{t("machine.ram")}</p>;
}

function SignOut() {
  const signOut = useSignOut();
  return <button onClick={() => void signOut()}>Sign out</button>;
}

const linux = { ...fakeVitals().memory, system: "linux" };

/** Renders the children inside the providers, with an API that is signed in. */
async function renderSignedIn(daemon: FakeDaemon, children: React.ReactNode) {
  current = await signedInApi(daemon);
  return render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <LinuxWords>{children}</LinuxWords>
      </ApiProvider>
    </PrefsProvider>,
  );
}

/** A fetch of the test that answers the history route with an error. Invented message. */
function failHistory(next: (input: string, init: RequestInit) => Promise<Response>) {
  return async (input: string, init: RequestInit): Promise<Response> => {
    if (new URL(input, "http://workbench.invalid").pathname === "/api/v1/vitals/history") {
      return new Response(JSON.stringify({ code: "internal", message: "made up" }), {
        status: 500,
        headers: { "content-type": "application/json" },
      });
    }
    return next(input, init);
  };
}

describe("LinuxWords", () => {
  test("gives the Windows word on a Windows daemon", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals()];
    await renderSignedIn(daemon, <Reader />);
    await waitFor(() => expect(screen.getByText("samples 1")).toBeInTheDocument());
    expect(screen.getByText("Windows RAM")).toBeInTheDocument();
  });

  test("gives the Linux word on a Linux daemon", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: linux })];
    await renderSignedIn(daemon, <Reader />);
    expect(await screen.findByText("RAM")).toBeInTheDocument();
    expect(screen.queryByText("Windows RAM")).not.toBeInTheDocument();
  });

  test("keeps the Linux word when a sample without a system arrives", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: linux })];
    await renderSignedIn(daemon, <Reader />);
    expect(await screen.findByText("RAM")).toBeInTheDocument();

    daemon.addVitals(fakeVitals({ at: "2026-01-01T00:10:02Z", memory: fakeVitals().memory }));
    await waitFor(() => expect(screen.getByText("samples 2")).toBeInTheDocument());
    expect(screen.getByText("RAM")).toBeInTheDocument();
    expect(screen.queryByText("Windows RAM")).not.toBeInTheDocument();
    expect(daemon.historyReads).toBe(1);
  });

  test("shares one history read with the masthead reader", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: linux })];
    await renderSignedIn(daemon, <Reader />);
    await waitFor(() => expect(screen.getByText("samples 1")).toBeInTheDocument());
    expect(screen.getByText("RAM")).toBeInTheDocument();
    expect(daemon.historyReads).toBe(1);
  });

  test("a page with no history reader still shows the Linux word, with one read", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: linux })];
    await renderSignedIn(daemon, <Words />);
    expect(await screen.findByText("RAM")).toBeInTheDocument();
    expect(daemon.historyReads).toBe(1);
  });

  test("keeps the Linux word after a sign-out and a sign-in on the same page", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: linux })];
    await renderSignedIn(daemon, (
      <>
        <Words />
        <SignOut />
      </>
    ));
    expect(await screen.findByText("RAM")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(screen.getByText("Windows RAM")).toBeInTheDocument());

    const token = daemon.newSession();
    window.localStorage.setItem(SESSION_KEY, token);
    current?.fireStorage(SESSION_KEY, token);
    await settleUntil(() => current?.api.session.getState().kind === "signedIn");
    expect(await screen.findByText("RAM")).toBeInTheDocument();
  });

  test("signed out, sends no history request and keeps the Windows word", async () => {
    const daemon = new FakeDaemon();
    daemon.vitals = [fakeVitals({ memory: linux })];
    current = testApi(daemon);
    render(
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <LinuxWords>
            <Words />
          </LinuxWords>
        </ApiProvider>
      </PrefsProvider>,
    );
    expect(await screen.findByText("Windows RAM")).toBeInTheDocument();
    expect(daemon.historyReads).toBe(0);
  });

  test("a failed history read still follows a live sample that names Linux", async () => {
    const daemon = new FakeDaemon();
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    current = testApi(daemon, { fetch: failHistory(daemon.fetch) });
    current.api.start();
    await settleUntil(() => current?.api.session.getState().kind === "signedIn" && current.api.stream.status() === "open");
    render(
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <LinuxWords>
            <Words />
          </LinuxWords>
        </ApiProvider>
      </PrefsProvider>,
    );
    expect(await screen.findByText("Windows RAM")).toBeInTheDocument();

    daemon.addVitals(fakeVitals({ memory: linux }));
    expect(await screen.findByText("RAM")).toBeInTheDocument();
    expect(screen.queryByText("Windows RAM")).not.toBeInTheDocument();
  });
});
