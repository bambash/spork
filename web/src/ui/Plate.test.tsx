import { render, screen, within } from "@testing-library/react";
import { describe, expect, test } from "vitest";

import { Meter, meterFill } from "./Meter";
import { Plate, PlateBar } from "./Plate";

const MB = 2 ** 20;
const GB = 2 ** 30;

// The components take whole bytes.
const gb = (amount: number): number => Math.round(amount * GB);

const segments = [
  { id: "chat", label: "sample-chat-12b", bytes: gb(19.6) },
  { id: "code", label: "sample-code-7b", bytes: gb(8.2) },
  { id: "ctx", label: "Context", bytes: gb(6), fill: "reserved" as const },
];

// The rows of the legend, as a reader sees them: an ordinary space for the
// one that does not break.
function legendRows(): string[] {
  return screen
    .getAllByRole("listitem")
    .map((item) =>
      [...item.children]
        .map((part) => part.textContent.replaceAll("\u00a0", " "))
        .filter(Boolean)
        .join(" | "),
    );
}

describe("PlateBar", () => {
  test("says how much of the limit is used, with a unit on each number", () => {
    render(<PlateBar label="GPU memory share" limit={gb(64)} segments={segments} />);
    const bar = screen.getByRole("group", { name: "GPU memory share" });
    expect(within(bar).getByText("33.8 GB of 64 GB used")).toBeInTheDocument();
  });

  test("lists every segment and what is free, each with its amount and unit", () => {
    render(<PlateBar label="GPU memory share" limit={gb(64)} segments={segments} />);
    expect(legendRows()).toEqual([
      "sample-chat-12b | 19.6 GB",
      "sample-code-7b | 8.2 GB",
      "Context, reserved | 6 GB",
      "Free | 30.2 GB",
    ]);
  });

  test("names the kind of each fill in words, because the swatch is a picture", () => {
    const { container } = render(
      <PlateBar
        label="Windows RAM"
        limit={gb(32)}
        segments={[
          { id: "a", label: "sample-engine", bytes: gb(2) },
          { id: "b", label: "Context", bytes: gb(4), fill: "reserved" },
          { id: "c", label: "Weights", bytes: gb(6), fill: "locked" },
          { id: "d", label: "Desktop", bytes: gb(8), fill: "other" },
        ]}
      />,
    );
    expect(legendRows()).toEqual([
      "sample-engine | 2 GB",
      "Context, reserved | 4 GB",
      "Weights, locked | 6 GB",
      "Desktop, held by another program | 8 GB",
      "Free | 12 GB",
    ]);
    // The swatch says nothing to a screen reader, so the words are all it has.
    for (const item of screen.getAllByRole("listitem")) {
      expect(item.firstElementChild).toHaveAttribute("aria-hidden", "true");
      expect(item.firstElementChild).toBeEmptyDOMElement();
    }
    expect(container.querySelectorAll("li [aria-hidden]")).toHaveLength(5);
  });

  test("shows each amount in its own unit: MB below 1 GB", () => {
    render(
      <PlateBar
        label="Windows RAM"
        limit={gb(2)}
        segments={[
          { id: "a", label: "sample-embed-small", bytes: 310 * MB },
          { id: "b", label: "sample-engine", bytes: gb(1.2) },
        ]}
      />,
    );
    expect(screen.getByText("1.5 GB of 2 GB used")).toBeInTheDocument();
    expect(legendRows()).toEqual([
      "sample-embed-small | 310 MB",
      "sample-engine | 1.2 GB",
      // 509.2 MB are free. An amount in MB has no decimal.
      "Free | 509 MB",
    ]);
  });

  test("keeps each unit beside its number when a line breaks", () => {
    render(<PlateBar label="GPU memory share" limit={gb(64)} segments={segments} />);
    expect(screen.getByText("33.8 GB of 64 GB used").textContent).toBe(
      "33.8\u00a0GB of 64\u00a0GB used",
    );
  });

  test("hides the picture from a screen reader, because the words say the same", () => {
    const { container } = render(
      <PlateBar label="GPU memory share" limit={gb(64)} segments={segments} />,
    );
    const ruler = container.querySelector('[aria-hidden="true"]');
    expect(ruler).toHaveTextContent("0");
    expect(ruler).toHaveTextContent("64 GB");
  });

  test("draws each segment to scale", () => {
    const { container } = render(
      <PlateBar
        label="Windows RAM"
        limit={gb(32)}
        segments={[
          { id: "a", label: "Windows and programs", bytes: gb(8), fill: "other" },
          { id: "b", label: "sample-engine", bytes: gb(16) },
        ]}
      />,
    );
    const drawn = [...container.querySelectorAll<HTMLElement>('[style*="width"]')].map(
      (segment) => [segment.style.left, segment.style.width],
    );
    expect(drawn).toEqual([
      ["0%", "25%"],
      ["25%", "50%"],
    ]);
  });

  test("says by how much the sum is over the limit", () => {
    render(
      <PlateBar
        label="GPU memory share"
        limit={gb(16)}
        segments={[
          { id: "chat", label: "sample-chat-12b", bytes: gb(12.9) },
          { id: "ctx", label: "Context", bytes: gb(6), fill: "reserved" },
        ]}
      />,
    );
    expect(screen.getByText("18.9 GB of 16 GB used")).toBeInTheDocument();
    expect(screen.getByText("2.9 GB over the limit")).toBeInTheDocument();
    expect(legendRows().at(-1)).toBe("Free | 0 MB");
  });

  describe("with an amount that has no reading", () => {
    test.each([null, -gb(4), Number.NaN, Number.POSITIVE_INFINITY])(
      "shows an amount of %s as not read, and never as zero",
      (bytes) => {
        render(
          <PlateBar
            label="Windows RAM"
            limit={gb(32)}
            segments={[
              { id: "chat", label: "sample-chat-12b", bytes: gb(12.9) },
              { id: "other", label: "Windows and programs", bytes, fill: "other" },
            ]}
          />,
        );
        expect(legendRows()).toEqual([
          "sample-chat-12b | 12.9 GB",
          "Windows and programs, held by another program | No reading yet",
          "Free, at most | 19.1 GB",
        ]);
        // No amount that cannot be right reaches the page, as a number.
        const bar = screen.getByRole("group", { name: "Windows RAM" });
        expect(bar.textContent).not.toMatch(/NaN|Infinity|-[\d.,]+\s(?:MB|GB)/);
      },
    );

    test("says that the sum is the least it can be", () => {
      render(
        <PlateBar
          label="Windows RAM"
          limit={gb(32)}
          segments={[
            { id: "chat", label: "sample-chat-12b", bytes: gb(12.9) },
            { id: "other", label: "Windows and programs", bytes: null, fill: "other" },
          ]}
        />,
      );
      expect(screen.getByText("At least 12.9 GB of 32 GB used")).toBeInTheDocument();
      expect(screen.queryByText("12.9 GB of 32 GB used")).not.toBeInTheDocument();
    });

    test("draws nothing for it, and draws the others to scale", () => {
      const { container } = render(
        <PlateBar
          label="Windows RAM"
          limit={gb(32)}
          segments={[
            { id: "other", label: "Windows and programs", bytes: null, fill: "other" },
            { id: "chat", label: "sample-chat-12b", bytes: gb(8) },
          ]}
        />,
      );
      const drawn = [...container.querySelectorAll<HTMLElement>('[style*="width"]')].map(
        (segment) => [segment.style.left, segment.style.width],
      );
      expect(drawn).toEqual([["0%", "25%"]]);
    });

    test("says that the sum is at least so far over the limit", () => {
      render(
        <PlateBar
          label="GPU memory share"
          limit={gb(16)}
          segments={[
            { id: "chat", label: "sample-chat-12b", bytes: gb(18) },
            { id: "ctx", label: "Context", bytes: Number.NaN, fill: "reserved" },
          ]}
        />,
      );
      expect(screen.getByText("At least 18 GB of 16 GB used")).toBeInTheDocument();
      expect(screen.getByText("At least 2 GB over the limit")).toBeInTheDocument();
    });

    test("keeps an amount of zero a reading", () => {
      render(
        <PlateBar
          label="GPU memory share"
          limit={gb(16)}
          segments={[{ id: "chat", label: "sample-chat-12b", bytes: 0 }]}
        />,
      );
      expect(screen.getByText("0 MB of 16 GB used")).toBeInTheDocument();
      expect(legendRows()).toEqual(["sample-chat-12b | 0 MB", "Free | 16 GB"]);
    });
  });

  test("shows no number for a limit that is not read yet", () => {
    render(<PlateBar label="Windows RAM" limit={null} />);
    const bar = screen.getByRole("group", { name: "Windows RAM" });
    expect(within(bar).getByText("No reading yet")).toBeInTheDocument();
    expect(within(bar).queryByRole("list")).not.toBeInTheDocument();
    expect(bar.textContent).not.toMatch(/[1-9]/);
  });

  test.each([0, -8, Number.NaN, Number.POSITIVE_INFINITY])(
    "shows a limit of %s as not read, because no limit has that value",
    (limit) => {
      render(<PlateBar label="Windows RAM" limit={limit} segments={segments} />);
      const bar = screen.getByRole("group", { name: "Windows RAM" });
      expect(within(bar).getByText("No reading yet")).toBeInTheDocument();
      expect(bar.textContent).not.toMatch(/NaN|Infinity|[0-9] of/);
      expect(within(bar).queryByRole("list")).not.toBeInTheDocument();
    },
  );

  test("keeps the legend a list for every screen reader", () => {
    render(<PlateBar label="GPU memory share" limit={gb(64)} segments={segments} />);
    const legend = screen.getByRole("list");
    expect(legend).toHaveAttribute("role", "list");
    expect(within(legend).getAllByRole("listitem")).toHaveLength(segments.length + 1);
  });

  test("the plate groups its bars under one name", () => {
    render(
      <Plate label="Memory">
        <PlateBar label="GPU memory share" limit={null} />
        <PlateBar label="Windows RAM" limit={null} />
      </Plate>,
    );
    const plate = screen.getByRole("group", { name: "Memory" });
    expect(within(plate).getAllByRole("group")).toHaveLength(2);
  });
});

