// Lints invented text with the real configuration. It proves the rule that
// refuses a path of the control API in a page: a page names a route by its
// operation ID (D1603).

import { ESLint } from "eslint";
import { describe, expect, it } from "vitest";

const RULE = "no-restricted-syntax";
const LIMIT_MS = 30_000;

/** Returns the lines of the errors of the rule for the text, as if the text were the file. */
async function ruleLines(filePath: string, code: string): Promise<number[]> {
  const eslint = new ESLint();
  const [result] = await eslint.lintText(code, { filePath });
  return (result?.messages ?? []).filter((message) => message.ruleId === RULE).map((message) => message.line);
}

describe("the rule that refuses a path of the control API in a page", () => {
  it("refuses a path as text on each line of a page", async () => {
    const code = ['c.request("GET", "/meta");', 'const a = "/api/v1/meta";', "const b = `/api/v1/${x}`;"].join("\n");
    expect(await ruleLines("src/pages/x.ts", code)).toEqual([1, 2, 3]);
  }, LIMIT_MS);

  it("accepts a call by operation ID", async () => {
    expect(await ruleLines("src/pages/x.ts", 'c.call("meta");')).toEqual([]);
  }, LIMIT_MS);

  it.each(["src/api/x.ts", "src/pages/x.test.ts"])("leaves out %s", async (filePath) => {
    expect(await ruleLines(filePath, 'c.request("GET", "/api/v1/meta");')).toEqual([]);
  }, LIMIT_MS);
});
