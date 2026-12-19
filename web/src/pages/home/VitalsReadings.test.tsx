import { render, screen } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { fakeVitals } from "../../test/fakeDaemon";
import { VitalsReadings } from "./VitalsReadings";

const GIB = 2 ** 30;

// The row of one reading: its value, its whole text and the path of its line.
function row(label: string) {
  const element = screen.getByText(label).closest("div");
  const plain = (text: string | null | undefined) => (text ?? "").replaceAll("\u00a0", " ");
  return {
    value: plain(element?.querySelector("dd")?.textContent),
    text: plain(element?.textContent),
    path: element?.querySelector("path")?.getAttribute("d") ?? null,
    element,
  };
}

const noGpu = {
  name: "",
  utilization_percent: null,
  memory_used_bytes: null,
  memory_total_bytes: null,
  temperature_celsius: null,
  power_watts: null,
};

describe("VitalsReadings", () => {
  test("shows each reading with its unit", () => {
    render(<VitalsReadings samples={[fakeVitals()]} />);
    expect(row("GPU use").value).toBe("37%");
    expect(row("GPU temperature").value).toBe("54 °C");
    expect(row("GPU power").value).toBe("41.5 W");
    expect(row("CPU use").value).toBe("22%");
    expect(row("Disk of the home folder").value).toBe("300 GB free of 1,024 GB");
    expect(row("Power source").value).toBe("Plugged in");
  });

  test("gives each history line its range in words", () => {
    render(
      <VitalsReadings
        samples={[
          fakeVitals({ at: "2026-01-01T00:10:00Z", cpu_use_percent: 22 }),
          fakeVitals({ at: "2026-01-01T00:10:02Z", cpu_use_percent: 64 }),
        ]}
      />,
    );
    const cpu = row("CPU use");
    expect(cpu.text).toContain("Last ten minutes: 22% to 64%");
    expect(cpu.path).not.toBeNull();
    expect(cpu.element?.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });

  test("holds up with missing GPU data", () => {
    render(<VitalsReadings samples={[fakeVitals({ gpu: noGpu })]} />);
    for (const label of ["GPU use", "GPU temperature", "GPU power"]) {
      const reading = row(label);
      expect(reading.value).toBe("No reading yet");
      expect(reading.text).toContain("No reading in the last ten minutes");
      expect(reading.path).toBeNull();
      expect(reading.text).not.toMatch(/\d/);
    }
    expect(row("CPU use").value).toBe("22%");
  });

  test("says the power source and the charge", () => {
    const { unmount } = render(
      <VitalsReadings samples={[fakeVitals({ power: { source: "battery", battery_percent: 64 } })]} />,
    );
    expect(row("Power source").value).toBe("On battery, 64% charged");
    unmount();

    const second = render(
      <VitalsReadings samples={[fakeVitals({ power: { source: "battery", battery_percent: null } })]} />,
    );
    expect(row("Power source").value).toBe("On battery");
    second.unmount();

    render(<VitalsReadings samples={[fakeVitals({ power: { source: "unknown", battery_percent: null } })]} />);
    expect(row("Power source").value).toBe("No reading yet");
  });

  test("names the disk of the models folder", () => {
    render(
      <VitalsReadings
        samples={[
          fakeVitals({
            disks: [
              { role: "home", free_bytes: 300 * GIB, total_bytes: 1024 * GIB },
              { role: "models", free_bytes: 10 * GIB, total_bytes: 20 * GIB },
            ],
          }),
        ]}
      />,
    );
    expect(row("Disk of the models folder").value).toBe("10 GB free of 20 GB");
  });

  test("shows the empty state without a sample", () => {
    const { container } = render(<VitalsReadings samples={[]} />);
    expect(screen.getByText("No readings yet.")).toBeInTheDocument();
    expect(container.querySelector("dl")).toBeNull();
  });
});
