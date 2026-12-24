import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeModelFacts } from "../../test/fakeDaemon";
import { RequestName } from "./RequestName";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.restoreAllMocks();
});

/** Renders the line for the model of the fake daemon. */
async function renderName(daemon: FakeDaemon, fallback: string | null) {
  current = await signedInApi(daemon);
  const view = render(
    <PrefsProvider>
      <ApiProvider api={current.api}>
        <RequestName model="demo-chat" fallback={fallback} />
      </ApiProvider>
    </PrefsProvider>,
  );
  return view;
}

describe("RequestName", () => {
  test("shows the short name that the daemon gives, in code font", async () => {
    const daemon = new FakeDaemon();
    daemon.modelFacts = { ...fakeModelFacts, request_name: "coder" };
    await renderName(daemon, "demo-served");
    expect(screen.getByText("Name to use in requests")).toBeInTheDocument();
    const name = await screen.findByText("coder");
    expect(name.tagName).toBe("CODE");
    expect(screen.queryByText("demo-served")).not.toBeInTheDocument();
  });

  test("the name and its copy button share one parent, so the button stays beside a long name", async () => {
    const daemon = new FakeDaemon();
    daemon.modelFacts = { ...fakeModelFacts, request_name: "a-very-long-name-for-the-short-name-of-a-model-64-bytes-x" };
    await renderName(daemon, null);
    const name = await screen.findByText("a-very-long-name-for-the-short-name-of-a-model-64-bytes-x");
    const button = screen.getByRole("button", { name: "Copy" });
    expect(name.parentElement).toBeInstanceOf(HTMLDivElement);
    expect(name.parentElement).toContainElement(button);
    expect(name.parentElement?.contains(screen.getByText("Name to use in requests"))).toBe(false);
  });

  test("shows the fallback while the model list has no name", async () => {
    const daemon = new FakeDaemon();
    daemon.modelFacts = fakeModelFacts;
    await renderName(daemon, "demo-served");
    expect(await screen.findByText("demo-served")).toBeInTheDocument();
  });

  test("shows nothing when there is no name", async () => {
    const daemon = new FakeDaemon();
    daemon.modelFacts = fakeModelFacts;
    const view = await renderName(daemon, null);
    await waitFor(() => expect(view.container).toBeEmptyDOMElement());
  });

  test("copies the name with its button", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.modelFacts = { ...fakeModelFacts, request_name: "coder" };
    await renderName(daemon, null);
    await user.click(await screen.findByRole("button", { name: "Copy" }));
    expect(await screen.findByRole("button", { name: "Copied" })).toBeInTheDocument();
    expect(await navigator.clipboard.readText()).toBe("coder");
  });

  test("asks for a copy by hand when the clipboard refuses", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.modelFacts = { ...fakeModelFacts, request_name: "coder" };
    await renderName(daemon, null);
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("refused"));
    await user.click(await screen.findByRole("button", { name: "Copy" }));
    expect(await screen.findByText("Selected. Copy it with Ctrl+C.")).toBeVisible();
  });
});

describe("RequestName with a recipe", () => {
  test("shows the name with the recipe after a colon, without the label, and copies that", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.modelFacts = { ...fakeModelFacts, request_name: "coder" };
    current = await signedInApi(daemon);
    render(
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <RequestName model="demo-chat" fallback={null} recipe="long" />
        </ApiProvider>
      </PrefsProvider>,
    );
    expect(await screen.findByText("coder:long")).toBeInTheDocument();
    expect(screen.queryByText("Name to use in requests")).not.toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Copy" }));
    expect(await navigator.clipboard.readText()).toBe("coder:long");
  });
});
