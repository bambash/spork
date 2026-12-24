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

  test("names each launch setting in plain words, with its engine name", () => {
    renderDetails({ settings: { context: 4096, "warm-start": true }, command_line: "" });
    const terms = screen.getAllByRole("term");
    expect(terms[0]).toHaveTextContent("Context length");
    expect(terms[0]).toHaveTextContent("context");
    expect(terms[1]).toHaveTextContent("warm-start");
  });

  test("says that the engine runs with its defaults", () => {
    renderDetails({ settings: {}, command_line: "fake-engine --host 127.0.0.1" });
    expect(screen.getByText("The engine runs with its default settings.")).toBeInTheDocument();
  });

  test("shows nothing when the daemon knows neither", () => {
    const { container } = renderDetails({ settings: {}, command_line: "" });
    expect(container).toBeEmptyDOMElement();
  });

  test("says where each setting came from", () => {
    renderDetails({
      settings: { context: 1_048_576, "load-time": 0.5 },
      setting_sources: { context: "default_context", "load-time": "saved" },
      command_line: "fake-engine --context 1048576 --load-time 0.5",
    });
    expect(screen.getByText("1,048,576, full context of the model")).toBeInTheDocument();
    expect(screen.getByText("0.5, saved setting")).toBeInTheDocument();
  });

  test("lists the saved settings that the load left out", () => {
    const message = 'The engine no longer takes the setting "warp-drive", so a start leaves the saved value out.';
    renderDetails({
      settings: {},
      command_line: "",
      left_out: [{ code: "option_unknown", key: "warp-drive", message }],
    });
    expect(screen.getByText("Saved settings that this load left out")).toBeInTheDocument();
    expect(screen.getByText(`warp-drive: ${message}`)).toBeInTheDocument();
  });
});

describe("LaunchDetails with a recipe", () => {
  test("names the recipe of the load, also when no setting differs from the defaults", () => {
    renderDetails({ settings: {}, recipe: "long", command_line: "" });
    expect(screen.getByText("Recipe")).toBeInTheDocument();
    expect(screen.getByText("long")).toBeInTheDocument();
    expect(screen.queryByText("The engine runs with its default settings.")).not.toBeInTheDocument();
  });
});
