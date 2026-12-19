import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";

import bootSource from "../../public/boot.js?raw";
import {
  PLAIN_SPEECH_KEY,
  PrefsProvider,
  THEME_KEY,
  applyTheme,
  readPlainSpeech,
  readThemeChoice,
  themeChoices,
  usePrefs,
} from "./prefs";

function rootTheme(): string | null {
  return document.documentElement.getAttribute("data-theme");
}

// The colour scheme that the root element carries as a style of its own.
function rootScheme(): string {
  return document.documentElement.style.getPropertyValue("color-scheme");
}

function Probe() {
  const { theme, setTheme, plainSpeech, setPlainSpeech } = usePrefs();
  return (
    <div>
      <output data-testid="theme">{theme}</output>
      <output data-testid="plain">{String(plainSpeech)}</output>
      {themeChoices.map((choice) => (
        <button key={choice} type="button" onClick={() => setTheme(choice)}>
          {choice}
        </button>
      ))}
      <button type="button" onClick={() => setPlainSpeech(!plainSpeech)}>
        toggle
      </button>
    </div>
  );
}

describe("readThemeChoice", () => {
  test("follows the system when nothing is stored", () => {
    expect(readThemeChoice("")).toBe("system");
  });

  test("returns the stored choice", () => {
    window.localStorage.setItem(THEME_KEY, "cast-iron");
    expect(readThemeChoice("")).toBe("cast-iron");
  });

  test("ignores a stored value it does not know", () => {
    window.localStorage.setItem(THEME_KEY, "neon");
    expect(readThemeChoice("")).toBe("system");
  });

  test("lets the address win over the stored choice", () => {
    window.localStorage.setItem(THEME_KEY, "cast-iron");
    expect(readThemeChoice("?theme=linen")).toBe("linen");
    expect(readThemeChoice("?theme=system")).toBe("system");
  });

  test("ignores a theme in the address that it does not know", () => {
    window.localStorage.setItem(THEME_KEY, "linen");
    expect(readThemeChoice("?theme=neon")).toBe("linen");
  });
});

describe("readPlainSpeech", () => {
  test("is off by default", () => {
    expect(readPlainSpeech("")).toBe(false);
  });

  test("returns the stored value", () => {
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    expect(readPlainSpeech("")).toBe(true);
  });

  test("lets the address win in both directions", () => {
    expect(readPlainSpeech("?plain=1")).toBe(true);
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    expect(readPlainSpeech("?plain=0")).toBe(false);
  });
});

describe("applyTheme", () => {
  test("sets the theme on the root element", () => {
    applyTheme("cast-iron");
    expect(rootTheme()).toBe("cast-iron");
    applyTheme("linen");
    expect(rootTheme()).toBe("linen");
  });

  test("removes the attribute for the system theme", () => {
    applyTheme("linen");
    applyTheme("system");
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
  });

  test("gives the root element the colour scheme of the theme", () => {
    applyTheme("cast-iron");
    expect(rootScheme()).toBe("dark");
    applyTheme("linen");
    expect(rootScheme()).toBe("light");
  });

  test("takes the colour scheme away for the system theme, and leaves no empty style", () => {
    applyTheme("cast-iron");
    applyTheme("system");
    expect(rootScheme()).toBe("");
    expect(document.documentElement.hasAttribute("style")).toBe(false);
  });

  test("keeps a style that something else put on the root element", () => {
    // An open dialog stops the page from scrolling with a style of its own.
    document.documentElement.style.overflow = "hidden";
    applyTheme("cast-iron");
    expect(document.documentElement.style.overflow).toBe("hidden");
    applyTheme("system");
    expect(document.documentElement.style.overflow).toBe("hidden");
    expect(rootScheme()).toBe("");
  });
});

