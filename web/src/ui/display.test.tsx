import { act, render, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, test, vi } from "vitest";

import { PLAIN_SPEECH_KEY, PrefsProvider } from "../app/prefs";
import { Badge, Status } from "./Badge";
import { Card } from "./Card";
import { EmptyState } from "./EmptyState";
import { GradeCard } from "./GradeCard";
import { LeaderList } from "./LeaderList";
import { PilotLight } from "./PilotLight";
import { Section } from "./Section";
import { Spinner } from "./Spinner";
import { TBody, TD, TH, THead, TR, Table } from "./Table";
import { Ticket } from "./Ticket";

function renderPlain(ui: ReactNode) {
  window.localStorage.setItem(PLAIN_SPEECH_KEY, "1");
  return render(<PrefsProvider>{ui}</PrefsProvider>);
}

describe("GradeCard", () => {
  test("shows the grade as a letter with a name, and the date of the run", () => {
    render(<GradeCard grade="B" date={new Date(2026, 2, 14)} />);
    const card = screen.getByRole("group", { name: "Health inspection" });
    expect(within(card).getByText("Grade B")).toBeInTheDocument();
    expect(within(card).getByText("Inspected March 14, 2026")).toBeInTheDocument();
  });

  test("shows no letter and no date before the Doctor has run", () => {
    render(<GradeCard grade={null} date={new Date(2026, 2, 14)} />);
    const card = screen.getByRole("group", { name: "Health inspection" });
    expect(within(card).getByText("Not inspected yet")).toBeInTheDocument();
    expect(card.textContent).not.toMatch(/Grade|2026|[ABC]$/);
  });

  test("speaks plainly with plain speech", () => {
    renderPlain(<GradeCard grade="A" date={new Date(2026, 2, 14)} />);
    const card = screen.getByRole("group", { name: "Doctor" });
    expect(within(card).getByText("Checked March 14, 2026")).toBeInTheDocument();
  });

  test("shows the grade without a date when the date is not valid", () => {
    render(<GradeCard grade="B" date={new Date("not a date")} />);
    const card = screen.getByRole("group", { name: "Health inspection" });
    expect(within(card).getByText("Grade B")).toBeInTheDocument();
    expect(card.textContent).not.toMatch(/Inspected|Invalid/);
  });

  test("has a heading of level 3, or of level 2 where it stands in for a section", () => {
    const { rerender } = render(<GradeCard grade="A" />);
    expect(screen.getByRole("heading", { level: 3, name: "Health inspection" })).toBeInTheDocument();
    rerender(<GradeCard grade="A" level={2} />);
    expect(screen.getByRole("heading", { level: 2, name: "Health inspection" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 3 })).not.toBeInTheDocument();
  });

  test("is a group and never a landmark, so that it can show more than once", () => {
    render(<GradeCard grade="C" />);
    expect(screen.getByRole("group", { name: "Health inspection" })).toBeInTheDocument();
    expect(screen.queryByRole("region")).not.toBeInTheDocument();
  });

  test("holds a way to the findings", () => {
    render(
      <GradeCard grade={null}>
        <a href="/doctor">Open Doctor</a>
      </GradeCard>,
    );
    expect(screen.getByRole("link", { name: "Open Doctor" })).toBeInTheDocument();
  });
});

describe("PilotLight", () => {
  test("says in words whether tokens are generated", () => {
    const { rerender } = render(<PilotLight active={false} />);
    expect(screen.getByText("Not generating")).toBeInTheDocument();
    rerender(<PilotLight active />);
    expect(screen.getByText("Generating")).toBeInTheDocument();
  });

  test("changes its shape with the state, so it reads without colour", () => {
    const { container, rerender } = render(<PilotLight active={false} />);
    const atRest = container.querySelector("path")?.getAttribute("d");
    rerender(<PilotLight active />);
    const lit = container.querySelector("path")?.getAttribute("d");
    expect(lit).not.toBe(atRest);
    expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });
});

