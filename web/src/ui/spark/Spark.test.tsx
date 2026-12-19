import { render } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { Spark } from "./Spark";

const points = [
  { at: 0, value: 0 },
  { at: 2000, value: 50 },
  { at: 4000, value: 100 },
];

describe("Spark", () => {
  test("draws the line, hidden from a screen reader", () => {
    const { container } = render(
      <Spark points={points} start={0} end={120_000} top={100} maxGapMs={6000} />,
    );
    const svg = container.querySelector("svg");
    expect(svg).toHaveAttribute("aria-hidden", "true");
    expect(container.querySelector("path")).toHaveAttribute("d", "M0 23L2 12L4 1");
    expect(container.querySelectorAll("line")).toHaveLength(1);
  });

  test("draws no line without a top or a reading", () => {
    const { container, rerender } = render(
      <Spark points={points} start={0} end={120_000} top={null} maxGapMs={6000} />,
    );
    expect(container.querySelector("path")).toBeNull();
    expect(container.querySelectorAll("line")).toHaveLength(1);

    rerender(
      <Spark
        points={[
          { at: 0, value: null },
          { at: 2000, value: null },
        ]}
        start={0}
        end={120_000}
        top={100}
        maxGapMs={6000}
      />,
    );
    expect(container.querySelector("path")).toBeNull();
    expect(container.querySelectorAll("line")).toHaveLength(1);
  });
});
