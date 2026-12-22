import { describe, expect, test } from "vitest";

import chatCss from "./Chat.module.css?raw";
import conversationCss from "./ConversationView.module.css?raw";
import exchangeCss from "./ExchangeView.module.css?raw";

// jsdom does not lay out a page, so these tests read the rules as text. The
// browser check is a manual step (the pull request says which).

function withoutComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, "");
}

/** The declarations of the first rule whose selector is exactly `selector`. */
function ruleOf(css: string, selector: string): string {
  const text = withoutComments(css);
  const start = text.indexOf(`${selector} {`);
  if (start === -1) {
    throw new Error(`no rule for ${selector}`);
  }
  const open = text.indexOf("{", start);
  const close = text.indexOf("}", open);
  return text.slice(open + 1, close);
}

describe("chat layout style sheets", () => {
  test("the message box sticks to the bottom of the window", () => {
    const dock = ruleOf(conversationCss, ".dock");
    expect(dock).toMatch(/position:\s*sticky;/);
    expect(dock).toMatch(/bottom:\s*0;/);
  });

  test("the conversation fills the window, and the box keeps its place with a short log", () => {
    const conversation = ruleOf(conversationCss, ".conversation");
    expect(conversation).toMatch(/flex:\s*1 0 auto;/);
    expect(conversation).not.toMatch(/min-height/);
    expect(conversation).not.toMatch(/100dvh/);
    expect(ruleOf(conversationCss, ".conversation[data-empty] .dock")).toMatch(/margin-top:\s*0;/);
  });

  test("the frame of the page passes its height down", () => {
    const frame = ruleOf(chatCss, "main:has(.page)");
    expect(frame).toMatch(/display:\s*flex;/);
    expect(frame).toMatch(/flex-direction:\s*column;/);
    const root = ruleOf(chatCss, "main:has(.page) > div:has(.page)");
    expect(root).toMatch(/flex:\s*1 0 auto;/);
    expect(root).toMatch(/grid-template-rows:\s*auto 1fr;/);
  });

  test("a long list does not make the page higher", () => {
    const side = ruleOf(chatCss, ".side");
    expect(side).toMatch(/contain:\s*size;/);
    expect(side).toMatch(/height:\s*min\(calc\(100%/);
    expect(side).not.toMatch(/max-height/);
  });

  test("the actions show on focus, and always on a touch screen", () => {
    const text = withoutComments(exchangeCss);
    expect(text).toMatch(/\.actions:focus-within\s*,?[^{]*\{/);
    expect(text).toMatch(/@media \(hover: none\)\s*\{\s*\.actions\s*\{\s*opacity:\s*1;/);
  });
});