describe("Ticket", () => {
  const GB = 2 ** 30;
  const MB = 2 ** 20;
  const loading = <Status tone="waiting">Loading</Status>;

  test("is an article with the number, the title and the status of the order", () => {
    render(
      <Ticket
        number="014"
        time="12 min"
        title="sample-chat-12b"
        detail="sample-engine, GGUF"
        status={<Status tone="good">Ready</Status>}
        bytes={Math.round(19.6 * GB)}
      >
        <button type="button">Unload</button>
      </Ticket>,
    );
    const ticket = screen.getByRole("article");
    expect(within(ticket).getByText("No. 014")).toBeInTheDocument();
    expect(within(ticket).getByRole("heading", { name: "sample-chat-12b" })).toBeInTheDocument();
    expect(within(ticket).getByText("Ready")).toBeInTheDocument();
    expect(within(ticket).getByText("12 min")).toBeInTheDocument();
    expect(within(ticket).getByText("19.6 GB")).toBeInTheDocument();
    expect(within(ticket).getByRole("button", { name: "Unload" })).toBeInTheDocument();
    expect(within(ticket).queryByRole("progressbar")).not.toBeInTheDocument();
  });

  describe("the memory of the order", () => {
    test("shows a size below 1 GB in MB", () => {
      render(<Ticket number="017" title="sample-embed-small" status={loading} bytes={310 * MB} />);
      expect(screen.getByText("310 MB")).toBeInTheDocument();
    });

    test.each([null, -1, Number.NaN, Number.POSITIVE_INFINITY])(
      "shows no figure for a size of %s",
      (bytes) => {
        render(<Ticket number="017" title="sample-embed-small" status={loading} bytes={bytes} />);
        expect(screen.getByRole("article").textContent).toBe("No. 017sample-embed-smallLoading");
      },
    );

    test("shows a figure that is not a size as the caller wrote it", () => {
      render(<Ticket number="014" title="sample-chat-12b" status={loading} figure="41 tok/s" />);
      expect(screen.getByText("41 tok/s")).toBeInTheDocument();
    });

    test("shows the size when both a size and a figure are given", () => {
      render(
        <Ticket number="014" title="sample-chat-12b" status={loading} bytes={8 * GB} figure="41 tok/s" />,
      );
      expect(screen.getByText("8 GB")).toBeInTheDocument();
      expect(screen.queryByText("41 tok/s")).not.toBeInTheDocument();
    });
  });

  describe("the progress of a load", () => {
    test("shows a bar and the percentage for a value", () => {
      render(<Ticket number="016" title="sample-vision-4b" status={loading} progress={0.42} />);
      const ticket = screen.getByRole("article");
      const bar = within(ticket).getByRole("progressbar", { name: "Loading" });
      expect(bar).toHaveAttribute("aria-valuemin", "0");
      expect(bar).toHaveAttribute("aria-valuemax", "100");
      expect(bar).toHaveAttribute("aria-valuenow", "42");
      expect(bar).toHaveAttribute("aria-valuetext", "42%");
      expect(bar.querySelector<HTMLElement>('[style*="width"]')?.style.width).toBe("42%");
      // The number shows once for the eye. The bar says it to a screen reader.
      expect(within(ticket).getByText("42%")).toHaveAttribute("aria-hidden", "true");
      // The status line stays a word with its icon.
      expect(within(ticket).getByText("Loading")).toBeInTheDocument();
      expect(ticket.querySelectorAll("svg")).toHaveLength(1);
    });

    test.each([
      [0, "0", "0%"],
      [0.004, "0", "0%"],
      [0.999, "99", "99%"],
      [1, "100", "100%"],
      [1.2, "100", "100%"],
    ])("writes a value of %s as %s percent, and never past the end", (value, now, text) => {
      render(<Ticket number="016" title="sample-vision-4b" status={loading} progress={value} />);
      const bar = screen.getByRole("progressbar", { name: "Loading" });
      expect(bar).toHaveAttribute("aria-valuenow", now);
      expect(screen.getByText(text)).toBeInTheDocument();
      const width = Number.parseFloat(bar.querySelector<HTMLElement>('[style*="width"]')?.style.width ?? "");
      expect(width).toBeGreaterThanOrEqual(0);
      expect(width).toBeLessThanOrEqual(100);
    });

    test.each([null, Number.NaN, -0.5, Number.POSITIVE_INFINITY])(
      "claims no value for a progress of %s: an empty bar, no number, and a sign that work runs",
      (value) => {
        render(<Ticket number="017" title="sample-embed-small" status={loading} progress={value} />);
        const ticket = screen.getByRole("article");
        const bar = within(ticket).getByRole("progressbar", { name: "Loading" });
        expect(bar).not.toHaveAttribute("aria-valuenow");
        expect(bar).not.toHaveAttribute("aria-valuetext");
        expect(bar).toBeEmptyDOMElement();
        expect(ticket.textContent).toBe("No. 017sample-embed-smallLoading");
        // The icon of the status, and the spinner beside the bar.
        expect(ticket.querySelectorAll("svg")).toHaveLength(2);
      },
    );

    test("shows no bar for an order that does not load", () => {
      render(
        <Ticket number="014" title="sample-chat-12b" status={<Status tone="good">Ready</Status>} />,
      );
      expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
    });

    test("the compact form shows the bar and the percentage in its one row", () => {
      render(<Ticket compact number="016" title="sample-vision-4b" status={loading} progress={0.42} />);
      const ticket = screen.getByRole("article", { name: "sample-vision-4b" });
      expect(within(ticket).getByRole("progressbar", { name: "Loading" })).toHaveAttribute(
        "aria-valuenow",
        "42",
      );
      expect(ticket.textContent).toBe("No. 016sample-vision-4bLoading42%");
    });

    test("the compact form claims no value either, and adds nothing that turns", () => {
      render(<Ticket compact number="017" title="sample-embed-small" status={loading} progress={null} />);
      const ticket = screen.getByRole("article", { name: "sample-embed-small" });
      expect(within(ticket).getByRole("progressbar", { name: "Loading" })).not.toHaveAttribute(
        "aria-valuenow",
      );
      expect(ticket.textContent).toBe("No. 017sample-embed-smallLoading");
      expect(ticket.querySelectorAll("svg")).toHaveLength(1);
    });
  });

  test("the compact form keeps the number, the title and the status only", () => {
    render(
      <Ticket
        compact
        number="015"
        time="3 min"
        title="sample-code-7b"
        detail="sample-engine"
        status={<Status tone="live">Generating</Status>}
        bytes={8 * GB}
      />,
    );
    const ticket = screen.getByRole("article");
    expect(ticket).toHaveTextContent("No. 015");
    expect(ticket).toHaveTextContent("sample-code-7b");
    expect(ticket).toHaveTextContent("Generating");
    expect(ticket).not.toHaveTextContent("3 min");
    expect(ticket).not.toHaveTextContent("sample-engine");
    expect(ticket).not.toHaveTextContent("GB");
  });

  describe("a name that the compact form cuts", () => {
    const name = "sample-chat-30b-with-a-long-name-q8";

    afterEach(() => {
      vi.restoreAllMocks();
    });

    function cutEveryLine(): void {
      vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockReturnValue(320);
      vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(120);
    }

    test("takes the focus and shows all of it in a tooltip", () => {
      cutEveryLine();
      render(<Ticket compact number="013" title={name} status={<Status tone="good">Ready</Status>} />);
      const line = screen.getByText(name);
      expect(line).toHaveAttribute("tabindex", "0");
      expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
      act(() => line.focus());
      expect(screen.getByRole("tooltip", { hidden: true })).toHaveTextContent(name);
      act(() => line.blur());
      expect(screen.queryByRole("tooltip", { hidden: true })).not.toBeInTheDocument();
    });

    test("still names the ticket, and the name is read once", () => {
      cutEveryLine();
      render(<Ticket compact number="013" title={name} status={<Status tone="good">Ready</Status>} />);
      expect(screen.getByRole("article", { name })).toBeInTheDocument();
      const line = screen.getByText(name);
      act(() => line.focus());
      // The tooltip repeats the name for the eye only.
      expect(screen.getByRole("tooltip", { hidden: true })).toHaveAttribute("aria-hidden", "true");
      expect(line).not.toHaveAttribute("aria-describedby");
      expect(line).not.toHaveAttribute("title");
    });

    test("a name that fits takes no focus and has no tooltip", () => {
      render(
        <Ticket compact number="013" title="sample-chat-12b" status={<Status tone="good">Ready</Status>} />,
      );
      const line = screen.getByText("sample-chat-12b");
      expect(line).not.toHaveAttribute("tabindex");
      expect(line).not.toHaveAttribute("title");
    });
  });

  test("the compact form has no heading, because it hangs before the title of the page", () => {
    render(
      <Ticket compact number="013" title="sample-chat-12b" status={<Status tone="good">Ready</Status>} />,
    );
    expect(screen.queryByRole("heading")).not.toBeInTheDocument();
    expect(screen.getByRole("article", { name: "sample-chat-12b" })).toBeInTheDocument();
  });

  test("the full form names the order in a heading of the third level", () => {
    render(<Ticket number="013" title="sample-chat-12b" status={<Status tone="good">Ready</Status>} />);
    expect(screen.getByRole("heading", { level: 3, name: "sample-chat-12b" })).toBeInTheDocument();
  });

  test.each([2, 3, 4, 5, 6] as const)("the caller can set the heading to level %s", (level) => {
    render(
      <Ticket
        number="013"
        title="sample-chat-12b"
        level={level}
        status={<Status tone="good">Ready</Status>}
      />,
    );
    expect(screen.getByRole("heading", { level, name: "sample-chat-12b" })).toBeInTheDocument();
    expect(screen.getAllByRole("heading")).toHaveLength(1);
  });
});

