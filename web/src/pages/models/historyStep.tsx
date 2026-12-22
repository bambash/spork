// Whether the address of now was reached with Back or Forward. A view that moves the focus for an address asks this first.

import { createContext, useContext, useEffect, useState, type ReactNode } from "react";

/** True while the page shows an address reached with Back or Forward. */
export interface HistoryStep {
  readonly current: boolean;
}

const HistoryStepContext = createContext<HistoryStep>({ current: false });

const addressOf = (): string => window.location.pathname + window.location.search;

/** Watches how the address changes. It sits above the pages, so it sees the step that mounts one. */
export function HistoryStepProvider({ children }: { readonly children: ReactNode }) {
  const [mark] = useState(() => {
    // The address that the app set last. It is null after a step: the app did not set the address of now.
    let own: string | null = addressOf();
    // The address of the last change that the mark handled.
    let last = own;
    return {
      // The app sets the address with a call that the router reports at once. A replaceState to the address
      // of a step is not a new change, so it does not make the step an app change again. Two entries of the
      // history with the same address, one after the other, are not told apart. A replaceState to the same
      // address that runs before the late popstate listener is not told apart either.
      wrote: (): void => {
        const address = addressOf();
        if (own === null && address === last) {
          return;
        }
        own = address;
        last = address;
      },
      // The browser also sends popstate for a link to a part of the same page. Only a new address counts.
      stepped: (): void => {
        const address = addressOf();
        if (own !== address) {
          own = null;
          last = address;
        }
      },
      // A browser can run the router's popstate listener, the render and the effects of the page before `stepped`.
      // So the answer compares the address of now with the one the app set, and does not wait for popstate.
      step: {
        get current(): boolean {
          return own !== addressOf();
        },
      },
    };
  });
  useEffect(() => {
    // The router sends pushState and replaceState on the window inside the call that sets the address. No render comes between.
    window.addEventListener("pushState", mark.wrote);
    window.addEventListener("replaceState", mark.wrote);
    window.addEventListener("popstate", mark.stepped);
    return () => {
      window.removeEventListener("pushState", mark.wrote);
      window.removeEventListener("replaceState", mark.wrote);
      window.removeEventListener("popstate", mark.stepped);
    };
  }, [mark]);
  return <HistoryStepContext.Provider value={mark.step}>{children}</HistoryStepContext.Provider>;
}

/** Returns the mark of the history step. Read `current` in an effect, not in a render. */
export function useHistoryStep(): HistoryStep {
  return useContext(HistoryStepContext);
}
