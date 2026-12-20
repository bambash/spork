import { render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, testApi, type TestApi } from "../../test/api";
import { FakeDaemon } from "../../test/fakeDaemon";
import { About } from "./About";
import { engines, programComponents, spork, workbenchComponents } from "./notices";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

function renderAbout(api: TestApi) {
  current = api;
  const { hook } = memoryLocation({ path: "/about" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={api.api}>
          <About />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

describe("the About page", () => {
  test("lists every Go module of the program", () => {
    renderAbout(testApi());
    const table = screen.getByRole("table", { name: "Go modules in the program" });
    expect(within(table).getAllByRole("row")).toHaveLength(programComponents.length + 1);
    expect(within(table).getByText("github.com/spf13/cobra")).toBeInTheDocument();
  });

  test("lists every package and font of the workbench", () => {
    renderAbout(testApi());
    const table = screen.getByRole("table", { name: "Packages and fonts in the workbench" });
    expect(within(table).getAllByRole("row")).toHaveLength(workbenchComponents.length + 1);
    const font = within(table).getByText("@fontsource-variable/fraunces").closest("tr") as HTMLElement;
    expect(within(font).getByText("OFL-1.1")).toBeInTheDocument();
  });

  test("shows each engine with its source, its licence and how Spork gets it", () => {
    renderAbout(testApi());
    const table = screen.getByRole("table", { name: "Engines that Spork works with" });
    expect(within(table).getAllByRole("row")).toHaveLength(engines.length + 1);
    const basalt = within(table).getByText("Basalt").closest("tr") as HTMLElement;
    expect(within(basalt).getByRole("link")).toHaveAttribute("href", "https://github.com/jesdga95/basalt");
    expect(within(basalt).getByText("MIT")).toBeInTheDocument();
    expect(within(basalt).getByText("Spork installs it")).toBeInTheDocument();
  });

  test("says that the cuBLAS libraries are NVIDIA software and links their licence", () => {
    renderAbout(testApi());
    const section = screen.getByRole("region", { name: "Engines" });
    expect(within(section).getByText(/Spork downloads them from NVIDIA/)).toBeInTheDocument();
    expect(within(section).getByRole("link", { name: /The NVIDIA CUDA Toolkit licence/ })).toHaveAttribute(
      "href",
      "https://docs.nvidia.com/cuda/eula/index.html",
    );
  });

  test("shows the licence of Spork and the statement on names", () => {
    renderAbout(testApi());
    const section = screen.getByRole("region", { name: "Spork" });
    expect(within(section).getByText(spork.copyright)).toBeInTheDocument();
    expect(within(section).getByText("MIT")).toBeInTheDocument();
    const names = screen.getByRole("region", { name: "Names and trademarks" });
    expect(within(names).getByText(spork.statement)).toBeInTheDocument();
  });

  test("carries the licence text of Spork and of every component", () => {
    const { container } = renderAbout(testApi());
    // One disclosure for Spork, and one for each component.
    expect(container.querySelectorAll("details")).toHaveLength(
      1 + programComponents.length + workbenchComponents.length,
    );
  });

  test("shows the version of the daemon", async () => {
    const daemon = new FakeDaemon();
    daemon.meta = { ...daemon.meta, version: "0.9.1" };
    renderAbout(await signedInApi(daemon));
    const section = screen.getByRole("region", { name: "Spork" });
    expect(await within(section).findByText("0.9.1")).toBeInTheDocument();
  });
});