describe("PrefsProvider", () => {
  test("starts from the system theme and literal speech off", () => {
    render(
      <PrefsProvider>
        <Probe />
      </PrefsProvider>,
    );
    expect(screen.getByTestId("theme")).toHaveTextContent("system");
    expect(screen.getByTestId("plain")).toHaveTextContent("false");
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
  });

  test("starts from the stored values", () => {
    window.localStorage.setItem(THEME_KEY, "linen");
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    render(
      <PrefsProvider>
        <Probe />
      </PrefsProvider>,
    );
    expect(screen.getByTestId("theme")).toHaveTextContent("linen");
    expect(screen.getByTestId("plain")).toHaveTextContent("true");
    expect(rootTheme()).toBe("linen");
  });

  test("applies and stores a theme, and forgets it for the system theme", async () => {
    const user = userEvent.setup();
    render(
      <PrefsProvider>
        <Probe />
      </PrefsProvider>,
    );
    await user.click(screen.getByRole("button", { name: "cast-iron" }));
    expect(rootTheme()).toBe("cast-iron");
    expect(window.localStorage.getItem(THEME_KEY)).toBe("cast-iron");

    await user.click(screen.getByRole("button", { name: "system" }));
    expect(document.documentElement.hasAttribute("data-theme")).toBe(false);
    expect(window.localStorage.getItem(THEME_KEY)).toBeNull();
  });

  test("stores plain speech", async () => {
    const user = userEvent.setup();
    render(
      <PrefsProvider>
        <Probe />
      </PrefsProvider>,
    );
    await user.click(screen.getByRole("button", { name: "toggle" }));
    expect(screen.getByTestId("plain")).toHaveTextContent("true");
    expect(window.localStorage.getItem(PLAIN_SPEECH_KEY)).toBe("1");

    await user.click(screen.getByRole("button", { name: "toggle" }));
    expect(window.localStorage.getItem(PLAIN_SPEECH_KEY)).toBeNull();
  });

  test("does not store a theme that only the address asked for", () => {
    window.history.replaceState(null, "", "/?theme=cast-iron");
    render(
      <PrefsProvider>
        <Probe />
      </PrefsProvider>,
    );
    expect(rootTheme()).toBe("cast-iron");
    expect(window.localStorage.getItem(THEME_KEY)).toBeNull();
  });

  test("follows a change made in another window", () => {
    render(
      <PrefsProvider>
        <Probe />
      </PrefsProvider>,
    );
    act(() => {
      window.dispatchEvent(new StorageEvent("storage", { key: THEME_KEY, newValue: "linen" }));
      window.dispatchEvent(new StorageEvent("storage", { key: PLAIN_SPEECH_KEY, newValue: "1" }));
    });
    expect(screen.getByTestId("theme")).toHaveTextContent("linen");
    expect(screen.getByTestId("plain")).toHaveTextContent("true");
    expect(rootTheme()).toBe("linen");
  });

  test("goes back to the defaults when another window clears the storage", () => {
    window.localStorage.setItem(THEME_KEY, "cast-iron");
    window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
    render(
      <PrefsProvider>
        <Probe />
      </PrefsProvider>,
    );
    expect(rootTheme()).toBe("cast-iron");

    // A cleared storage sends one event, and it names no key.
    act(() => {
      window.localStorage.clear();
      window.dispatchEvent(new StorageEvent("storage", { key: null }));
    });
    expect(screen.getByTestId("theme")).toHaveTextContent("system");
    expect(screen.getByTestId("plain")).toHaveTextContent("false");
    expect(rootTheme()).toBeNull();
  });

  test("ignores a change of a key that is not its own", () => {
    window.localStorage.setItem(THEME_KEY, "linen");
    render(
      <PrefsProvider>
        <Probe />
      </PrefsProvider>,
    );
    act(() => {
      window.dispatchEvent(new StorageEvent("storage", { key: "other.key", newValue: "x" }));
    });
    expect(screen.getByTestId("theme")).toHaveTextContent("linen");
  });
});

