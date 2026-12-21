import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import { Segmented, type SegmentedOption } from "./Segmented";

type Format = "gguf" | "safetensors";

const options: readonly SegmentedOption<Format>[] = [
  { value: "gguf", label: "GGUF" },
  { value: "safetensors", label: "Safetensors" },
];

function FormatChoice({ value = "gguf" as Format, onChange = () => undefined }: { value?: Format; onChange?: (value: Format) => void }) {
  return <Segmented<Format> label="Format" options={options} value={value} onChange={onChange} />;
}

// jsdom has no layout. The measure reads the widths of the track, so the test
// gives them: the track is wider than the control when the options are not
// stacked, and as wide as the control when they are.
let unstackedWidth = 300;
const CONTROL_WIDTH = 200;

// The fake observers. The test fires the last one with the width of the control.
const observers: FakeObserver[] = [];
class FakeObserver {
  constructor(private readonly callback: ResizeObserverCallback) {
    observers.push(this);
  }
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
  fire(width: number): void {
    this.callback([{ contentRect: { width } } as ResizeObserverEntry], this as unknown as ResizeObserver);
  }
}

beforeEach(() => {
  unstackedWidth = 300;
  observers.length = 0;
  vi.stubGlobal("ResizeObserver", FakeObserver);
  vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(function (this: HTMLElement) {
    return this.closest("[data-stacked]") === null ? unstackedWidth : CONTROL_WIDTH;
  });
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(CONTROL_WIDTH);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("Segmented", () => {
  test("each option is a radio, the chosen one is checked, and a click chooses it", async () => {
    const chosen: Format[] = [];
    render(<FormatChoice onChange={(value) => chosen.push(value)} />);
    const group = screen.getByRole("group", { name: "Format" });
    expect(screen.getByRole("radio", { name: "GGUF" })).toBeChecked();
    expect(screen.getByRole("radio", { name: "Safetensors" })).not.toBeChecked();
    await userEvent.setup().click(screen.getByRole("radio", { name: "Safetensors" }));
    expect(chosen).toEqual(["safetensors"]);
    expect(group).not.toHaveAttribute("data-stacked");
  });

  test("stacks the options when they do not fit the control", () => {
    render(<FormatChoice />);
    const group = screen.getByRole("group", { name: "Format" });
    observers.at(-1)?.fire(CONTROL_WIDTH);
    expect(group).toHaveAttribute("data-stacked");
  });

  test("keeps the options in a row when they fit, and unstacks when they stop fitting", () => {
    render(<FormatChoice />);
    const group = screen.getByRole("group", { name: "Format" });
    unstackedWidth = 150;
    observers.at(-1)?.fire(400);
    expect(group).not.toHaveAttribute("data-stacked");
    unstackedWidth = 300;
    observers.at(-1)?.fire(200);
    expect(group).toHaveAttribute("data-stacked");
  });

  test("measures the control unstacked, so a stacked control does not stay stacked", () => {
    render(<FormatChoice />);
    const group = screen.getByRole("group", { name: "Format" });
    // The control fits in its unstacked state, so it is not stacked.
    unstackedWidth = 150;
    observers.at(-1)?.fire(400);
    // Fired again at the same width: no new measure, no change.
    observers.at(-1)?.fire(400);
    expect(group).not.toHaveAttribute("data-stacked");
  });

  test("never stacks without a ResizeObserver", () => {
    vi.unstubAllGlobals();
    render(<FormatChoice />);
    expect(screen.getByRole("group", { name: "Format" })).not.toHaveAttribute("data-stacked");
  });
});
