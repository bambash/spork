import { useCallback, useEffect, useRef, useState } from "react";

/** Where the page is scrolled, in CSS pixels. */
export interface ScrollPosition {
  readonly top: number;
  readonly viewport: number;
  readonly content: number;
}

/** What scrolls the log. The page gives the document, and a test gives its own. */
export interface LogScroller {
  position(): ScrollPosition;
  /** Goes to the end. Smooth motion is a wish: reduced motion turns it off. */
  toEnd(smooth: boolean): void;
  /** Calls back on a scroll and on a change of the window size. Returns the function that stops it. */
  listen(onScroll: () => void, onResize: () => void): () => void;
}

/** A reader who scrolls down to this distance from the end follows the reply again. */
export const NEAR_END = 48;
// Browsers round scroll positions, so the end can be off by a pixel or two.
const AT_END = 2;

/** The distance from the place where the page is scrolled to its end. Never negative. */
export function distanceToEnd({ top, viewport, content }: ScrollPosition): number {
  return Math.max(0, content - viewport - top);
}

/**
 * Tells whether the log follows the reply after a move. A move up stops it,
 * unless the page is at its end: a page that gets shorter also moves up.
 * Growth without a move changes nothing.
 */
export function followAfterMove(following: boolean, lastTop: number, now: ScrollPosition): boolean {
  const distance = distanceToEnd(now);
  if (now.top < lastTop) {
    return distance <= AT_END;
  }
  if (now.top > lastTop && distance <= NEAR_END) {
    return true;
  }
  return following;
}

/** The scroller of the document. */
export const pageScroller: LogScroller = {
  position() {
    const page = document.documentElement;
    return { top: page.scrollTop, viewport: page.clientHeight, content: page.scrollHeight };
  },
  toEnd(smooth) {
    const page = document.documentElement;
    const reduce =
      typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    // jsdom has no scrollTo on an element.
    if (smooth && !reduce && typeof page.scrollTo === "function") {
      page.scrollTo({ top: page.scrollHeight, behavior: "smooth" });
    } else {
      page.scrollTop = page.scrollHeight;
    }
  },
  listen(onScroll, onResize) {
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onResize);
    return () => {
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onResize);
    };
  },
};

/**
 * Keeps the log at its end while the reply grows. The state tells the page
 * whether the log follows; the refs are read at once, ahead of the state.
 * It does nothing until the conversation has a message.
 */
export function useFollowEnd(
  scroller: LogScroller,
  /** False while the conversation has no message. The page then scrolls as any other page. */
  active: boolean,
  /** Called on a scroll that leaves the log following, before the state changes. It must be stable. */
  onFollow: () => void,
): {
  readonly following: boolean;
  /** Goes to the end if the log follows. Call it after the content changes. */
  readonly keepAtEnd: () => void;
  /** Goes to the end and follows from there. */
  readonly goToEnd: (smooth: boolean) => void;
} {
  const [following, setFollowing] = useState(true);
  // The refs are ahead of the state: a frame of the reply can come between a scroll and its event.
  const wanted = useRef(true);
  const lastTop = useRef(0);

  const read = useCallback((): void => {
    const now = scroller.position();
    wanted.current = followAfterMove(wanted.current, lastTop.current, now);
    lastTop.current = now.top;
  }, [scroller]);

  const toEnd = useCallback(
    (smooth: boolean): void => {
      scroller.toEnd(smooth);
      lastTop.current = scroller.position().top;
    },
    [scroller],
  );

  // It sets no state: a move of the reader also fires the scroll event, which does.
  const keepAtEnd = useCallback((): void => {
    read();
    if (wanted.current) {
      toEnd(false);
    }
  }, [read, toEnd]);

  const goToEnd = useCallback(
    (smooth: boolean): void => {
      wanted.current = true;
      setFollowing(true);
      toEnd(smooth);
    },
    [toEnd],
  );

  useEffect(() => {
    if (!active) {
      return;
    }
    return scroller.listen(() => {
      read();
      if (wanted.current) {
        onFollow();
      }
      setFollowing(wanted.current);
    }, keepAtEnd);
  }, [scroller, active, read, keepAtEnd, onFollow]);
  return { following, keepAtEnd, goToEnd };
}