describe("meterFill", () => {
  test.each([
    [0, 100, 0],
    [25, 100, 25],
    [3.2, 8.6, (3.2 / 8.6) * 100],
    [100, 100, 100],
    [150, 100, 100],
    [-5, 100, 0],
    [5, 0, 0],
    [5, -1, 0],
    [Number.NaN, 100, 0],
    [5, Number.NaN, 0],
    [5, Number.POSITIVE_INFINITY, 0],
  ])("fills %s of %s to %s percent", (value, max, expected) => {
    expect(meterFill(value, max)).toBeCloseTo(expected, 10);
  });
});

describe("Meter", () => {
  test("is a meter with a name and its value in words, a unit on each number", () => {
    render(<Meter label="Download" value={gb(3.2)} max={gb(8.6)} />);
    const meter = screen.getByRole("meter", { name: "Download" });
    expect(meter).toHaveAttribute("aria-valuenow", String(gb(3.2)));
    expect(meter).toHaveAttribute("aria-valuemax", String(gb(8.6)));
    expect(meter).toHaveAttribute("aria-valuetext", "3.2\u00a0GB of 8.6\u00a0GB");
    expect(screen.getByText("3.2 GB of 8.6 GB")).toBeInTheDocument();
  });

  test("shows each size in its own unit: MB below 1 GB", () => {
    render(<Meter label="Cache" value={310 * MB} max={gb(2)} />);
    expect(screen.getByText("310 MB of 2 GB")).toBeInTheDocument();
  });

  test("shows a small size as less than 1 MB, never as nothing", () => {
    render(<Meter label="Cache" value={2048} max={gb(2)} />);
    expect(screen.getByText("<1 MB of 2 GB")).toBeInTheDocument();
  });

  test("shows a small value that is not a size as less than a tenth", () => {
    render(<Meter label="Power" value={0.04} max={140} unit="W" />);
    expect(screen.getByText("<0.1 W of 140 W")).toBeInTheDocument();
  });

  test("puts the unit of the caller on each number, for a value that is not a size", () => {
    render(<Meter label="Power" value={41} max={140} unit="W" />);
    const meter = screen.getByRole("meter", { name: "Power" });
    expect(meter).toHaveAttribute("aria-valuenow", "41");
    expect(meter).toHaveAttribute("aria-valuemax", "140");
    expect(meter).toHaveAttribute("aria-valuetext", "41\u00a0W of 140\u00a0W");
    expect(screen.getByText("41 W of 140 W")).toBeInTheDocument();
  });

  test("groups the thousands of a large number", () => {
    render(<Meter label="Context" value={12345} max={32768} unit="tokens" />);
    expect(screen.getByText("12,345 tokens of 32,768 tokens")).toBeInTheDocument();
  });

  test("fills the bar to scale", () => {
    const { container } = render(<Meter label="Disk" value={gb(128)} max={gb(512)} />);
    expect(container.querySelector<HTMLElement>('[style*="width"]')?.style.width).toBe("25%");
  });

  test("shows a note under the bar", () => {
    render(
      <Meter label="Disk" value={gb(498)} max={gb(512)} tone="failure" note="A download does not fit." />,
    );
    expect(screen.getByText("A download does not fit.")).toBeInTheDocument();
  });

  test("names the level in words, beside the number", () => {
    const { rerender } = render(<Meter label="Disk" value={gb(498)} max={gb(512)} tone="failure" />);
    expect(screen.getByRole("img", { name: "Failure" })).toBeInTheDocument();
    rerender(<Meter label="Page file" value={gb(41)} max={gb(48)} tone="caution" />);
    expect(screen.getByRole("img", { name: "Caution" })).toBeInTheDocument();
    rerender(<Meter label="Download" value={gb(3.2)} max={gb(8.6)} />);
    expect(screen.queryByRole("img")).not.toBeInTheDocument();
  });

  test("fills the bar for a value past the reference, and still says the true number", () => {
    render(<Meter label="Page file" value={gb(52)} max={gb(48)} tone="failure" />);
    const meter = screen.getByRole("meter", { name: "Page file" });
    expect(meter).toHaveAttribute("aria-valuenow", String(gb(48)));
    expect(meter).toHaveAttribute("aria-valuemax", String(gb(48)));
    expect(meter).toHaveAttribute("aria-valuetext", "52\u00a0GB of 48\u00a0GB");
    expect(screen.getByText("52 GB of 48 GB")).toBeInTheDocument();
  });

  test("shows a value that is not read yet as such, without a number", () => {
    const { container } = render(<Meter label="Power" value={null} max={140} unit="W" note="From the sensor." />);
    expect(screen.getByText("Power")).toBeInTheDocument();
    expect(screen.getByText("No reading yet")).toBeInTheDocument();
    expect(screen.getByText("From the sensor.")).toBeInTheDocument();
    expect(screen.queryByRole("meter")).not.toBeInTheDocument();
    expect(container.textContent).not.toMatch(/[0-9]/);
  });

  test.each([
    [Number.NaN, 96],
    [-1, 96],
    [Number.POSITIVE_INFINITY, 96],
    [12, 0],
    [12, -4],
    [12, Number.NaN],
    [12, Number.POSITIVE_INFINITY],
  ])("shows a value of %s against %s as not read, and prints no number", (value, max) => {
    for (const unit of [undefined, "W"]) {
      const { container, unmount } = render(
        <Meter label="Windows RAM" value={value} max={max} tone="failure" {...(unit ? { unit } : {})} />,
      );
      expect(screen.getByText("No reading yet")).toBeInTheDocument();
      expect(screen.queryByRole("meter")).not.toBeInTheDocument();
      expect(screen.queryByRole("img")).not.toBeInTheDocument();
      expect(container.textContent).not.toMatch(/NaN|Infinity|[0-9]/);
      unmount();
    }
  });

  test("keeps a value of zero", () => {
    render(<Meter label="Download" value={0} max={gb(8.6)} />);
    expect(screen.getByRole("meter", { name: "Download" })).toHaveAttribute("aria-valuenow", "0");
    expect(screen.getByText("0 MB of 8.6 GB")).toBeInTheDocument();
  });
});
