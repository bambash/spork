// The page life of the workbench and its event stream. A browser allows six
// HTTP/1.1 connections to one origin, for all its tabs together, and each
// open page holds one for its stream. A page that the browser keeps for the
// back button, or a tab hidden for a while, gives its connection back, so the
// pages that the person sees can reach the daemon.

import type { EventStream } from "./events";

/** A tab hidden for this long pauses its stream, in milliseconds. A quick switch of tabs keeps it. */
export const HIDDEN_CLOSE_MS = 30_000;

/** The window as this file uses it. */
export type PageWindow = Pick<EventTarget, "addEventListener" | "removeEventListener">;

/** The document as this file uses it. */
export interface PageDocument extends Pick<EventTarget, "addEventListener" | "removeEventListener"> {
  readonly visibilityState: DocumentVisibilityState;
}

/**
 * Pauses the stream on pagehide, and after the document has been hidden for
 * hiddenMs. Resumes it on pageshow, and when the document shows. A page that
 * loads hidden starts the wait at once. Returns the removal of the listeners.
 */
export function followPage(
  stream: Pick<EventStream, "pause" | "resume">,
  page: PageWindow,
  doc: PageDocument,
  hiddenMs: number = HIDDEN_CLOSE_MS,
): () => void {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const onPageHide = (): void => {
    clearTimeout(timer);
    stream.pause();
  };
  const onPageShow = (): void => {
    clearTimeout(timer);
    stream.resume();
  };
  const onVisibility = (): void => {
    clearTimeout(timer);
    if (doc.visibilityState === "hidden") {
      timer = setTimeout(() => stream.pause(), hiddenMs);
    } else {
      stream.resume();
    }
  };
  page.addEventListener("pagehide", onPageHide);
  page.addEventListener("pageshow", onPageShow);
  doc.addEventListener("visibilitychange", onVisibility);
  // No event tells of a page that loads hidden, so the wait starts here.
  if (doc.visibilityState === "hidden") {
    timer = setTimeout(() => stream.pause(), hiddenMs);
  }
  return () => {
    clearTimeout(timer);
    page.removeEventListener("pagehide", onPageHide);
    page.removeEventListener("pageshow", onPageShow);
    doc.removeEventListener("visibilitychange", onVisibility);
  };
}
