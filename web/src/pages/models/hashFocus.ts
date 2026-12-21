import { useEffect } from "react";

/** Reports whether the person asks for less motion. jsdom has no matchMedia, so the answer is no there. */
function prefersReducedMotion(): boolean {
  return typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

/**
 * On mount, when the address holds the hash of the section, scrolls the
 * section into view and moves the focus to its heading. A link such as
 * `/models#folders` then lands on the control, not above it. The motion
 * stops when the person asks for less motion.
 */
export function useHashFocus(id: string): void {
  useEffect(() => {
    if (window.location.hash !== `#${id}`) {
      return;
    }
    const section = document.getElementById(id);
    const heading = section?.querySelector("h2");
    if (!section || !heading) {
      return;
    }
    heading.tabIndex = -1;
    // jsdom has no scrollIntoView. A browser that lacks it skips the scroll.
    if (typeof section.scrollIntoView === "function") {
      section.scrollIntoView({ block: "start", behavior: prefersReducedMotion() ? "auto" : "smooth" });
    }
    heading.focus({ preventScroll: true });
  }, [id]);
}