describe("storage that the browser refuses", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  function refuseStorage(): void {
    const refuse = (): never => {
      throw new DOMException("The operation is insecure.", "SecurityError");
    };
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(refuse);
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(refuse);
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(refuse);
  }

  test("gives the defaults, and no error", () => {
    refuseStorage();
    expect(readThemeChoice("")).toBe("system");
    expect(readPlainSpeech("")).toBe(false);
  });

  test("still lets the address pick the theme", () => {
    refuseStorage();
    expect(readThemeChoice("?theme=cast-iron")).toBe("cast-iron");
    expect(readPlainSpeech("?plain=1")).toBe(true);
  });

  test("keeps a choice for this page load, though it cannot store it", async () => {
    refuseStorage();
    const user = userEvent.setup();
    render(
      <PrefsProvider>
        <Probe />
      </PrefsProvider>,
    );
    await user.click(screen.getByRole("button", { name: "cast-iron" }));
    expect(screen.getByTestId("theme")).toHaveTextContent("cast-iron");
    expect(rootTheme()).toBe("cast-iron");

    await user.click(screen.getByRole("button", { name: "toggle" }));
    expect(screen.getByTestId("plain")).toHaveTextContent("true");

    await user.click(screen.getByRole("button", { name: "system" }));
    expect(rootTheme()).toBeNull();
  });
});

describe("the boot script", () => {
  // The script runs before the app, from its own file. It must pick the same
  // theme as the app does, or the page would change theme after the first paint.
  function boot(): void {
    new Function(bootSource)();
  }

  const cases: readonly { name: string; stored: string | null; search: string }[] = [
    { name: "nothing stored", stored: null, search: "" },
    { name: "Linen stored", stored: "linen", search: "" },
    { name: "Cast iron stored", stored: "cast-iron", search: "" },
    { name: "an unknown value stored", stored: "neon", search: "" },
    { name: "the address asks for Cast iron", stored: "linen", search: "?theme=cast-iron" },
    { name: "the address asks for the system theme", stored: "linen", search: "?theme=system" },
    { name: "the address asks for an unknown theme", stored: "cast-iron", search: "?theme=neon" },
  ];

  test.each(cases)("picks the theme of the app: $name", ({ stored, search }) => {
    if (stored !== null) {
      window.localStorage.setItem(THEME_KEY, stored);
    }
    window.history.replaceState(null, "", `/${search}`);

    boot();
    const fromBoot = { theme: rootTheme(), scheme: rootScheme() };

    document.documentElement.removeAttribute("data-theme");
    document.documentElement.removeAttribute("style");
    applyTheme(readThemeChoice());
    expect(fromBoot).toEqual({ theme: rootTheme(), scheme: rootScheme() });
  });

  test.each([
    ["linen", "light"],
    ["cast-iron", "dark"],
  ])("gives the bare canvas the scheme of a stored theme: %s is %s", (stored, scheme) => {
    // The style sheet may arrive after the first paint. The canvas of the
    // browser must have the stored theme before that.
    window.localStorage.setItem(THEME_KEY, stored);
    boot();
    expect(rootScheme()).toBe(scheme);
  });

  test("leaves the canvas to the system when nothing is stored", () => {
    boot();
    expect(rootScheme()).toBe("");
    expect(document.documentElement.hasAttribute("style")).toBe(false);
  });

  test("sets the style through the style object, which no policy refuses", () => {
    expect(bootSource).toContain('.style.setProperty("color-scheme"');
    expect(bootSource).not.toMatch(/setAttribute\(\s*["']style["']/);
    expect(bootSource).not.toMatch(/cssText/);
  });

  test("uses the storage key of the app", () => {
    expect(bootSource).toContain(`"${THEME_KEY}"`);
  });

  test("is a plain script that a browser runs without a build", () => {
    expect(bootSource).not.toMatch(/\b(import|export|require)\b/);
  });
});
