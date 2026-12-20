import { describe, expect, test } from "vitest";

import { engines, programComponents, spork, workbenchComponents } from "./notices";

describe("the notices of the About page", () => {
  test("name the licence of Spork and its copyright holder", () => {
    expect(spork.licence).toBe("MIT");
    expect(spork.copyright).toBe("Copyright (c) 2026 The Spork Authors");
    expect(spork.text).toContain(spork.copyright);
  });

  test("state that Spork is independent", () => {
    expect(spork.statement).toMatch(/^Spork is an independent open-source project\./);
    expect(spork.statement).toContain("NVIDIA");
    expect(spork.statement).toContain("Microsoft");
  });

  test("list the Go modules of the program with the standard library", () => {
    const names = programComponents.map((component) => component.name);
    expect(names).toContain("Go standard library");
    expect(names).toContain("github.com/spf13/cobra");
  });

  test("carry the licence text and the copyright line of every font", () => {
    const fonts = workbenchComponents.filter((component) => component.name.startsWith("@fontsource"));
    expect(fonts.map((font) => font.name)).toEqual([
      "@fontsource-variable/atkinson-hyperlegible-mono",
      "@fontsource-variable/atkinson-hyperlegible-next",
      "@fontsource-variable/fraunces",
    ]);
    for (const font of fonts) {
      expect(font.licence, font.name).toBe("OFL-1.1");
      const text = font.texts.map((licence) => licence.text).join("\n");
      expect(text, font.name).toContain("SIL Open Font License");
      expect(text, font.name).toMatch(/^Copyright /m);
    }
  });

  test("give every component a licence, and a text unless its licence asks for none", () => {
    for (const component of [...programComponents, ...workbenchComponents]) {
      expect(component.licence, component.name).not.toBe("");
      if (component.licence !== "Unlicense") {
        expect(component.texts.length, component.name).toBeGreaterThan(0);
      }
    }
  });

  test("keep each list sorted by name", () => {
    for (const list of [programComponents, workbenchComponents]) {
      const names = list.map((component) => component.name);
      expect(names).toEqual([...names].sort());
    }
  });

  test("name a source and a licence for every engine that Spork installs", () => {
    const installed = engines.filter((engine) => engine.spork === "installs");
    expect(installed.map((engine) => engine.name)).toEqual(["Basalt"]);
    for (const engine of installed) {
      expect(engine.source).toMatch(/^https:\/\//);
      expect(engine.licence).not.toBeNull();
    }
  });
});
