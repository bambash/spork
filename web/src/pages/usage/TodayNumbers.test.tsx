import type { UseQueryResult } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import type { UsageHour } from "../../api/types.gen";
import { fakeUsageHour } from "../../test/fakeDaemon";
import { TodayNumbers } from "./TodayNumbers";
import numbersCss from "./TodayNumbers.module.css?raw";
import type { TodayUsage } from "./usageDays";

/** The result of the read of today, as the page holds it. */
function read(hours: UsageHour[], enabled = true): UseQueryResult<TodayUsage> {
  return {
    data: { from: 0, answer: { enabled, retention_days: 400, hours, keys: [] } },
    isError: false,
    error: null,
    isPending: false,
  } as unknown as UseQueryResult<TodayUsage>;
}

/** The text of the tile with the label. */
function tile(label: string): HTMLElement {
  const term = screen.getByText(label, { selector: "dt" });
  return term.parentElement as HTMLElement;
}

describe("TodayNumbers", () => {
  test("shows the four numbers with their notes and the start time", () => {
    const hours = [fakeUsageHour({ requests: 4, errors: 1, prompt_tokens: 480, cached_tokens: 240, output_tokens: 120 })];
    render(<TodayNumbers today={read(hours)} />);
    expect(within(tile("Requests")).getByText("4")).toBeInTheDocument();
    expect(within(tile("Requests")).getByText("1 error")).toBeInTheDocument();
    expect(within(tile("Output tokens")).getByText("120")).toBeInTheDocument();
    expect(within(tile("Output tokens")).getByText("480 prompt tokens")).toBeInTheDocument();
    expect(within(tile("Cache hits")).getByText("50%")).toBeInTheDocument();
    expect(within(tile("Cache hits")).getByText("Of prompt tokens, as the engines report")).toBeInTheDocument();
    // 98 tokens over 2.45 seconds, from the fixture.
    expect(tile("Reply speed").querySelector("dd")?.textContent).toBe("40 tok/s");
    expect(within(tile("Reply speed")).getByText("Average of 2 streamed replies")).toBeInTheDocument();
    expect(screen.getByText(/^Since \d\d:\d\d, every request through Spork$/)).toBeInTheDocument();
    // No reply had no token counts, so no line about them shows.
    expect(screen.queryByText(/gave no token counts/)).not.toBeInTheDocument();
  });

  test("shows the reply speed as a dash with no streamed reply, never 0 or NaN", () => {
    render(<TodayNumbers today={read([fakeUsageHour({ decode_requests: 0, decode_tokens: 0, decode_seconds: 0 })])} />);
    expect(within(tile("Reply speed")).getByText("None")).toBeInTheDocument();
    expect(within(tile("Reply speed")).getByText("No streamed reply yet")).toBeInTheDocument();
    expect(screen.queryByText(/NaN|Infinity/)).not.toBeInTheDocument();
  });

  test("shows None, never NaN, for an hour without the decode fields", () => {
    const old = { ...fakeUsageHour({ output_tokens: 500 }) } as Partial<UsageHour>;
    delete old.decode_requests;
    delete old.decode_tokens;
    delete old.decode_seconds;
    delete old.uncounted_requests;
    render(<TodayNumbers today={read([old as UsageHour])} />);
    expect(within(tile("Reply speed")).getByText("None")).toBeInTheDocument();
    expect(within(tile("Reply speed")).getByText("No streamed reply yet")).toBeInTheDocument();
    expect(screen.queryByText(/NaN/)).not.toBeInTheDocument();
  });

  test("notes one streamed reply in the singular", () => {
    render(<TodayNumbers today={read([fakeUsageHour({ decode_requests: 1, decode_tokens: 10, decode_seconds: 1 })])} />);
    expect(within(tile("Reply speed")).getByText("One streamed reply")).toBeInTheDocument();
  });

  test("counts the replies that gave no token counts, one and more", () => {
    const { unmount } = render(<TodayNumbers today={read([fakeUsageHour({ uncounted_requests: 1 })])} />);
    expect(screen.getByText("One reply gave no token counts.")).toBeInTheDocument();
    unmount();
    render(<TodayNumbers today={read([fakeUsageHour({ uncounted_requests: 2 }), fakeUsageHour({ uncounted_requests: 1, model: "other" })])} />);
    expect(screen.getByText("3 replies gave no token counts.")).toBeInTheDocument();
  });

  test("heads the day with the true start of the read, not with midnight", () => {
    // A half-hour zone starts the read at 23:30 of the day before. The heading shows that start.
    const from = new Date(2026, 2, 10, 23, 30).getTime();
    const hours = [fakeUsageHour({ requests: 1 })];
    const data = { from, answer: { enabled: true, retention_days: 400, hours, keys: [] } };
    render(<TodayNumbers today={{ data, isError: false, error: null, isPending: false } as unknown as UseQueryResult<TodayUsage>} />);
    expect(screen.getByText("Since 23:30, every request through Spork")).toBeInTheDocument();
  });

  test("shows None for cache hits when nothing was cached, never 0%", () => {
    render(<TodayNumbers today={read([fakeUsageHour({ prompt_tokens: 480, cached_tokens: 0 })])} />);
    expect(within(tile("Cache hits")).getByText("None")).toBeInTheDocument();
    expect(within(tile("Cache hits")).getByText("No engine reported a cached token")).toBeInTheDocument();
    expect(screen.queryByText("0%")).not.toBeInTheDocument();
  });

  test("shows under 1% for a share that rounds down to 0%, never 0%", () => {
    render(<TodayNumbers today={read([fakeUsageHour({ prompt_tokens: 100_000, cached_tokens: 400 })])} />);
    expect(within(tile("Cache hits")).getByText("Under 1%")).toBeInTheDocument();
    expect(screen.queryByText("0%")).not.toBeInTheDocument();
  });

  test("shows None for cache hits when there is no prompt token", () => {
    render(<TodayNumbers today={read([fakeUsageHour({ prompt_tokens: 0, cached_tokens: 0 })])} />);
    expect(within(tile("Cache hits")).getByText("None")).toBeInTheDocument();
    expect(screen.queryByText("0%")).not.toBeInTheDocument();
  });

  test("shows zero requests as 0: a measured zero is a number", () => {
    render(<TodayNumbers today={read([])} />);
    expect(within(tile("Requests")).getByText("0")).toBeInTheDocument();
    expect(within(tile("Requests")).getByText("No errors")).toBeInTheDocument();
  });

  test("shows a figure of a million with its whole number for a screen reader", () => {
    render(<TodayNumbers today={read([fakeUsageHour({ output_tokens: 1_420_000, prompt_tokens: 0 })])} />);
    expect(within(tile("Output tokens")).getByText("1,420,000")).toHaveClass("visually-hidden");
  });

  test("shows no number when the history is off", () => {
    render(<TodayNumbers today={read([], false)} />);
    expect(screen.getByText("The usage history is off")).toBeInTheDocument();
    expect(screen.getByText("spork config set history.enabled true")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open the request log" })).toHaveAttribute("href", "/usage");
    expect(screen.queryByText("Requests", { selector: "dt" })).not.toBeInTheDocument();
  });

  test("shows no number when the service is missing", () => {
    const missing = {
      data: undefined,
      isError: true,
      error: new ApiError(503, "not_available", "This Spork runs without the service.", {}),
      isPending: false,
    } as unknown as UseQueryResult<TodayUsage>;
    render(<TodayNumbers today={missing} />);
    expect(screen.getByText("Usage is not available")).toBeInTheDocument();
    expect(screen.queryByText("Requests", { selector: "dt" })).not.toBeInTheDocument();
  });

  test("has no prompt speed", () => {
    render(<TodayNumbers today={read([fakeUsageHour()])} />);
    expect(screen.queryByText(/prompt speed/i)).not.toBeInTheDocument();
  });

  test("draws one frame, the card's, with single dividers between tiles only", () => {
    const rule = (selector: string) => new RegExp(String.raw`\.${selector} \{([^}]*)\}`).exec(numbersCss)?.[1] ?? "";
    // The strip clips the lines that would sit on its outer edges.
    expect(rule("strip")).toMatch(/overflow:\s*hidden/);
    // The grid runs past the right and the bottom, where the clipped lines fall.
    expect(rule("tiles")).toMatch(/margin:\s*0 calc\(-1 \* var\(--line\)\) calc\(-1 \* var\(--line\)\) 0/);
    expect(rule("tiles")).not.toMatch(/border/);
    expect(rule("tiles")).not.toMatch(/background/);
    // Each tile draws its right and bottom line only: no edge of the strip is drawn by a tile.
    const tile = rule("tile");
    expect(tile).toMatch(/border-right:/);
    expect(tile).toMatch(/border-bottom:/);
    expect(tile).not.toMatch(/border-top:/);
    expect(tile).not.toMatch(/border-left:/);
    // A tile has no background, so the card's rounded corner is not covered by a square.
    expect(tile).not.toMatch(/background/);
    // The grid has one column at 320 px, two from 19rem and four from 36rem, and never a row with an empty cell.
    expect(numbersCss).toMatch(/@container today \(min-width: 19rem\)/);
    expect(numbersCss).toMatch(/@container today \(min-width: 36rem\)/);
    expect(rule("strip")).toMatch(/container:\s*today/);
    // No filled area of the line colour anywhere in the strip.
    expect(numbersCss).not.toMatch(/background:\s*var\(--rule\)/);
  });

  test("holds the four numbers in one strip, inside a frame", () => {
    render(<TodayNumbers today={read([fakeUsageHour()])} />);
    const strip = screen.getByText("Requests", { selector: "dt" }).closest("dl") as HTMLElement;
    expect(strip.children).toHaveLength(4);
    expect(within(strip).getByText("Output tokens", { selector: "dt" })).toBeInTheDocument();
    expect(within(strip).getByText("Cache hits", { selector: "dt" })).toBeInTheDocument();
    expect(within(strip).getByText("Reply speed", { selector: "dt" })).toBeInTheDocument();
    // The grid sits in the clipping strip, and the strip sits in the card.
    expect(strip.parentElement?.className).toMatch(/strip/);
    expect(strip.parentElement?.parentElement?.className).toMatch(/card/);
  });

});
