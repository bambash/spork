import { afterEach, describe, expect, test, vi } from "vitest";

import { distanceToEnd, followAfterMove, pageScroller, type ScrollPosition } from "./followEnd";

// A page of 1000 px in a window of 400 px: its end is at top 600.
const at = (top: number, content = 1000): ScrollPosition => ({ top, viewport: 400, content });

describe("followAfterMove", () => {
  test.each([
    { name: "growth without a move keeps following", following: true, lastTop: 600, now: at(600, 1200), want: true },
    { name: "growth without a move keeps not following", following: false, lastTop: 300, now: at(300, 1200), want: false },
    { name: "a move up by 10 px stops following", following: true, lastTop: 600, now: at(590), want: false },
    {
      name: "a move up because the page got shorter keeps following",
      following: true,
      lastTop: 600,
      now: at(500, 900),
      want: true,
    },
    { name: "a move down to 48 px from the end starts following", following: false, lastTop: 300, now: at(552), want: true },
    { name: "a move down to 49 px from the end does not start following", following: false, lastTop: 300, now: at(551), want: false },
    { name: "no move near the end does not start following", following: false, lastTop: 600, now: at(600), want: false },
  ])("$name", ({ following, lastTop, now, want }) => {
    expect(followAfterMove(following, lastTop, now)).toBe(want);
  });
});

describe("distanceToEnd", () => {
  test("is never negative", () => {
    expect(distanceToEnd({ top: 0, viewport: 400, content: 100 })).toBe(0);
    expect(distanceToEnd(at(700))).toBe(0);
  });

  test("counts the pixels left to the end", () => {
    expect(distanceToEnd(at(550))).toBe(50);
  });
});

describe("pageScroller.toEnd", () => {
  const page = document.documentElement;
  const originalMatchMedia = window.matchMedia;
  const hadScrollTo = "scrollTo" in page;

  afterEach(() => {
    window.matchMedia = originalMatchMedia;
    if (!hadScrollTo) {
      delete (page as { scrollTo?: unknown }).scrollTo;
    }
  });

  function stubMotion(reduce: boolean): void {
    window.matchMedia = vi.fn().mockImplementation(() => ({ matches: reduce })) as unknown as typeof window.matchMedia;
  }

  test("uses smooth motion only when asked", () => {
    stubMotion(false);
    const scrollTo = vi.fn();
    (page as { scrollTo?: unknown }).scrollTo = scrollTo;

    pageScroller.toEnd(true);
    expect(scrollTo).toHaveBeenCalledWith({ top: page.scrollHeight, behavior: "smooth" });

    scrollTo.mockClear();
    pageScroller.toEnd(false);
    expect(scrollTo).not.toHaveBeenCalled();
  });

  test("does not use smooth motion with reduced motion", () => {
    stubMotion(true);
    const scrollTo = vi.fn();
    (page as { scrollTo?: unknown }).scrollTo = scrollTo;

    pageScroller.toEnd(true);
    expect(scrollTo).not.toHaveBeenCalled();
  });
});