describe("Status and Badge", () => {
  test("a status is a word, with an icon that is only a picture", () => {
    const { container } = render(<Status tone="caution">Memory is tight</Status>);
    expect(screen.getByText("Memory is tight")).toBeInTheDocument();
    expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });

  test("each tone of a status has its own icon", () => {
    const tones = ["neutral", "good", "caution", "failure", "info", "waiting", "live"] as const;
    const drawn = tones.map((tone) => {
      const { container, unmount } = render(<Status tone={tone}>State</Status>);
      const icon = container.querySelector("svg")?.getAttribute("data-icon");
      unmount();
      return icon;
    });
    expect(new Set(drawn).size).toBe(tones.length);
  });

  test("a badge holds its text", () => {
    render(<Badge tone="good">Fits</Badge>);
    expect(screen.getByText("Fits")).toBeInTheDocument();
  });
});

describe("LeaderList", () => {
  test("is a description list of names and values", () => {
    render(
      <LeaderList
        unknownText="Not known yet"
        items={[
          { label: "Format", value: "GGUF" },
          { label: "Speed", value: "41.2 tok/s" },
        ]}
      />,
    );
    expect(screen.getAllByRole("term").map((term) => term.textContent)).toEqual(["Format", "Speed"]);
    expect(screen.getAllByRole("definition").map((value) => value.textContent)).toEqual([
      "GGUF",
      "41.2 tok/s",
    ]);
  });

  test("shows a dash for a value that is not known, and says so in words", () => {
    render(<LeaderList unknownText="Not known yet" items={[{ label: "Power", value: null }]} />);
    const value = screen.getByRole("definition");
    expect(within(value).getByText("—")).toHaveAttribute("aria-hidden", "true");
    expect(within(value).getByText("Not known yet")).toBeInTheDocument();
  });

  test("keeps a value of zero", () => {
    render(<LeaderList unknownText="Not known yet" items={[{ label: "Errors", value: 0 }]} />);
    expect(screen.getByRole("definition")).toHaveTextContent("0");
  });

  test("shows two lines that share a label, without a warning", () => {
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    render(
      <LeaderList
        unknownText="Not known yet"
        items={[
          { label: "Adapter", value: "sample-adapter-a" },
          { label: "Adapter", value: "sample-adapter-b" },
        ]}
      />,
    );
    expect(screen.getAllByRole("definition").map((value) => value.textContent)).toEqual([
      "sample-adapter-a",
      "sample-adapter-b",
    ]);
    expect(errors).not.toHaveBeenCalled();
    errors.mockRestore();
  });
});

