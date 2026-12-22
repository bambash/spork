import { render, screen, within } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { DayBars } from "./DayBars";
import { dayStarts, type UsageDay } from "./usageDays";

/** Days of a range, ending on the given day, with the output of each day. Invented values. */
function days(outputs: readonly number[]): UsageDay[] {
  const starts = dayStarts(new Date(2026, 2, 10, 12), outputs.length);
  return outputs.map((output, index) => ({ start: starts[index] ?? 0, output }));
}

describe("DayBars", () => {
  test.each([7, 90])("gives a screen reader one table row for each of %i days", (count) => {
    const outputs = Array.from({ length: count }, (_, index) => index * 10);
    render(<DayBars days={days(outputs)} />);
    const table = screen.getByRole("table", { name: "Output tokens for each day" });
    const body = within(table).getAllByRole("row").slice(1);
    expect(body).toHaveLength(count);
    expect(within(body[count - 1] as HTMLElement).getByRole("rowheader")).toHaveTextContent("Today, Mar 10");
  });

  test("marks today and labels the bars for seven days only", () => {
    const { unmount } = render(<DayBars days={days([1, 2, 3, 4, 5, 6, 7])} />);
    // The first bar has its weekday, and the last bar is labelled Today, not its weekday.
    expect(screen.getByText("Wed")).toBeInTheDocument();
    expect(screen.getByText("Mon")).toBeInTheDocument();
    expect(screen.getByText("Today")).toBeInTheDocument();
    expect(screen.queryByText("Tue")).not.toBeInTheDocument();
    expect(screen.getAllByText("7").length).toBeGreaterThan(0);
    unmount();

    const long = render(<DayBars days={days(Array.from({ length: 30 }, () => 5))} />);
    expect(screen.getByText("Today")).toBeInTheDocument();
    expect(long.container.querySelector("[aria-hidden='true']")?.querySelectorAll("span")).toHaveLength(0);
  });

  test("names the sum and the highest day", () => {
    render(<DayBars days={days([0, 1000, 300, 0, 0, 0, 0])} />);
    expect(screen.getByText("1,300 output tokens. The highest day is Mar 5, with 1,000.")).toBeInTheDocument();
  });

  test("draws no bar and names no highest day when every day is 0", () => {
    const { container } = render(<DayBars days={days([0, 0, 0, 0, 0, 0, 0])} />);
    expect(screen.getByText("Output tokens: 0")).toBeInTheDocument();
    expect(screen.queryByText(/highest day/)).not.toBeInTheDocument();
    expect(container.querySelectorAll("[style*='height']")).toHaveLength(0);
  });

  test("hides the table in a wrapper, since a table ignores the hiding class", () => {
    render(<DayBars days={days([0, 1000, 300, 0, 0, 0, 0])} />);
    const table = screen.getByRole("table", { name: "Output tokens for each day" });
    expect(table).not.toHaveClass("visually-hidden");
    expect(table.parentElement).toHaveClass("visually-hidden");
  });

  test("draws a bar only for a day with tokens", () => {
    const { container } = render(<DayBars days={days([0, 1000, 300, 0, 0, 0, 0])} />);
    expect(container.querySelectorAll("[style*='height']")).toHaveLength(2);
  });
});
