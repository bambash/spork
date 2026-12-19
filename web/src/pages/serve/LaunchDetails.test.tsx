import { render, screen } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { PrefsProvider } from "../../app/prefs";
import { fakeInstance } from "../../test/fakeDaemon";
import { LaunchDetails } from "./LaunchDetails";

function renderDetails(overrides: Parameters<typeof fakeInstance>[0]) {
  return render(
    <PrefsProvider>
      <LaunchDetails instance={fakeInstance(overrides)} />
    </PrefsProvider>,
  );
}

describe("LaunchDetails", () => {
  test("lists the changed settings and keeps the command line closed", () => {
    renderDetails({
      settings: { context: 4096, "warm-start": true },
      command_line: "fake-engine --context 4096 --key-file /run/pretend/engine.key",
    });
    expect(screen.getByText("context")).toBeInTheDocument();
    expect(screen.getByText("4,096")).toBeInTheDocument();
    expect(screen.getByText("warm-start")).toBeInTheDocument();
    expect(screen.getByText("On")).toBeInTheDocument();
    expect(screen.getByText("Command line").closest("details")).not.toHaveAttribute("open");
  });

  test("says that the engine runs with its defaults", () => {
    renderDetails({ settings: {}, command_line: "fake-engine --host 127.0.0.1" });
    expect(screen.getByText("The engine runs with its default settings.")).toBeInTheDocument();
  });

  test("shows nothing when the daemon knows neither", () => {
    const { container } = renderDetails({ settings: {}, command_line: "" });
    expect(container).toBeEmptyDOMElement();
  });
});