describe("EmptyState", () => {
  test("says the fact, what belongs here, and the next step", () => {
    render(
      <EmptyState title="Nothing is loaded." action={<a href="/models">Open Models</a>}>
        A loaded model appears here.
      </EmptyState>,
    );
    expect(screen.getByText("Nothing is loaded.")).toBeInTheDocument();
    expect(screen.getByText("A loaded model appears here.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open Models" })).toBeInTheDocument();
  });
});

describe("Section and Card", () => {
  test("a section is a region that its heading names", () => {
    render(
      <Section title="Needs attention" aside="2 findings">
        <p>Content</p>
      </Section>,
    );
    const section = screen.getByRole("region", { name: "Needs attention" });
    expect(within(section).getByRole("heading", { level: 2 })).toHaveTextContent("Needs attention");
    expect(within(section).getByText("2 findings")).toBeInTheDocument();
  });

  test("a card with a title is a named group, and without one it is a plain box", () => {
    const { rerender } = render(<Card title="sample-chat-12b">Content</Card>);
    const card = screen.getByRole("group", { name: "sample-chat-12b" });
    expect(within(card).getByRole("heading", { level: 3 })).toHaveTextContent("sample-chat-12b");
    // A page may hold many cards, so a card is never a landmark.
    expect(screen.queryByRole("region")).not.toBeInTheDocument();
    rerender(<Card>Content</Card>);
    expect(screen.queryByRole("group")).not.toBeInTheDocument();
  });
});

