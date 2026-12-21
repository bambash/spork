import { render, screen } from "@testing-library/react";
import { describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { PrefsProvider } from "../../app/prefs";
import { engineLicence } from "../about/notices";
import { LicenceLine } from "./LicenceLine";

function renderLine(licence: string | null) {
  const { hook } = memoryLocation({ path: "/engines" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <LicenceLine licence={licence} />
      </PrefsProvider>
    </Router>,
  );
}

describe("the licence line", () => {
  test("shows the identifier and a link to the About page's engines", () => {
    renderLine("MIT");
    expect(screen.getByText("Licence: MIT.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sources and licences" })).toHaveAttribute("href", "/about#engines");
  });

  test("says that the licence is not recorded yet, with the same link", () => {
    renderLine(null);
    expect(screen.getByText("Licence: not recorded yet.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sources and licences" })).toHaveAttribute("href", "/about#engines");
  });
});

describe("engineLicence", () => {
  test("gives the recorded licence of Basalt from the shared data", () => {
    expect(engineLicence("basalt")).toBe("MIT");
  });

  test("gives undefined for an engine that the shared data has no entry for", () => {
    expect(engineLicence("fake")).toBeUndefined();
    expect(engineLicence("")).toBeUndefined();
  });
});
