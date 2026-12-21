import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";

import type * as MarkdownParser from "./markdownParser";
import type { Meter } from "./markdownParser";
import { Markdown } from "./Markdown";

// The source of each inline text that the reader parses, in order.
const inlineSources = vi.hoisted(() => [] as string[]);

vi.mock("./markdownParser", async (importOriginal) => {
  const actual = await importOriginal<typeof MarkdownParser>();
  return {
    ...actual,
    parseInline: (source: string, depth?: number, meter?: Meter) => {
      inlineSources.push(source);
      return actual.parseInline(source, depth, meter);
    },
  };
});

afterEach(() => {
  vi.restoreAllMocks();
  inlineSources.length = 0;
});

function parsesOf(source: string): number {
  return inlineSources.filter((text) => text === source).length;
}

describe("Markdown", () => {
  test("renders headings, a level below the page title", () => {
    render(<Markdown text={"# Title\n\n## Part\n\n###### Deep"} />);
    expect(screen.getByRole("heading", { name: "Title", level: 3 })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Part", level: 4 })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Deep", level: 6 })).toBeInTheDocument();
  });

  test("renders a bulleted list with a nested list, and a numbered list with its start", () => {
    render(<Markdown text={"- one\n- two\n  - inner\n\n3. three\n4. four"} />);
    const [bullets, inner, numbers] = screen.getAllByRole("list");
    expect(bullets?.tagName).toBe("UL");
    expect(inner?.tagName).toBe("UL");
    expect(bullets?.contains(inner ?? null)).toBe(true);
    expect(inner).toHaveTextContent("inner");
    expect(numbers?.tagName).toBe("OL");
    expect(numbers).toHaveAttribute("start", "3");
    expect(within(numbers as HTMLElement).getAllByRole("listitem").map((item) => item.textContent)).toEqual([
      "three",
      "four",
    ]);
  });

  test("renders strong text, emphasis, struck text and inline code, and leaves snake_case alone", () => {
    const { container } = render(
      <Markdown text={"Some **bold**, *slanted*, _also_, ~~gone~~ and `x = 1` here. snake_case_name stays."} />,
    );
    expect(container.querySelector("strong")).toHaveTextContent("bold");
    expect(container.querySelectorAll("em")).toHaveLength(2);
    expect(container.querySelector("del")).toHaveTextContent("gone");
    expect(container.querySelector("code")).toHaveTextContent("x = 1");
    expect(container).toHaveTextContent("snake_case_name stays.");
  });

  test("opens a web or mail link in a new tab, without the opener", () => {
    render(
      <Markdown
        text={"See [the docs](https://example.com/docs), <https://example.org/a> or [mail us](mailto:team@example.com)."}
      />,
    );
    const link = screen.getByRole("link", { name: /^the docs/ });
    expect(link).toHaveAttribute("href", "https://example.com/docs");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link.getAttribute("rel")?.split(" ").sort()).toEqual(["noopener", "noreferrer"]);
    expect(screen.getByRole("link", { name: /^https:\/\/example\.org\/a/ })).toHaveAttribute(
      "href",
      "https://example.org/a",
    );
    expect(screen.getByRole("link", { name: /^mail us/ })).toHaveAttribute("href", "mailto:team@example.com");
  });

  test.each(["javascript:alert(1)", "data:text/html,hi", "vbscript:x", "/relative/path", "file:///etc/hosts"])(
    "keeps a link to %s as text",
    (href) => {
      const { container } = render(<Markdown text={`[click](${href})`} />);
      expect(container.querySelector("a")).toBeNull();
      expect(container).toHaveTextContent("click");
    },
  );

  test("renders raw HTML of a reply as text", () => {
    const { container } = render(
      <Markdown text={'<script>alert("x")</script>\n\n<img src="x" onerror="alert(1)">'} />,
    );
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    expect(container).toHaveTextContent('<script>alert("x")</script>');
    expect(container).toHaveTextContent('<img src="x" onerror="alert(1)">');
  });

  test("renders a table with its head, its rows and the alignment of a column", () => {
    render(<Markdown text={"| Name | Size |\n|:-----|-----:|\n| alpha | 1 |\n| beta | 22 |"} />);
    const table = screen.getByRole("table", { name: "Table from the reply" });
    expect(within(table).getAllByRole("columnheader").map((cell) => cell.textContent)).toEqual(["Name", "Size"]);
    const rows = within(table).getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(within(rows.at(-1) as HTMLElement).getAllByRole("cell").map((cell) => cell.textContent)).toEqual([
      "beta",
      "22",
    ]);
    expect(within(table).getByRole("columnheader", { name: "Size" })).toHaveStyle({ textAlign: "right" });
  });

  test("renders a fenced code block with its language and a button that copies it", async () => {
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    const { container } = render(<Markdown text={"Run this:\n\n```sh\nmake build\necho done\n```\n\nThen wait."} />);
    expect(container.querySelector("pre code")?.textContent).toBe("make build\necho done");
    expect(screen.getByText("sh")).toBeInTheDocument();
    expect(screen.getByText("Then wait.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Copy code" }));
    expect(writeText).toHaveBeenCalledWith("make build\necho done");
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
  });

  test("shows an unclosed fence as a code block while the reply streams", () => {
    const { container } = render(<Markdown text={"Here:\n\n```python\nprint(1)\nprint(**x)"} />);
    expect(container.querySelector("pre code")?.textContent).toBe("print(1)\nprint(**x)");
    expect(container.querySelector("strong")).toBeNull();
  });

  test("renders a reply of 10000 quote markers on one line without a throw", () => {
    expect(() => render(<Markdown text={">".repeat(10000)} />)).not.toThrow();
  });

  test("renders a block quote and a rule", () => {
    const { container } = render(<Markdown text={"> Quoted **words**\n> still quoted\n\n---\n\nAfter."} />);
    const quote = container.querySelector("blockquote");
    expect(quote).toHaveTextContent("Quoted words still quoted");
    expect(quote?.querySelector("strong")).toHaveTextContent("words");
    expect(container.querySelector("hr")).not.toBeNull();
  });

  test("does not parse a settled block again when the reply grows", () => {
    const { rerender } = render(<Markdown text={"First *para*.\n\nSecond para.\n\nThird"} />);
    expect(parsesOf("First *para*.")).toBe(1);
    rerender(<Markdown text={"First *para*.\n\nSecond para.\n\nThird and more.\n\nFourth"} />);
    rerender(<Markdown text={"First *para*.\n\nSecond para.\n\nThird and more.\n\nFourth and more."} />);
    expect(parsesOf("First *para*.")).toBe(1);
    expect(parsesOf("Second para.")).toBeLessThanOrEqual(2);
    const settled = parsesOf("Second para.");
    rerender(<Markdown text={"First *para*.\n\nSecond para.\n\nThird and more.\n\nFourth and more. Yet more."} />);
    expect(parsesOf("Second para.")).toBe(settled);
    expect(screen.getByText("Yet more.", { exact: false })).toBeInTheDocument();
  });
});
