import { describe, expect, test } from "vitest";

import pageCss from "../../shell/Page.module.css?raw";
import textAreaCss from "../../ui/TextArea.module.css?raw";
import boxPanelCss from "./BoxPanel.module.css?raw";
import chatCss from "./Chat.module.css?raw";
import conversationCss from "./ConversationView.module.css?raw";
import exchangeCss from "./ExchangeView.module.css?raw";
import messageBoxCss from "./MessageBox.module.css?raw";
import modelChoiceCss from "./ModelChoice.module.css?raw";
import settingsPanelCss from "./SettingsPanel.module.css?raw";

// jsdom does not lay out a page, so these tests read the rules as text. The
// browser check is a manual step (the pull request says which).

function withoutComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, "");
}

/** The text of a style sheet with the blocks of media queries taken out, so a rule inside one is not found. */
function topLevel(css: string): string {
  let text = withoutComments(css);
  let start = text.indexOf("@media");
  while (start !== -1) {
    const end = blockEnd(text, text.indexOf("{", start));
    text = text.slice(0, start) + text.slice(end + 1);
    start = text.indexOf("@media");
  }
  return text;
}

/** The text inside the block of the media query with this condition. */
function mediaOf(css: string, condition: string): string {
  const text = withoutComments(css);
  const start = text.indexOf(`@media ${condition} {`);
  if (start === -1) {
    throw new Error(`no media query ${condition}`);
  }
  const open = text.indexOf("{", start);
  return text.slice(open + 1, blockEnd(text, open));
}

/** The index of the brace that closes the block opened at `open`. */
function blockEnd(text: string, open: number): number {
  let depth = 0;
  for (let index = open; index < text.length; index += 1) {
    if (text[index] === "{") {
      depth += 1;
    } else if (text[index] === "}") {
      depth -= 1;
      if (depth === 0) {
        return index;
      }
    }
  }
  throw new Error("a block is not closed");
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
  test("the thinking switch keeps its width, and the model name gives way", () => {
    expect(ruleOf(messageBoxCss, ".thinking.thinking")).toMatch(/flex:\s*none;/);
    expect(ruleOf(messageBoxCss, ".model")).toMatch(/min-width:\s*0;/);
    expect(ruleOf(messageBoxCss, ".name")).toMatch(/text-overflow:\s*ellipsis;/);
  });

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

  test("the list takes the height under the masthead, with no title in its count", () => {
    const side = ruleOf(chatCss, ".side");
    expect(side).not.toMatch(/100dvh - 12rem/);
    expect(side).toMatch(/100dvh - var\(--pass-height\) - var\(--line-strong\) - var\(--line\) - var\(--space-6\)/);
  });

  test("a bare page keeps its body in the second row, with no gap above it", () => {
    expect(ruleOf(pageCss, ".bare")).toMatch(/gap:\s*0;/);
    expect(ruleOf(pageCss, ".bare > .body")).toMatch(/grid-row:\s*2;/);
  });

  test("a bare page takes the hidden title's wrapper out of the header row, so no gap pushes the controls", () => {
    expect(ruleOf(pageCss, ".bare .titles")).toMatch(/display:\s*contents;/);
  });

  test("the box and its row can shrink below a long model name, so send stays in the window", () => {
    expect(ruleOf(textAreaCss, ".boxed")).toMatch(/min-width:\s*0;/);
    expect(ruleOf(textAreaCss, ".bar")).toMatch(/min-width:\s*0;/);
  });

  test("the model list has one column as wide as the panel, so a long name cannot widen it", () => {
    expect(ruleOf(modelChoiceCss, ".list")).toMatch(/grid-template-columns:\s*minmax\(0,\s*1fr\);/);
    expect(ruleOf(modelChoiceCss, ".name")).toMatch(/overflow-wrap:\s*anywhere;/);
  });

  test("the panel above the box keeps under the masthead, and scrolls inside", () => {
    const panel = ruleOf(boxPanelCss, ".panel");
    expect(panel).toMatch(/max-height:\s*max\(10rem,/);
    expect(panel).toMatch(/overflow-y:\s*auto;/);
    expect(panel).not.toMatch(/box-shadow/);
  });

  test("on this page the shown popup sits under the masthead, so none covers the message box", () => {
    const region = ruleOf(topLevel(chatCss), "main:has(.page) ~ [data-popups]");
    expect(region).toContain("top: calc(var(--pass-height) + var(--line-strong) + var(--line) + var(--space-2));");
    expect(region).toMatch(/bottom:\s*auto;/);
  });

  test("on this page the popups that are not shown are hidden, outside any media query", () => {
    expect(ruleOf(topLevel(chatCss), "main:has(.page) ~ [data-popups] li:not([data-shown])")).toMatch(
      /display:\s*none;/,
    );
  });

  test("in a very short window the popup is hidden on this page", () => {
    const short = mediaOf(chatCss, "(max-height: 24rem)");
    expect(ruleOf(short, "main:has(.page) ~ [data-popups]")).toMatch(/display:\s*none;/);
  });

  test("the actions show on focus, and always on a touch screen", () => {
    const text = withoutComments(exchangeCss);
    expect(text).toMatch(/\.actions:focus-within\s*,?[^{]*\{/);
    expect(text).toMatch(/@media \(hover: none\)\s*\{\s*\.actions\s*\{\s*opacity:\s*1;/);
  });
});

describe("edit line style sheet", () => {
  test("the line of an edit wraps in a narrow window", () => {
    expect(ruleOf(messageBoxCss, ".editing")).toMatch(/flex-wrap:\s*wrap;/);
    expect(ruleOf(messageBoxCss, ".editing > p")).toMatch(/min-width:\s*0;/);
  });
});

describe("settings panel style sheets", () => {
  test("the two number fields align at their top, so an error under one moves nothing beside it", () => {
    expect(ruleOf(settingsPanelCss, ".pair")).toMatch(/align-items:\s*start;/);
  });

  test("the message box field adds no gap above the panel, so the panel sits 8 px above the box", () => {
    expect(ruleOf(messageBoxCss, ".field")).toMatch(/gap:\s*0;/);
    expect(ruleOf(messageBoxCss, ".composer")).toMatch(/position:\s*relative;/);
  });

  test("the open Settings button has the pressed tint of a quiet button", () => {
    expect(withoutComments(messageBoxCss)).toMatch(/\.settings\.settings\[aria-expanded="true"\] \{\s*background:\s*var\(--press\);/);
  });
});
