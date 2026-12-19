// Whether a reply streams in this window. The chat page holds the state while
// it reads a reply, and the pass lights its pilot light from it. The daemon
// has no signal for requests in flight through the gateway, so the request
// of another client does not show here.

import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";

interface Generating {
  readonly generating: boolean;
  /** Counts one more holder. Returns the function that lets go of it, once. */
  readonly hold: () => () => void;
}

const noop = (): void => {};

// A component outside the provider holds nothing. This keeps a page easy to
// render in a test.
const GeneratingContext = createContext<Generating>({ generating: false, hold: () => noop });

/** Holds whether a reply streams in this window. */
export function GeneratingProvider({ children }: { readonly children: ReactNode }) {
  const [count, setCount] = useState(0);
  const hold = useCallback((): (() => void) => {
    setCount((value) => value + 1);
    let held = true;
    return () => {
      if (held) {
        held = false;
        setCount((value) => value - 1);
      }
    };
  }, []);
  const value = useMemo<Generating>(() => ({ generating: count > 0, hold }), [count, hold]);
  return <GeneratingContext.Provider value={value}>{children}</GeneratingContext.Provider>;
}

/** True while a component of this window holds the generating state. */
export function useGenerating(): boolean {
  return useContext(GeneratingContext).generating;
}

/** Holds the generating state while `active` is true. It lets go when the component leaves. */
export function useHoldGenerating(active: boolean): void {
  const { hold } = useContext(GeneratingContext);
  useEffect(() => (active ? hold() : undefined), [active, hold]);
}
