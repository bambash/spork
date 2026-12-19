import { render, screen } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { GeneratingProvider, useGenerating, useHoldGenerating } from "./generating";

function Holder({ active }: { readonly active: boolean }) {
  useHoldGenerating(active);
  return null;
}

function Shown() {
  return <p>{useGenerating() ? "on" : "off"}</p>;
}

describe("the generating state", () => {
  test("is on while a holder is active, and off when it stops or leaves", () => {
    const { rerender } = render(
      <GeneratingProvider>
        <Holder active={false} />
        <Shown />
      </GeneratingProvider>,
    );
    expect(screen.getByText("off")).toBeInTheDocument();
    rerender(
      <GeneratingProvider>
        <Holder active />
        <Shown />
      </GeneratingProvider>,
    );
    expect(screen.getByText("on")).toBeInTheDocument();
    rerender(
      <GeneratingProvider>
        <Holder active={false} />
        <Shown />
      </GeneratingProvider>,
    );
    expect(screen.getByText("off")).toBeInTheDocument();
    rerender(
      <GeneratingProvider>
        <Holder active />
        <Shown />
      </GeneratingProvider>,
    );
    rerender(
      <GeneratingProvider>
        <Shown />
      </GeneratingProvider>,
    );
    expect(screen.getByText("off")).toBeInTheDocument();
  });

  test("stays on while one of two holders is active", () => {
    const { rerender } = render(
      <GeneratingProvider>
        <Holder active />
        <Holder active />
        <Shown />
      </GeneratingProvider>,
    );
    rerender(
      <GeneratingProvider>
        <Holder active />
        <Holder active={false} />
        <Shown />
      </GeneratingProvider>,
    );
    expect(screen.getByText("on")).toBeInTheDocument();
  });

  test("does nothing outside the provider", () => {
    render(
      <>
        <Holder active />
        <Shown />
      </>,
    );
    expect(screen.getByText("off")).toBeInTheDocument();
  });
});
