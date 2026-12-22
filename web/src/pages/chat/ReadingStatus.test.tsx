import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import type { ChatPromptProgress } from "../../api/types.gen";
import { ReadingStatus, SAY_EVERY_MS } from "./ReadingStatus";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

/** A report of a prompt of 100 tokens, with the count that is read. */
function report(processed: number): ChatPromptProgress {
  return { total: 100, cache: 0, processed, time_ms: 0 };
}

/** Moves the fake clock on, inside act, so the timers and the renders run. */
function passTime(ms: number): void {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

describe("ReadingStatus", () => {
  test("says the newest percentage every five seconds, and not at each report", () => {
    const { rerender } = render(<ReadingStatus reading={report(0)} />);
    const status = screen.getByRole("status");

    // Ten reports in four seconds say nothing.
    for (let i = 1; i <= 10; i++) {
      passTime(400);
      rerender(<ReadingStatus reading={report(i * 5)} />);
    }
    expect(status).toHaveTextContent("");

    // At five seconds it says the newest report, once.
    passTime(1000);
    expect(status).toHaveTextContent("Reading the prompt: 50%");

    // A report in the next five seconds waits for the tick at ten seconds.
    rerender(<ReadingStatus reading={report(75)} />);
    passTime(SAY_EVERY_MS - 1000);
    expect(status).toHaveTextContent("Reading the prompt: 50%");
    passTime(1000);
    expect(status).toHaveTextContent("Reading the prompt: 75%");
  });

  test("empties the line when the reading ends, and says nothing after", () => {
    const { rerender } = render(<ReadingStatus reading={report(40)} />);
    const status = screen.getByRole("status");
    passTime(SAY_EVERY_MS);
    expect(status).toHaveTextContent("Reading the prompt: 40%");

    rerender(<ReadingStatus reading={null} />);
    expect(status).toHaveTextContent("");
    passTime(SAY_EVERY_MS * 3);
    expect(status).toHaveTextContent("");
  });

  test("says nothing for a reading that ends before the first tick", () => {
    const { rerender } = render(<ReadingStatus reading={report(10)} />);
    passTime(SAY_EVERY_MS - 1);
    rerender(<ReadingStatus reading={null} />);
    passTime(SAY_EVERY_MS);
    expect(screen.getByRole("status")).toHaveTextContent("");
  });
});
