import { describe, expect, test } from "vitest";

import { linuxTable, table, translate, type Entry, type StringKey } from "./index";

const entries = Object.entries(table) as [StringKey, Entry][];
const flavoured = entries.filter(
  (entry): entry is [StringKey, Exclude<Entry, string>] => typeof entry[1] !== "string",
);

/** Every form of an entry that a user can read. */
function forms(entry: Entry): string[] {
  return typeof entry === "string" ? [entry] : [entry.flavoured, entry.literal];
}

/** The string a user reads with plain speech on. */
function literalOf(entry: Entry): string {
  return typeof entry === "string" ? entry : entry.literal;
}

// Words that belong to the kitchen. "Serve", "recipe" and "prep" are not in
// the list: they are the literal terms (docs/brand.md section 2).
const kitchenWords =
  /\b(kitchen|pantry|menu|stoves?|ovens?|chef|cook(s|ed|ing)?|taste|receipts?|dish(es)?|deliver(y|ies)|order up|86'd|table talk|front of house|house rules|mise en place|inspect(ed|ion)?|the line|the pass|plate|tickets?|linen|cast iron)\b/i;

describe("the string table", () => {
  test("has flavoured strings to check", () => {
    expect(flavoured.length).toBeGreaterThan(10);
  });

  test.each(flavoured)("%s has a literal twin", (_key, entry) => {
    expect(entry.flavoured.trim()).not.toBe("");
    expect(entry.literal.trim()).not.toBe("");
    expect(entry.literal).not.toBe(entry.flavoured);
  });

  test.each(flavoured)("%s keeps the same values in both forms", (_key, entry) => {
    const marks = (text: string): string[] => [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1] ?? "").sort();
    expect(marks(entry.literal)).toEqual(marks(entry.flavoured));
  });

  test.each(entries)("%s is clean", (_key, entry) => {
    for (const text of forms(entry)) {
      expect(text).not.toBe("");
      expect(text).toBe(text.trim());
      expect(text).not.toMatch(/ {2}/);
      // docs/brand.md section 2: no exclamation marks, no emoji.
      expect(text).not.toContain("!");
      expect(text).not.toMatch(/\p{Extended_Pictographic}/u);
    }
  });

  test.each(entries)("%s has no kitchen word in plain speech", (_key, entry) => {
    expect(literalOf(entry)).not.toMatch(kitchenWords);
  });

  test("keeps the labels of controls literal", () => {
    // The two themes have names. Everything else a control says is a plain word.
    const named = new Set<StringKey>(["prefs.theme.linen", "prefs.theme.castIron"]);
    for (const [key, entry] of entries) {
      const labelsAControl = /^(nav|action|prefs|rail\.(label|open)|shell|button|field)\./.test(key);
      if (labelsAControl && !named.has(key)) {
        expect(typeof entry, key).toBe("string");
      }
    }
  });

  test("keeps errors, failed pages, missing readings and the kinds of memory literal", () => {
    const checked: StringKey[] = [];
    for (const [key, entry] of entries) {
      if (
        /^(notfound|pagefail|appfail|notice|field|reading|plate\.fill)\./.test(key) ||
        /\.(error|over\w*|\w+Partial|\w+AtMost)$/.test(key)
      ) {
        checked.push(key);
        expect(typeof entry, key).toBe("string");
        expect(literalOf(entry), key).not.toMatch(kitchenWords);
      }
    }
    // The patterns above still find the strings they are written for.
    expect(checked).toEqual(
      expect.arrayContaining([
        "pagefail.title",
        "appfail.title",
        "appfail.body",
        "reading.none",
        "plate.over",
        "plate.overAtLeast",
        "plate.usedPartial",
        "plate.freeAtMost",
        "plate.fill.reserved",
        "plate.fill.locked",
        "plate.fill.other",
      ]),
    );
  });

  test("names the three kinds of memory that a fill can mean", () => {
    expect([
      table["plate.fill.reserved"],
      table["plate.fill.locked"],
      table["plate.fill.other"],
    ]).toEqual(["reserved", "locked", "held by another program"]);
  });

  test("keeps a unit beside its number: the space between them does not break", () => {
    expect(table["amount.unit"]).toBe("{amount}\u00a0{unit}");
    expect(translate("amount.unit", false, { amount: "19.6", unit: table["unit.gb"] })).toBe(
      "19.6\u00a0GB",
    );
  });

  test("puts no unit of its own into a sentence about amounts", () => {
    // Each number arrives with its unit (docs/brand.md section 2, rule 3), so
    // a sentence that added one would say it twice.
    for (const key of [
      "plate.used",
      "plate.usedPartial",
      "plate.over",
      "plate.overAtLeast",
      "meter.value",
    ] as const) {
      expect(table[key], key).not.toMatch(/\{unit\}|\b[MG]B\b/);
    }
  });

  test("gives the navigation its ten literal labels", () => {
    const labels = [
      "home",
      "chat",
      "models",
      "discover",
      "engines",
      "doctor",
      "bench",
      "usage",
      "integrations",
      "settings",
    ].map((id) => table[`nav.${id}` as StringKey]);
    expect(labels).toEqual([
      "Home",
      "Chat",
      "Models",
      "Discover",
      "Engines",
      "Doctor",
      "Bench",
      "Usage",
      "Integrations",
      "Settings",
    ]);
  });

  test("names the empty pass as the brand brief does", () => {
    expect(table["pass.empty"]).toEqual({
      flavoured: "The kitchen is closed",
      literal: "Nothing is loaded",
    });
  });
});

