// The favorite models of this browser. The list holds model IDs only: no name,
// no path and no text of a person. It lives in local storage, so it stays on
// this browser and this address.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";

/** The key of the list in local storage. */
export const FAVORITES_KEY = "spork.favorites";

/** The most IDs that the list keeps. The newest favorite stays when the list is full. */
export const FAVORITES_MAX = 512;

/** Reads the list. A value that cannot be read, or is not a list of strings, is an empty list. Never throws. */
export function readFavorites(): string[] {
  try {
    const raw = window.localStorage.getItem(FAVORITES_KEY);
    if (raw === null) {
      return [];
    }
    const value: unknown = JSON.parse(raw);
    if (!Array.isArray(value) || !value.every((item) => typeof item === "string")) {
      return [];
    }
    return value.slice(-FAVORITES_MAX);
  } catch {
    return [];
  }
}

/**
 * Returns the list with the ID added or removed. When the list of the known
 * models is given, an ID of a model that no longer exists is dropped.
 */
export function toggledFavorites(ids: readonly string[], id: string, known: readonly string[] | undefined): string[] {
  const isKnown = (item: string): boolean => known === undefined || known.includes(item);
  const next = ids.includes(id) ? ids.filter((item) => item !== id) : [...ids, id];
  return next.filter(isKnown).slice(-FAVORITES_MAX);
}

/** Writes the list. A storage that refuses the write keeps the list in memory only. */
function writeFavorites(ids: readonly string[]): void {
  try {
    window.localStorage.setItem(FAVORITES_KEY, JSON.stringify(ids));
  } catch {
    // The storage is full or closed: the list still works until the page closes.
  }
}

/**
 * The favorites of this browser: the set of IDs, and a toggle. The list lives in memory
 * and is written after each change, so a storage that refuses a write still keeps the
 * change for this page. A storage event from another tab replaces the list.
 */
export function useFavorites(known?: readonly string[]): {
  readonly ids: ReadonlySet<string>;
  readonly toggle: (id: string) => void;
} {
  const [list, setListState] = useState<string[]>(readFavorites);
  // The newest list, read by toggle. A second press in the same moment must see the first one.
  const current = useRef(list);
  const setList = useCallback((next: string[]): void => {
    current.current = next;
    setListState(next);
  }, []);

  useEffect(() => {
    const onStorage = (event: StorageEvent): void => {
      if (event.key === FAVORITES_KEY || event.key === null) {
        setList(readFavorites());
      }
    };
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, [setList]);

  const toggle = useCallback(
    (id: string): void => {
      const next = toggledFavorites(current.current, id, known);
      writeFavorites(next);
      setList(next);
    },
    [known, setList],
  );

  const ids = useMemo(() => new Set(list), [list]);
  return { ids, toggle };
}
