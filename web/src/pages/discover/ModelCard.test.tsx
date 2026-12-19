import { render, screen } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { ModelCard } from "./ModelCard";

const SHORTENED = "Spork shows only the first part of this model card, because it is very long.";

// The longest time that one hostile card may take to render. A regression fails here instead of hanging the run.
const RENDER_BUDGET_MS = 2_000;
const TEST_TIMEOUT_MS = 10_000;

/** Renders a card and returns the wall time of the render, in milliseconds. */
function timedRender(text: string): { container: HTMLElement; elapsed: number } {
  const start = performance.now();
  const { container } = render(<ModelCard text={text} />);
  return { container, elapsed: performance.now() - start };
}

/** Asserts that a card renders no element that runs or loads anything, and no attribute that does. */
function expectNoActiveElement(container: HTMLElement): void {
  expect(container.querySelector("script, img, a, iframe, style")).toBeNull();
  expect(container.querySelector("[href], [src]")).toBeNull();
}

describe("ModelCard", () => {
  test("runs no script tag", () => {
    const { container } = render(<ModelCard text={"<script>alert(1)</script>"} />);
    expect(container.querySelector("script")).toBeNull();
    expect(container).toHaveTextContent("alert(1)");
  });

  test("drops event handler attributes with their tags", () => {
    const { container } = render(
      <ModelCard text={'<img src="https://example.com/x.png" onerror="alert(1)"><div onclick="alert(2)">Hi</div>'} />,
    );
    expect(container.querySelector("[onerror], [onclick], img")).toBeNull();
    expect(screen.getByText("Hi")).toBeInTheDocument();
  });

  test("keeps a javascript: link as text with nothing that opens it", () => {
    const { container } = render(<ModelCard text={"[click](javascript:alert(1))"} />);
    expect(container.querySelector("a")).toBeNull();
    expect(screen.getByText("click")).toBeInTheDocument();
    expect(container.textContent).not.toContain("javascript:");
  });

  test("shows an image as its alt text and loads nothing", () => {
    const { container } = render(<ModelCard text={"![A heron](https://example.com/heron.png)"} />);
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("[src]")).toBeNull();
    expect(screen.getByText("A heron")).toBeInTheDocument();
  });

  test("shows a link as its text and its address, with no anchor", () => {
    const { container } = render(<ModelCard text={"[the notes](https://example.com/notes)"} />);
    expect(container.querySelector("a")).toBeNull();
    expect(container).toHaveTextContent("the notes (https://example.com/notes)");
  });

  test("keeps HTML in a code block as text", () => {
    const { container } = render(<ModelCard text={"```\n<script>x</script>\n```"} />);
    const code = container.querySelector("pre code");
    expect(code?.textContent).toBe("<script>x</script>");
    expect(container.querySelector("script")).toBeNull();
  });

  test("renders headings from h3, lists, emphasis and a table", () => {
    render(<ModelCard text={"# T\n\n## U\n\n- item\n\n**b**\n\n| a | b |\n|---|---|\n| 1 | 2 |"} />);
    expect(screen.getByRole("heading", { name: "T", level: 3 })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "U", level: 4 })).toBeInTheDocument();
    expect(screen.getByRole("list")).toHaveTextContent("item");
    expect(screen.getByText("b", { selector: "strong" })).toBeInTheDocument();
    expect(screen.getByRole("table", { name: "Table from the model card" })).toBeInTheDocument();
  });

  test("renders 10000 quote markers without a throw", () => {
    const text = ">".repeat(10_000);
    expect(() => render(<ModelCard text={text} />)).not.toThrow();
  });

  test("keeps a card that is short without the shortened line", () => {
    const { container } = render(<ModelCard text={"# Short\n\nText."} />);
    expect(screen.queryByText(SHORTENED)).not.toBeInTheDocument();
    expectNoActiveElement(container);
  });

  test("renders an image inside a link as text", () => {
    const { container } = render(<ModelCard text={"[![x](https://example.com/a.png)](https://example.com/b)"} />);
    expectNoActiveElement(container);
    expect(container).toHaveTextContent("x (https://example.com/b)");
  });

  test("renders a tag split across two lines as text", () => {
    const { container } = render(<ModelCard text={'<a\nhref="https://example.com">x</a>'} />);
    expectNoActiveElement(container);
  });

  test("renders an unclosed < at the end of the card as text", () => {
    const { container } = render(<ModelCard text={"Text then <"} />);
    expectNoActiveElement(container);
    expect(container).toHaveTextContent("Text then <");
  });

  test("renders an img inside a table cell as text", () => {
    const { container } = render(<ModelCard text={"| a |\n|---|\n| <img src=x onerror=alert(1)> |"} />);
    expectNoActiveElement(container);
    expect(container.querySelector("[onerror]")).toBeNull();
  });

  // The four hostile cards of the limit. Each is over the limit, so the shortened line shows.
  const hostile: readonly (readonly [string, string])[] = [
    ["an image opener repeated on one line", "![".repeat(500_000)],
    ["an image with a missing address repeated on one line", "![a](".repeat(200_000)],
    ["a bracket repeated on one line", "[".repeat(1_000_000)],
    ["an emphasis opened on each of many lines", "*a\n".repeat(300_000)],
  ];

  test.each(hostile)("renders %s within the budget, with no active element, and says it is shortened", (_name, text) => {
    const { container, elapsed } = timedRender(text);
    expect(elapsed).toBeLessThan(RENDER_BUDGET_MS);
    expectNoActiveElement(container);
    expect(screen.getByText(SHORTENED)).toBeInTheDocument();
  }, TEST_TIMEOUT_MS);
});