describe("translate", () => {
  test("returns a literal entry in both speech modes", () => {
    expect(translate("nav.home", false)).toBe("Home");
    expect(translate("nav.home", true)).toBe("Home");
  });

  test("returns the flavoured string, or its twin with plain speech", () => {
    expect(translate("pass.empty", false)).toBe("The kitchen is closed");
    expect(translate("pass.empty", true)).toBe("Nothing is loaded");
  });

  test("fills in the values", () => {
    expect(translate("plate.used", false, { used: "19.6 GB", limit: "96 GB" })).toBe(
      "19.6 GB of 96 GB used",
    );
    expect(translate("ticket.number", false, { number: 14 })).toBe("No. 14");
  });

  test("fills in the values of a flavoured string in both forms", () => {
    expect(translate("grade.date", false, { date: "March 14, 2026" })).toBe(
      "Inspected March 14, 2026",
    );
    expect(translate("grade.date", true, { date: "March 14, 2026" })).toBe("Checked March 14, 2026");
  });

  test("leaves a mark without a value in place", () => {
    expect(translate("grade.letter", false, {})).toBe("Grade {grade}");
    expect(translate("grade.letter", false)).toBe("Grade {grade}");
  });

  test("keeps the fit words of the Serve page literal, each with the marks its caller fills", () => {
    // A fit is a status line of the engine's memory: one plain string in both modes (docs/brand.md section 2).
    // Each mark names a value that the page passes; a mark the page does not pass, or a value it does not
    // fill, would show a raw mark or drop a number.
    const takes: Readonly<Record<string, readonly string[]>> = {
      "serve.fit.line.streams": ["size"],
      "serve.fit.line.room": ["tokens"],
      "serve.fit.step.shorter_context": ["tokens"],
      "serve.fit.trail.sum": ["sum", "capacity"],
      "serve.fit.trail.tightAbove": ["size"],
      "serve.fit.trail.context": ["tokens"],
      "serve.fit.trail.largest": ["type", "tokens"],
      "serve.fit.trail.largestNone": ["type"],
      "serve.fit.trail.termSource": ["term", "source"],
    };
    const fit = entries.filter(([key]) => key.startsWith("serve.fit."));
    expect(fit.length).toBeGreaterThan(100);
    for (const [key, entry] of fit) {
      expect(typeof entry, `${key} is literal`).toBe("string");
      const text = entry as string;
      const marks = [...text.matchAll(/\{(\w+)\}/g)].map((match) => match[1] ?? "").sort();
      expect(marks, key).toEqual([...(takes[key] ?? [])].sort());
      expect(translate(key, true), key).toBe(text);
      expect(translate(key, false), key).toBe(text);
    }
  });
});

