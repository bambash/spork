// Reads the string table. Components call useT() and never hold their own
// text, so plain speech can replace every flavoured string at once.

import { createContext, useCallback, useContext } from "react";

import { usePrefs } from "../app/prefs";
import { linuxTable, table, type Entry, type StringKey } from "./table";

export { linuxTable, table, type Entry, type Flavoured, type StringKey } from "./table";

/** Values for the `{name}` marks in a string. */
export type StringVars = Readonly<Record<string, string | number>>;

/** A function that returns the string for a key in the current speech mode. */
export type Translate = (key: StringKey, vars?: StringVars) => string;

/**
 * True when the daemon runs on Linux, so a key with a Linux word reads that
 * word. The default keeps one component easy to render in a test.
 */
export const LinuxWordsContext = createContext(false);

/**
 * Returns the string for a key. With plain speech on, a flavoured entry gives
 * its literal twin. On Linux, a key with a Linux word gives that word. A `{name}`
 * mark without a value stays as it is, so a missing value shows in a review.
 */
export function translate(key: StringKey, plain: boolean, vars?: StringVars, linux = false): string {
  const entry: Entry = (linux ? linuxTable[key] : undefined) ?? table[key];
  const text = typeof entry === "string" ? entry : plain ? entry.literal : entry.flavoured;
  if (!vars) {
    return text;
  }
  return text.replace(/\{(\w+)\}/g, (mark, name: string) => {
    const value = vars[name];
    return value === undefined ? mark : String(value);
  });
}

/** Returns the translate function for the current speech mode and system. */
export function useT(): Translate {
  const { plainSpeech } = usePrefs();
  const linux = useContext(LinuxWordsContext);
  return useCallback<Translate>(
    (key, vars) => translate(key, plainSpeech, vars, linux),
    [plainSpeech, linux],
  );
}
