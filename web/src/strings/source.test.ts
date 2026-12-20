import ts from "typescript";
import { describe, expect, test } from "vitest";

import page from "../../index.html?raw";
import { table } from "./table";

// Every component and page, as text. The gallery is left out: it is a
// reference for contributors, and its captions and sample data are written in
// place. Tests and their helpers in src/test are left out too.
const components = import.meta.glob<string>(
  ["../**/*.tsx", "!../**/*.test.tsx", "!../pages/gallery/**", "!../test/**"],
  { query: "?raw", import: "default", eager: true },
);

// Every other module of the product: registries, helpers and hooks. The
// string table itself is left out, and so are generated wire types.
const modules = import.meta.glob<string>(
  [
    "../**/*.ts",
    "!../**/*.test.ts",
    "!../**/*.d.ts",
    "!../pages/gallery/**",
    "!../test/**",
    "!../api/**",
    "!./table.ts",
  ],
  { query: "?raw", import: "default", eager: true },
);

// Every source file that can name a key of the table, the gallery included.
const users = import.meta.glob<string>(
  ["../**/*.{ts,tsx}", "!../**/*.test.{ts,tsx}", "!./table.ts"],
  { query: "?raw", import: "default", eager: true },
);

// The files that the build copies beside the page as they are: the boot
// script and the icon of the tab.
const publicFiles = import.meta.glob<string>("../../public/*", {
  query: "?raw",
  import: "default",
  eager: true,
});

// Every TypeScript source of the product outside the gallery, with the two
// files that set up the dev server and the build.
const sources = import.meta.glob<string>(
  [
    "../**/*.{ts,tsx}",
    "!../**/*.test.{ts,tsx}",
    "!../**/*.d.ts",
    "!../pages/gallery/**",
    "!../test/**",
    "../../vite.config.ts",
    "../../devProxy.ts",
  ],
  { query: "?raw", import: "default", eager: true },
);

// Attributes and props whose value a user reads or hears.
const spoken = new Set([
  "alt",
  "aria-description",
  "aria-label",
  "aria-roledescription",
  "aria-valuetext",
  "caption",
  "detail",
  "error",
  "figure",
  "hint",
  "label",
  "note",
  "number",
  "placeholder",
  "strapline",
  "suffix",
  "summary",
  "text",
  "time",
  "title",
  "unit",
  "unknownText",
]);

const hasLetter = /\p{L}/u;

