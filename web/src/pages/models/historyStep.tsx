// Whether the address of now was reached with Back or Forward. A view that moves the focus for an address asks this first.

import { createContext, useContext, useEffect, useRef, type ReactNode, type RefObject } from "react";

const HistoryStepContext = createContext<RefObject<boolean>>({ current: false });

/** Watches how the address changes. It sits above the pages, so it sees the step that mounts one. */
export function HistoryStepProvider({ children }: { readonly children: ReactNode }) {
  const step = useRef(false);
  useEffect(() => {
    const addressOf = (): string => window.location.pathname + window.location.search;
    let address = addressOf();
    // The browser also sends popstate for a link to a part of the same page. Only a new address counts.
    const watch = (event: Event): void => {
      const next = addressOf();
      if (next !== address) {
        address = next;
        step.current = event.type === "popstate";
      }
    };
    // The router sends pushState and replaceState on the window. Capture: this must run before the router renders the page.
    const names = ["popstate", "pushState", "replaceState"] as const;
    for (const name of names) {
      window.addEventListener(name, watch, true);
    }
    return () => {
      for (const name of names) {
        window.removeEventListener(name, watch, true);
      }
    };
  }, []);
  return <HistoryStepContext.Provider value={step}>{children}</HistoryStepContext.Provider>;
}

/** Returns a ref that is true while the page shows an address reached with Back or Forward. Read it in an effect, not in a render. */
export function useHistoryStep(): RefObject<boolean> {
  return useContext(HistoryStepContext);
}
