// Whether the window has room for the list beside the conversation. It follows
// the same idea as the rail: the window is wide when the query matches.

import { useSyncExternalStore } from "react";

/** The window width from which the list stands beside the conversation: the rail, the list, and about 36rem for the page. */
export const LIST_QUERY = "(min-width: 72rem)";

// Subscribes to the change of the breakpoint. Without matchMedia the window counts as wide.
function subscribe(listener: () => void): () => void {
  if (typeof window.matchMedia !== "function") {
    return () => undefined;
  }
  const query = window.matchMedia(LIST_QUERY);
  query.addEventListener("change", listener);
  return () => query.removeEventListener("change", listener);
}

function isWide(): boolean {
  return typeof window.matchMedia !== "function" || window.matchMedia(LIST_QUERY).matches;
}

/** Reports whether the list has room beside the conversation. */
export function useWide(): boolean {
  return useSyncExternalStore(subscribe, isWide, () => true);
}