// The words that name a fact of Windows. A Linux word must not hold them.
const windowsFact = /\bWindows\b|page file|\bdrive\b/i;

// The keys whose Windows words need no Linux word: either the daemon never sends the
// fact on Linux, or it sends the fact only under WSL2, where the Windows drive is the
// fact itself and the Windows words are right. Each one has its reason.
const windowsOnly: Readonly<Record<string, string>> = {
  "serve.fit.reason.page_file_below_share": "the fit of Linux has no page file limit, so the reason is never sent",
  "serve.fit.step.larger_page_file": "the step for a page file is never sent on Linux; Linux sends the step for free RAM",
  "bench.system.windows": "the name of the system that a run records, which is Windows on every daemon",
  "models.unlisted.redirect": "a junction or a cloud drive item is a Windows fact; Linux never sends the reason redirect",
  "models.slowFolder.line": "sent only under WSL2, where a model folder on a Windows drive is the fact",
  "models.slowFolder.title": "sent only under WSL2, where a model folder on a Windows drive is the fact",
  "models.slowFolder.body": "sent only under WSL2, where a model folder on a Windows drive is the fact",
};

describe("the Linux words", () => {
  test("name no Windows fact", () => {
    for (const [key, text] of Object.entries(linuxTable)) {
      expect(text, key).not.toMatch(windowsFact);
    }
  });

  test("replace every entry of the table that names a Windows fact, or have an exception", () => {
    for (const [key, entry] of entries) {
      if (!forms(entry).some((text) => windowsFact.test(text))) {
        continue;
      }
      if (key in windowsOnly) {
        expect(linuxTable[key], key).toBeUndefined();
        continue;
      }
      expect(linuxTable[key], key).toBeDefined();
    }
  });

  test("the exceptions are keys of the table, each with its reason", () => {
    for (const [key, reason] of Object.entries(windowsOnly)) {
      expect(table, key).toHaveProperty([key]);
      expect(reason.trim(), key).not.toBe("");
    }
  });

  test.each(Object.entries(linuxTable))("%s has a Linux word with the same marks, in clean text", (key, text) => {
    const entry = table[key as StringKey];
    expect(typeof entry, key).toBe("string");
    const marks = (value: string): string[] => [...value.matchAll(/\{(\w+)\}/g)].map((m) => m[1] ?? "").sort();
    expect(marks(text), key).toEqual(marks(entry as string));
    expect(text, key).toBe(text.trim());
    expect(text, key).not.toContain("!");
    expect(text, key).not.toMatch(/ {2}/);
  });

  test("translate picks the Linux word only on Linux", () => {
    expect(translate("machine.ram", false)).toBe("Windows RAM");
    expect(translate("machine.ram", false, undefined, false)).toBe("Windows RAM");
    expect(translate("machine.ram", false, undefined, true)).toBe("RAM");
    expect(translate("nav.home", false, undefined, true)).toBe("Home");
  });

  test("a Linux word still fills its marks, and plain speech gives the twin of a key without one", () => {
    expect(translate("prep.blocker.prep_ram_low", false, { available: "1 GB", need: "8 GB" }, true)).toBe(
      "The system has 1 GB of free memory. Prep needs 8 GB.",
    );
    expect(translate("pass.empty", true, undefined, true)).toBe("Nothing is loaded");
  });

  test("the reason for an unmeasured memory split has its own Linux word", () => {
    // Its Windows words name no Windows fact, so the rule above does not ask for a Linux word.
    const key = "serve.fit.reason.split_untested";
    expect(translate(key, false, undefined, true)).toBe(
      "Spork has not measured how much RAM the driver locks on this machine, so it cannot check the locked RAM.",
    );
    expect(translate(key, false)).toBe(table[key]);
    expect(translate(key, false, undefined, true)).not.toBe(table[key]);
  });
});
