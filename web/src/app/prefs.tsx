// The two preferences the workbench keeps in the browser: the theme and plain
// speech. Both live in local storage until the settings API exists.
//
// public/boot.js applies the stored theme before the first paint. It reads the
// same keys and the same query parameters as this file, and a test holds the
// two together.

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";

/** The theme the user picked. "system" follows the operating system. */
export type ThemeChoice = "system" | "linen" | "cast-iron";

/** Every theme choice, in the order the switch shows them. */
export const themeChoices: readonly ThemeChoice[] = ["system", "linen", "cast-iron"];

/** The local storage key of the theme. No entry means "system". */
export const THEME_KEY = "spork.theme";

/** The local storage key of plain speech. "1" means on. */
export const PLAIN_SPEECH_KEY = "spork.plainSpeech";

/** The preferences and their setters. */
export interface Prefs {
  readonly theme: ThemeChoice;
  readonly setTheme: (choice: ThemeChoice) => void;
  /** When true, every flavoured string shows its literal twin. */
  readonly plainSpeech: boolean;
  readonly setPlainSpeech: (on: boolean) => void;
}

function isThemeChoice(value: string | null): value is ThemeChoice {
  return value === "system" || value === "linen" || value === "cast-iron";
}

// Storage can throw: a browser may refuse it for a privacy mode.
function readStored(key: string): string | null {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeStored(key: string, value: string | null): void {
  try {
    if (value === null) {
      window.localStorage.removeItem(key);
    } else {
      window.localStorage.setItem(key, value);
    }
  } catch {
    // The choice still holds for this page load.
  }
}

/**
 * Returns the theme for this page load. `?theme=` wins over the stored
 * choice, and is not stored: it serves reviews and screenshots.
 */
export function readThemeChoice(search: string = window.location.search): ThemeChoice {
  const fromQuery = new URLSearchParams(search).get("theme");
  if (isThemeChoice(fromQuery)) {
    return fromQuery;
  }
  const stored = readStored(THEME_KEY);
  return isThemeChoice(stored) ? stored : "system";
}

/** Returns plain speech for this page load. `?plain=1` or `?plain=0` wins over the stored value. */
export function readPlainSpeech(search: string = window.location.search): boolean {
  const fromQuery = new URLSearchParams(search).get("plain");
  if (fromQuery === "1" || fromQuery === "0") {
    return fromQuery === "1";
  }
  return readStored(PLAIN_SPEECH_KEY) === "1";
}

/**
 * Puts the theme on the root element. tokens.css reads the attribute.
 *
 * The root element also gets the colour scheme as a style of its own, as
 * public/boot.js sets it before the style sheet arrives. A style on the
 * element wins over the style sheet, so the two must change together.
 */
export function applyTheme(choice: ThemeChoice): void {
  const root = document.documentElement;
  if (choice === "system") {
    root.removeAttribute("data-theme");
    root.style.removeProperty("color-scheme");
    // An empty style attribute is not left behind.
    if (root.getAttribute("style") === "") {
      root.removeAttribute("style");
    }
  } else {
    root.setAttribute("data-theme", choice);
    root.style.setProperty("color-scheme", choice === "linen" ? "light" : "dark");
  }
}

const noop = (): void => {};

// A component outside the provider reads the defaults. This keeps a single
// component easy to render in a test.
const PrefsContext = createContext<Prefs>({
  theme: "system",
  setTheme: noop,
  plainSpeech: false,
  setPlainSpeech: noop,
});

/** Holds the preferences for the app and keeps them in local storage. */
export function PrefsProvider({ children }: { readonly children: ReactNode }) {
  const [theme, setThemeState] = useState<ThemeChoice>(() => readThemeChoice());
  const [plainSpeech, setPlainSpeechState] = useState<boolean>(() => readPlainSpeech());

  useEffect(() => {
    applyTheme(theme);
  }, [theme]);

  // Another window of the workbench may change a preference.
  useEffect(() => {
    const onStorage = (event: StorageEvent): void => {
      if (event.key === THEME_KEY) {
        setThemeState(isThemeChoice(event.newValue) ? event.newValue : "system");
      } else if (event.key === PLAIN_SPEECH_KEY) {
        setPlainSpeechState(event.newValue === "1");
      } else if (event.key === null) {
        // The other window cleared the storage: both preferences are gone.
        setThemeState("system");
        setPlainSpeechState(false);
      }
    };
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, []);

  const setTheme = useCallback((choice: ThemeChoice): void => {
    setThemeState(choice);
    writeStored(THEME_KEY, choice === "system" ? null : choice);
  }, []);

  const setPlainSpeech = useCallback((on: boolean): void => {
    setPlainSpeechState(on);
    writeStored(PLAIN_SPEECH_KEY, on ? "1" : null);
  }, []);

  const value = useMemo<Prefs>(
    () => ({ theme, setTheme, plainSpeech, setPlainSpeech }),
    [theme, setTheme, plainSpeech, setPlainSpeech],
  );

  return <PrefsContext.Provider value={value}>{children}</PrefsContext.Provider>;
}

/** Returns the preferences. Outside a provider it returns the defaults. */
export function usePrefs(): Prefs {
  return useContext(PrefsContext);
}