// Two words or more, the first with a capital: the look of a label or a
// sentence. A name in code has no space. `{}` stands for a value in a
// template.
const readsLikeCopy = /^\p{Lu}\p{Ll}*(?: (?:\p{L}[\p{L}'-]*|\{\}))+[.:?]?$/u;

interface Finding {
  readonly file: string;
  readonly line: number;
  readonly text: string;
}

/** Returns the text of a string or a template, with `{}` for each value in it. */
function textOf(node: ts.StringLiteralLike | ts.TemplateExpression): string {
  if (ts.isTemplateExpression(node)) {
    return node.head.text + node.templateSpans.map((span) => `{}${span.literal.text}`).join("");
  }
  return node.text;
}

/**
 * Returns the strings that an expression can give: the expression itself, or
 * the branches of `?:`, `&&`, `||` and `??`, through any brackets.
 */
function stringsOf(expression: ts.Expression): (ts.StringLiteralLike | ts.TemplateExpression)[] {
  if (ts.isParenthesizedExpression(expression)) {
    return stringsOf(expression.expression);
  }
  if (ts.isConditionalExpression(expression)) {
    return [...stringsOf(expression.whenTrue), ...stringsOf(expression.whenFalse)];
  }
  if (
    ts.isBinaryExpression(expression) &&
    [
      ts.SyntaxKind.AmpersandAmpersandToken,
      ts.SyntaxKind.BarBarToken,
      ts.SyntaxKind.QuestionQuestionToken,
    ].includes(expression.operatorToken.kind)
  ) {
    return [...stringsOf(expression.left), ...stringsOf(expression.right)];
  }
  if (ts.isStringLiteralLike(expression) || ts.isTemplateExpression(expression)) {
    return [expression];
  }
  return [];
}

/** Returns the text in a component that a user would read and that is written in place. */
function hardCodedText(file: string, source: string): Finding[] {
  const tree = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  const found: Finding[] = [];
  const add = (node: ts.Node, text: string): void => {
    const { line } = tree.getLineAndCharacterOfPosition(node.getStart(tree));
    found.push({ file, line: line + 1, text: text.trim() });
  };
  const visit = (node: ts.Node): void => {
    if (ts.isJsxText(node) && hasLetter.test(node.text)) {
      add(node, node.text);
    } else if (ts.isJsxExpression(node) && node.expression && !ts.isJsxAttribute(node.parent)) {
      for (const literal of stringsOf(node.expression)) {
        if (hasLetter.test(textOf(literal))) {
          add(literal, textOf(literal));
        }
      }
    } else if (ts.isJsxAttribute(node) && spoken.has(node.name.getText(tree))) {
      const value = node.initializer;
      const literals =
        value && ts.isStringLiteral(value)
          ? [value]
          : value && ts.isJsxExpression(value) && value.expression
            ? stringsOf(value.expression)
            : [];
      for (const literal of literals) {
        const text = textOf(literal);
        // A key of the string table is not text: the component looks it up.
        if (hasLetter.test(text) && !(text in table)) {
          add(literal, `${node.name.getText(tree)}="${text}"`);
        }
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(tree);
  return found;
}

/**
 * Returns the strings in a module that read like copy, wherever they stand:
 * in a constant, in a list, as an argument. The message of an error that the
 * code throws is for a developer, and it does not count.
 */
function copyInCode(file: string, source: string): Finding[] {
  const kind = file.endsWith(".tsx") ? ts.ScriptKind.TSX : ts.ScriptKind.TS;
  const tree = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true, kind);
  const found: Finding[] = [];
  const visit = (node: ts.Node): void => {
    if (ts.isNewExpression(node) && /Error$/.test(node.expression.getText(tree))) {
      return;
    }
    if (
      (ts.isStringLiteralLike(node) || ts.isTemplateExpression(node)) &&
      !ts.isImportDeclaration(node.parent) &&
      readsLikeCopy.test(textOf(node).trim())
    ) {
      const { line } = tree.getLineAndCharacterOfPosition(node.getStart(tree));
      found.push({ file, line: line + 1, text: textOf(node).trim() });
    }
    ts.forEachChild(node, visit);
  };
  visit(tree);
  return found;
}

// The properties of an object whose value is copy, whatever the object is
// for: an entry of a list of options, or props that are spread into an
// element.
const copyProperties = new Set([
  "alt",
  "aria-description",
  "aria-label",
  "description",
  "hint",
  "label",
  "placeholder",
  "title",
]);

/**
 * Returns the copy that an object holds under a property that carries copy:
 * `{ label: "Light" }`, `{ "aria-label": "Close" }`. One word is enough here,
 * because the name of the property says that a user reads the value. A key
 * of the string table is not copy: the component looks it up.
 */
function copyInObjects(file: string, source: string): Finding[] {
  const kind = file.endsWith(".tsx") ? ts.ScriptKind.TSX : ts.ScriptKind.TS;
  const tree = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true, kind);
  const found: Finding[] = [];
  const visit = (node: ts.Node): void => {
    if (
      ts.isPropertyAssignment(node) &&
      (ts.isIdentifier(node.name) || ts.isStringLiteralLike(node.name)) &&
      copyProperties.has(node.name.text)
    ) {
      for (const literal of stringsOf(node.initializer)) {
        const text = textOf(literal).trim();
        if (hasLetter.test(text) && !(text in table)) {
          const { line } = tree.getLineAndCharacterOfPosition(literal.getStart(tree));
          found.push({ file, line: line + 1, text: `${node.name.text}: "${text}"` });
        }
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(tree);
  return found;
}

function report(found: readonly Finding[]): string[] {
  return found.map((finding) => `${finding.file}:${finding.line} ${finding.text}`);
}

describe("the source of the workbench", () => {
  test("is found", () => {
    const files = Object.keys(components);
    expect(files.length).toBeGreaterThan(30);
    expect(files.some((file) => file.includes("/gallery/"))).toBe(false);
    expect(files.some((file) => file.endsWith(".test.tsx"))).toBe(false);

    const others = Object.keys(modules);
    expect(others.length).toBeGreaterThan(8);
    expect(others.some((file) => file.endsWith("/table.ts"))).toBe(false);
    expect(others.some((file) => file.endsWith(".test.ts"))).toBe(false);
    expect(others.some((file) => file.endsWith("/nav.ts"))).toBe(true);
  });

  test("the scan finds text that is written in place", () => {
    const sample = `
      export function Sample({ open, unit, name }) {
        return (
          <section aria-label="A label in place" title="nav.home" data-kind="fine">
            <p>Text in place</p>
            <p>{"A string in place"}</p>
            <p>{t("a.key")}</p>
            <p>— {unit}</p>
            <p>{open ? "Shown when open" : t("a.key")}</p>
            <p>{open && ("Shown after a test")}</p>
            <p>{name ?? "Shown for no name"}</p>
            <p>{\`Built from \${name} in place\`}</p>
            <p>{\`\${name}\`}</p>
            <Meter unit="GB" note={open ? "A note in place" : undefined} hint={\`Up to \${name}\`} />
            <Ticket number="014" time="3 min" title={open ? "nav.home" : "A title in place"} />
          </section>
        );
      }`;
    expect(hardCodedText("sample.tsx", sample).map((finding) => finding.text)).toEqual([
      'aria-label="A label in place"',
      "Text in place",
      "A string in place",
      "Shown when open",
      "Shown after a test",
      "Shown for no name",
      "Built from {} in place",
      'unit="GB"',
      'note="A note in place"',
      'hint="Up to {}"',
      'time="3 min"',
      'title="A title in place"',
    ]);
  });

  test("takes every string a user reads from the string table", () => {
    const found = Object.entries(components).flatMap(([file, source]) =>
      hardCodedText(file, source),
    );
    expect(report(found)).toEqual([]);
  });

  test("the scan finds copy that a constant or a list holds", () => {
    const sample = `
      import { thing } from "./A module";
      const title = "Not built yet";
      const names = ["nav.home", "sample-chat-12b", "Open the log", "GGUF", "ease-in-out"];
      const key = \`Loaded \${count} models\`;
      const question = "Unload the model?";
      const selector = "input:not([disabled])";
      const name = "Fraunces";
      export function fail() {
        throw new RangeError("The limit is not a number");
      }`;
    expect(copyInCode("sample.ts", sample).map((finding) => finding.text)).toEqual([
      "Not built yet",
      "Open the log",
      "Loaded {} models",
      "Unload the model?",
    ]);
  });

  test("holds no copy in a constant, a list or a helper", () => {
    const found = Object.entries({ ...components, ...modules }).flatMap(([file, source]) =>
      copyInCode(file, source),
    );
    expect(report(found)).toEqual([]);
  });

  test("the scan finds one word of copy under a property that carries copy", () => {
    const sample = `
      interface Option {
        readonly value: string;
        readonly label: "Light" | "Dark";
      }
      const options = [
        { value: "linen", label: "Light" },
        { value: "cast-iron", label: "prefs.theme.castIron" },
        { value: "system", label: dark ? "Dark" : t("prefs.theme.system") },
        { value: "Sample", id: "Main", kind: "Fine", label },
      ];
      const field = {
        placeholder: \`Search \${count} models\`,
        hint: name ?? "optional",
        description: "",
        alt: name,
        title: "nav.home",
      };
      export function Sample({ label }) {
        const named = label ? { role: "img", "aria-label": label } : { "aria-hidden": true };
        return (
          <button {...{ "aria-label": "Close", "data-kind": "Plain" }} {...named}>
            <img {...{ alt: "Mark", 'aria-description': ("Shown") }} />
          </button>
        );
      }`;
    expect(copyInObjects("sample.tsx", sample).map((finding) => finding.text)).toEqual([
      'label: "Light"',
      'label: "Dark"',
      'placeholder: "Search {} models"',
      'hint: "optional"',
      'aria-label: "Close"',
      'alt: "Mark"',
      'aria-description: "Shown"',
    ]);
  });

  test("holds no copy in an object, under a property that carries copy", () => {
    const found = Object.entries({ ...components, ...modules }).flatMap(([file, source]) =>
      copyInObjects(file, source),
    );
    expect(report(found)).toEqual([]);
  });

  test("the scan of objects reads the registries, where such properties hold keys", () => {
    // The scan must look at the files that have these properties, or the
    // test above would pass for nothing.
    const sources = { ...components, ...modules };
    const withKeys = Object.keys(sources).filter((file) =>
      /\b(?:label|title)\s*:\s*"[a-z]+\.[A-Za-z.]+"/.test(sources[file] ?? ""),
    );
    expect(withKeys.some((file) => file.endsWith("/nav.ts"))).toBe(true);
    expect(withKeys.some((file) => file.endsWith("/routes.tsx"))).toBe(true);
  });
});

// An address with a scheme: "https://host/path", "ws://host".
const withScheme = /\b[a-z][a-z0-9+.-]*:\/\/[^\s"'`<>)]*/gi;

// An address that takes the scheme of the page: "//host/path".
const schemeRelative = /(?<![:\w/])\/\/[\w[][^\s"'`<>)]*/g;

/** Returns the addresses in a text that name a host. */
function addressesIn(text: string): string[] {
  return [...text.matchAll(withScheme), ...text.matchAll(schemeRelative)]
    .sort((a, b) => a.index - b.index)
    .map((match) => match[0]);
}

/**
 * Returns the addresses in the strings and the text of a script. A comment
 * loads nothing, so an address in a comment does not count.
 */
function addressesInCode(file: string, source: string): Finding[] {
  const kind = file.endsWith(".tsx")
    ? ts.ScriptKind.TSX
    : file.endsWith(".js")
      ? ts.ScriptKind.JS
      : ts.ScriptKind.TS;
  const tree = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true, kind);
  const found: Finding[] = [];
  const visit = (node: ts.Node): void => {
    const text =
      ts.isStringLiteralLike(node) || ts.isTemplateExpression(node)
        ? textOf(node)
        : ts.isJsxText(node)
          ? node.text
          : null;
    if (text !== null) {
      const { line } = tree.getLineAndCharacterOfPosition(node.getStart(tree));
      for (const address of addressesIn(text)) {
        found.push({ file, line: line + 1, text: address });
      }
    }
    // The parts of a template are read with the template.
    if (!ts.isTemplateExpression(node)) {
      ts.forEachChild(node, visit);
    } else {
      for (const span of node.templateSpans) {
        visit(span.expression);
      }
    }
  };
  visit(tree);
  return found;
}

/** Returns the addresses in a page or a drawing, outside its comments. */
function addressesInMarkup(file: string, source: string): Finding[] {
  // A comment keeps its line breaks, so the lines after it keep their numbers.
  const shown = source.replace(/<!--[\s\S]*?-->/g, (comment) => comment.replace(/[^\n]/g, " "));
  return shown.split("\n").flatMap((text, index) =>
    addressesIn(text).map((address) => ({ file, line: index + 1, text: address })),
  );
}

// The addresses that may stand in a file, each with its reason. Keep the
// list short: every entry is a place where the page could reach another
// machine.
const allowedAddresses: readonly { readonly file: string; readonly address: string; readonly why: string }[] = [
  {
    file: "/public/favicon.svg",
    address: "http://www.w3.org/2000/svg",
    why: "The name of the SVG namespace. A browser needs it to draw the file, and loads nothing from it.",
  },
  {
    file: "/vite.config.ts",
    address: "http://127.0.0.1:8765",
    why: "The daemon on the same machine, where the dev server sends the API. The build does not hold it.",
  },
];

function allowed(finding: Finding): boolean {
  return allowedAddresses.some(
    (entry) => finding.file.endsWith(entry.file) && finding.text === entry.address,
  );
}

describe("the addresses in the page and the source", () => {
  // The workbench loads nothing from another machine at run time: no CDN, no
  // remote font, no analytics. It must work offline (docs/design.md
  // section 8).
  const inCode = [
    ...Object.entries(sources),
    ...Object.entries(publicFiles).filter(([file]) => file.endsWith(".js")),
  ].flatMap(([file, source]) => addressesInCode(file, source));
  const inMarkup = [
    ["/index.html", page] as const,
    ...Object.entries(publicFiles).filter(([file]) => !file.endsWith(".js")),
  ].flatMap(([file, source]) => addressesInMarkup(file, source));

  test("the files are found", () => {
    const files = Object.keys(sources);
    expect(files.length).toBeGreaterThan(50);
    expect(files.some((file) => file.includes("/gallery/"))).toBe(false);
    expect(files.some((file) => /\.test\.tsx?$/.test(file))).toBe(false);
    expect(files.some((file) => file.endsWith("/main.tsx"))).toBe(true);
    expect(files.some((file) => file.endsWith("/table.ts"))).toBe(true);
    expect(files.some((file) => file.endsWith("/vite.config.ts"))).toBe(true);
    expect(files.some((file) => file.endsWith("/devProxy.ts"))).toBe(true);
    expect(Object.keys(publicFiles).map((file) => file.replace(/^.*\//, "")).sort()).toEqual([
      "boot.js",
      "favicon.svg",
    ]);
    expect(page).toContain('<div id="root">');
  });

  test("the scan finds an address in a string, a template and the text of an element", () => {
    const sample = `
      // A comment may name https://example.com/docs: it loads nothing.
      import local from "./local";
      const font = "https://cdn.example.com/font.woff2";
      const api = \`http://\${host}/api\`;
      const script = "//cdn.example.com/app.js";
      const socket = 'ws://example.com/live';
      const path = "/api/v1/models";
      const words = "this // is not an address";
      const pattern = /https?:\\/\\//;
      export const Sample = () => (
        <a href="https://example.com/card">See http://example.org today</a>
      );`;
    expect(addressesInCode("sample.tsx", sample).map((finding) => finding.text)).toEqual([
      "https://cdn.example.com/font.woff2",
      "http://{}/api",
      "//cdn.example.com/app.js",
      "ws://example.com/live",
      "https://example.com/card",
      "http://example.org",
    ]);
  });

  test("the scan finds an address in a page, outside its comments", () => {
    const sample = [
      "<!doctype html>",
      "<!-- The fonts once came from https://fonts.example.com,",
      "     and the script from //cdn.example.com. -->",
      '<link rel="stylesheet" href="https://fonts.example.com/css?family=Sample">',
      '<script src="//cdn.example.com/app.js"></script>',
      '<link rel="icon" href="/favicon.svg">',
      '<img src="/a//b.png" alt="">',
    ].join("\n");
    expect(report(addressesInMarkup("sample.html", sample))).toEqual([
      "sample.html:4 https://fonts.example.com/css?family=Sample",
      "sample.html:5 //cdn.example.com/app.js",
    ]);
  });

  test("the page and the public files name no other machine", () => {
    expect(report(inMarkup.filter((finding) => !allowed(finding)))).toEqual([]);
  });

  test("the source outside the gallery names no other machine", () => {
    expect(report(inCode.filter((finding) => !allowed(finding)))).toEqual([]);
  });

  test.each(allowedAddresses)("the exception for $address in $file is still in use", (entry) => {
    // An exception that nothing needs would let a new address in unseen.
    const used = [...inCode, ...inMarkup].some(
      (finding) => finding.file.endsWith(entry.file) && finding.text === entry.address,
    );
    expect(used, entry.why).toBe(true);
  });
});

describe("the keys of the string table", () => {
  const everything = Object.values(users).join("\n");

  test("are each named by a source file", () => {
    // A key that nothing names is a string that nobody reads. It would still
    // need a twin, a review and a translation.
    const unused = Object.keys(table).filter(
      (key) => !everything.includes(`"${key}"`) && !everything.includes(`'${key}'`),
    );
    expect(unused).toEqual([]);
  });

  test("are the only keys that the source asks for", () => {
    // t("a.key") with a key that the table lacks is a type error. This test
    // covers the keys that a registry holds as plain strings.
    const asked = [...everything.matchAll(/\bt\(\s*"([^"]+)"/g)].map((match) => match[1] ?? "");
    expect(asked.length).toBeGreaterThan(40);
    expect(asked.filter((key) => !(key in table))).toEqual([]);
  });
});