describe("Table", () => {
  function Sample() {
    return (
      <Table caption="Models">
        <THead>
          <TR>
            <TH>Model</TH>
            <TH numeric>Size, GB</TH>
          </TR>
        </THead>
        <TBody>
          <TR current>
            <TH scope="row">sample-chat-12b</TH>
            <TD numeric>8.6</TD>
          </TR>
          <TR>
            <TH scope="row">sample-code-7b</TH>
            <TD numeric>5.1</TD>
          </TR>
        </TBody>
      </Table>
    );
  }

  test("is a table that its caption names", () => {
    render(<Sample />);
    expect(screen.getByRole("table", { name: "Models" })).toBeInTheDocument();
  });

  test("names the columns and the rows", () => {
    render(<Sample />);
    expect(screen.getAllByRole("columnheader").map((cell) => cell.textContent)).toEqual([
      "Model",
      "Size, GB",
    ]);
    expect(screen.getAllByRole("rowheader").map((cell) => cell.textContent)).toEqual([
      "sample-chat-12b",
      "sample-code-7b",
    ]);
  });

  test("marks the row that the page shows in detail as the current one", () => {
    render(<Sample />);
    const rows = screen.getAllByRole("row");
    expect(rows[1]).toHaveAttribute("aria-current", "true");
    expect(rows[2]).not.toHaveAttribute("aria-current");
    // A selected row is a state of a grid. This is a table.
    for (const row of rows) {
      expect(row).not.toHaveAttribute("aria-selected");
    }
  });

  describe("in a box that may scroll", () => {
    // The test environment has no layout and no ResizeObserver. This one
    // reports at once, as a browser does, and again when the test asks.
    const observers: (() => void)[] = [];
    let widths = { scroll: 0, client: 0 };

    function stubLayout(): void {
      vi.stubGlobal(
        "ResizeObserver",
        class {
          readonly #report: () => void;
          constructor(callback: () => void) {
            this.#report = callback;
            observers.push(callback);
          }
          observe(): void {
            this.#report();
          }
          disconnect(): void {
            observers.splice(observers.indexOf(this.#report), 1);
          }
        },
      );
      vi.spyOn(HTMLElement.prototype, "scrollWidth", "get").mockImplementation(() => widths.scroll);
      vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(() => widths.client);
    }

    afterEach(() => {
      vi.unstubAllGlobals();
      vi.restoreAllMocks();
      observers.length = 0;
    });

    test("is no stop for the Tab key while the table fits", () => {
      widths = { scroll: 600, client: 600 };
      stubLayout();
      render(<Sample />);
      const box = screen.getByRole("table").parentElement;
      expect(box).not.toHaveAttribute("tabindex");
      expect(box).not.toHaveAttribute("role");
    });

    test("takes the focus and the name of the table while the table is wider", () => {
      widths = { scroll: 900, client: 600 };
      stubLayout();
      render(<Sample />);
      const box = screen.getByRole("group", { name: "Models" });
      expect(box).toHaveAttribute("tabindex", "0");
      expect(within(box).getByRole("table", { name: "Models" })).toBeInTheDocument();
    });

    test("follows the width of the window", () => {
      widths = { scroll: 900, client: 600 };
      stubLayout();
      render(<Sample />);
      expect(screen.getByRole("group", { name: "Models" })).toBeInTheDocument();

      widths = { scroll: 900, client: 900 };
      act(() => {
        for (const report of observers) {
          report();
        }
      });
      expect(screen.queryByRole("group", { name: "Models" })).not.toBeInTheDocument();
    });

    test("does not count one pixel of rounding as a scroll", () => {
      widths = { scroll: 601, client: 600 };
      stubLayout();
      render(<Sample />);
      expect(screen.queryByRole("group", { name: "Models" })).not.toBeInTheDocument();
    });

    test("stops watching when the table goes", () => {
      widths = { scroll: 900, client: 600 };
      stubLayout();
      const { unmount } = render(<Sample />);
      expect(observers).toHaveLength(1);
      unmount();
      expect(observers).toHaveLength(0);
    });
  });
});

describe("Spinner", () => {
  test("is a decoration unless it has a name", () => {
    const { container, rerender } = render(<Spinner />);
    expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    rerender(<Spinner label="Working" />);
    expect(screen.getByRole("img", { name: "Working" })).toBeInTheDocument();
  });
});
