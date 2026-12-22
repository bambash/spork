import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { translate, type Translate } from "../../strings";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeBenchRun, fakeInstance } from "../../test/fakeDaemon";
import { formatAmount } from "../../ui/format";
import { Bench } from "./Bench";

const literal: Translate = (key, vars) => translate(key, true, vars);

/**
 * The text of a speed, as the page writes it. The text matchers of the test
 * library read a no-break space as a space, so the expected text does too.
 */
function rate(value: number): string {
  return literal("amount.unit", { amount: formatAmount(value), unit: "tok/s" }).replace(/\u00a0/g, " ");
}

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.restoreAllMocks();
});

/** Renders the Bench page signed in to a fake daemon. */
async function renderBench(daemon = new FakeDaemon()): Promise<FakeDaemon> {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/bench" });
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Bench />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return daemon;
}

describe("the Bench page", () => {
  test("says that nothing is loaded and links to Models", async () => {
    await renderBench();
    expect(await screen.findByText("Nothing is loaded")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Load a model on the Models page" })).toHaveAttribute("href", "/models");
    expect(screen.queryByRole("button", { name: "Start benchmark" })).not.toBeInTheDocument();
  });

  test("starts a run on the loaded model, shows its progress, and cancels it", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.instances = [
      fakeInstance({ state: "ready", ready_at: "2026-01-01T00:00:05Z", load_seconds: 5 }),
    ];
    await renderBench(daemon);

    expect(await screen.findByText(/Demo Chat 1B/)).toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Start benchmark" }));

    const progress = await screen.findByRole("status", { name: "Benchmark progress" });
    expect(within(progress).getByText("Step 1 of 7: warm-up, not counted", { exact: false })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Cancel benchmark" }));
    await waitFor(() => expect(daemon.benchRunning).toBeNull());
    await waitFor(() =>
      expect(screen.queryByRole("status", { name: "Benchmark progress" })).not.toBeInTheDocument(),
    );
    expect(await screen.findByText("This benchmark did not finish.")).toBeInTheDocument();
    expect(screen.getByText("The benchmark was cancelled.")).toBeInTheDocument();
  });

  test("shows the last result by case with the medians and the warm-up apart", async () => {
    const daemon = new FakeDaemon();
    daemon.benchRuns = [fakeBenchRun()];
    await renderBench(daemon);

    const cases = await screen.findByRole("table", { name: "Results by case" });
    const medianRow = within(cases)
      .getAllByRole("row")
      .find((row) => row.textContent?.includes("Median") && row.textContent.includes("Conversation turn"));
    expect(medianRow).toBeDefined();
    expect(medianRow).toHaveTextContent(rate(25));

    const promptMedian = within(cases)
      .getAllByRole("row")
      .find((row) => row.textContent?.includes("Median") && row.textContent.includes("Prompt of"));
    expect(promptMedian).toHaveTextContent("Not measured");

    const warmup = screen.getByRole("table", { name: "Warm-up, not counted in the medians" });
    expect(within(warmup).getByText(rate(20))).toBeInTheDocument();
  });

  test("names the machine and the settings with every speed", async () => {
    const daemon = new FakeDaemon();
    daemon.benchRuns = [fakeBenchRun()];
    await renderBench(daemon);

    const sentence = await screen.findByText(/^Measured on Example Laptop 14/);
    expect(sentence).toHaveTextContent("Fake engine 0.0.1");
    expect(sentence).toHaveTextContent("context 8192");

    const history = screen.getByRole("table", { name: "Saved benchmarks, newest first" });
    const row = within(history).getAllByRole("row")[1];
    expect(row).toHaveTextContent("Example Laptop 14");
    expect(row).toHaveTextContent("Fake engine 0.0.1");
    expect(row).toHaveTextContent("context 8192");
  });

  test("lists the history and compares two results side by side", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const first = fakeBenchRun();
    const base = fakeBenchRun();
    const second = fakeBenchRun({
      id: "b-20260102-000000-0a0b0c0e",
      started_at: "2026-01-02T00:00:00Z",
      cases: base.cases.slice(0, 1).map((item) => ({
        ...item,
        median: { ...item.median, decode_tokens_per_second: 30 },
      })),
    });
    daemon.benchRuns = [second, first];
    await renderBench(daemon);

    const history = await screen.findByRole("table", { name: "Saved benchmarks, newest first" });
    expect(within(history).getAllByRole("row")).toHaveLength(3);

    await user.selectOptions(screen.getByLabelText("First result"), first.id);
    await user.selectOptions(screen.getByLabelText("Second result"), second.id);

    const compare = await screen.findByRole("table", { name: "Medians of the two results by case" });
    expect(within(compare).getByText(rate(25))).toBeInTheDocument();
    expect(within(compare).getByText(rate(30))).toBeInTheDocument();
    expect(screen.getByText(/^First: Measured on Example Laptop 14/)).toBeInTheDocument();
    expect(screen.getByText(/^Second: Measured on Example Laptop 14/)).toBeInTheDocument();
  });

  test("says when the bench is not available", async () => {
    const daemon = new FakeDaemon();
    daemon.bench = "off";
    await renderBench(daemon);
    expect(await screen.findByText("Bench is not available")).toBeInTheDocument();
  });

  test("shows the message of a start that the daemon refused because a run holds the bench", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", ready_at: "2026-01-01T00:00:05Z", load_seconds: 5 })];
    await renderBench(daemon);
    const start = await screen.findByRole("button", { name: "Start benchmark" });

    // Another run starts after this page read the list, so the daemon refuses.
    daemon.benchRunning = fakeBenchRun({ state: "running", ended_at: null });
    await user.click(start);

    expect(await screen.findByText("The benchmark did not start.")).toBeInTheDocument();
    expect(
      screen.getByText("A benchmark runs already. Wait until it ends, or cancel it, and start again."),
    ).toBeInTheDocument();
  });

  test("shows the message of a start that the daemon refused because no model is loaded", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.instances = [fakeInstance({ state: "ready", ready_at: "2026-01-01T00:00:05Z", load_seconds: 5 })];
    await renderBench(daemon);
    const start = await screen.findByRole("button", { name: "Start benchmark" });

    // The model stops after this page read the fleet, so the daemon refuses.
    daemon.instances = [fakeInstance({ state: "stopped" })];
    await user.click(start);

    expect(await screen.findByText("The benchmark did not start.")).toBeInTheDocument();
    expect(screen.getByText("No model is loaded, so there is nothing to measure.")).toBeInTheDocument();
  });

  test("says that a run which has ended is being saved, and offers no cancel", async () => {
    const daemon = new FakeDaemon();
    daemon.benchRunning = fakeBenchRun({ state: "done" });
    await renderBench(daemon);

    expect(await screen.findByText("Saving the result")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Cancel benchmark" })).not.toBeInTheDocument();
    expect(screen.queryByRole("status", { name: "Benchmark progress" })).not.toBeInTheDocument();
  });

  test("shows the message of a cancel that the daemon refused because the run has ended", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.benchRunning = fakeBenchRun({
      state: "running",
      ended_at: null,
      warmup: null,
      progress: { step: 1, steps: 7, case: "conversation", run: 0, runs: 3 },
    });
    daemon.benchCancelRefused = true;
    await renderBench(daemon);

    await user.click(await screen.findByRole("button", { name: "Cancel benchmark" }));

    expect(await screen.findByText("The benchmark was not cancelled.")).toBeInTheDocument();
    expect(screen.getByText("This benchmark has ended, so it cannot be cancelled.")).toBeInTheDocument();
  });
});

/** Returns the region that a disclosure button controls, which holds the details of the result. */
function detailsOf(button: HTMLElement): HTMLElement {
  const region = document.getElementById(button.getAttribute("aria-controls") ?? "");
  if (!region) {
    throw new Error("the details are not linked to their button");
  }
  return region;
}

/** A run on a laptop with memory shared by the CPU and the GPU, saved with the system. Invented values. */
const sharedRun = (overrides: Partial<ReturnType<typeof fakeBenchRun>> = {}) =>
  fakeBenchRun({
    machine: {
      maker: "Example Maker", product: "Example Laptop 14", gpu: "Example GPU",
      driver_version: "600.01", gpu_memory_share_bytes: 64 * 2 ** 30,
      os: "windows", arch: "arm64", wsl2: false, ram_bytes: 128 * 2 ** 30, memory_kind: "unified",
    },
    ...overrides,
  });

describe("the machine of a result", () => {
  test("shows the machine of the last result in a closed section, and opens it", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.benchRuns = [sharedRun()];
    await renderBench(daemon);

    const button = await screen.findByRole("button", { name: "Machine of this result" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    const group = detailsOf(button);
    expect(group).not.toBeVisible();

    await user.click(button);
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(within(group).getByText("System").closest("div")).toHaveTextContent("Windows, Arm64");
    expect(within(group).getByText("Kind of memory").closest("div")).toHaveTextContent("Unified: the CPU and the GPU share it");
  });

  test("reads Not recorded for the system, RAM and kind of memory of an older result", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.benchRuns = [fakeBenchRun()];
    await renderBench(daemon);

    const button = await screen.findByRole("button", { name: "Machine of this result" });
    await user.click(button);
    const group = detailsOf(button);
    for (const label of ["System", "RAM", "Kind of memory"]) {
      expect(within(group).getByText(label).closest("div")).toHaveTextContent("Not recorded");
    }
  });

  test("marks two results from different machines in words, outside the table", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const tower = fakeBenchRun({
      id: "b-20260102-000000-0a0b0c0e",
      started_at: "2026-01-02T00:00:00Z",
      machine: {
        maker: "Example Maker", product: "Example Tower 1", gpu: "Example GPU 16",
        driver_version: "600.01", gpu_memory_share_bytes: 16 * 2 ** 30,
        os: "linux", arch: "amd64", wsl2: false, ram_bytes: 64 * 2 ** 30, memory_kind: "discrete",
      },
    });
    daemon.benchRuns = [tower, sharedRun()];
    await renderBench(daemon);

    await user.selectOptions(await screen.findByLabelText("First result"), tower.id);
    await user.selectOptions(screen.getByLabelText("Second result"), sharedRun().id);

    const title = await screen.findByText("Different machines");
    expect(title.closest("table")).toBeNull();
    expect(screen.getByText(/^GPU: Example GPU 16 \(first\), Example GPU \(second\)$/)).toBeInTheDocument();
    expect(screen.getByText("System: Linux, x86-64 (first), Windows, Arm64 (second)")).toBeInTheDocument();
    expect(document.body.textContent ?? "").not.toContain("amd64");

    // The last result is the tower, a Linux run on x86-64.
    const button = screen.getByRole("button", { name: "Machine of this result" });
    await user.click(button);
    expect(within(detailsOf(button)).getByText("System").closest("div")).toHaveTextContent("Linux, x86-64");
  });

  test("marks two memory splits of one laptop as a different system or memory", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const split = sharedRun({
      id: "b-20260102-000000-0a0b0c0e",
      started_at: "2026-01-02T00:00:00Z",
      machine: { ...sharedRun().machine, ram_bytes: 96 * 2 ** 30, gpu_memory_share_bytes: 32 * 2 ** 30 },
    });
    daemon.benchRuns = [split, sharedRun()];
    await renderBench(daemon);

    await user.selectOptions(await screen.findByLabelText("First result"), split.id);
    await user.selectOptions(screen.getByLabelText("Second result"), sharedRun().id);

    expect(await screen.findByText("Different system or memory")).toBeInTheDocument();
    expect(screen.queryByText("Different machines")).toBeNull();
  });

  test("shows no mark for two results of one machine", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const second = sharedRun({ id: "b-20260102-000000-0a0b0c0e", started_at: "2026-01-02T00:00:00Z" });
    daemon.benchRuns = [second, sharedRun()];
    await renderBench(daemon);

    await user.selectOptions(await screen.findByLabelText("First result"), sharedRun().id);
    await user.selectOptions(screen.getByLabelText("Second result"), second.id);

    await screen.findByRole("table", { name: "Medians of the two results by case" });
    expect(screen.queryByText("Different machines")).toBeNull();
    expect(screen.queryByText("Different system or memory")).toBeNull();
  });
});

/** Two finished runs, newest first, with invented IDs. */
function finishedRuns(): [newest: ReturnType<typeof fakeBenchRun>, older: ReturnType<typeof fakeBenchRun>] {
  return [
    fakeBenchRun({ id: "b-20260102-000000-00000002", started_at: "2026-01-02T00:00:00Z" }),
    fakeBenchRun({ id: "b-20260101-000000-00000001", started_at: "2026-01-01T00:00:00Z" }),
  ];
}

describe("the device report", () => {
  test("makes a device report of the newest finished result by default", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const [newest, older] = finishedRuns();
    daemon.benchRuns = [newest!, older!];
    await renderBench(daemon);

    const boxes = await screen.findAllByRole("checkbox");
    expect(boxes[0]).toBeChecked();
    expect(boxes[1]).not.toBeChecked();

    await user.click(screen.getByRole("button", { name: "Make the report" }));

    await waitFor(() => expect(daemon.benchReportBodies).toEqual([{ runs: [newest!.id] }]));
    expect(await screen.findByLabelText("Device report text")).toHaveTextContent("Invented report of Example Laptop 14.");
    expect(screen.getByRole("link", { name: /^Open the device report form/ })).toHaveAttribute(
      "href",
      daemon.benchReport.form_url,
    );
    expect(
      screen.getByText(
        "Spork sends the report nowhere. The link opens GitHub in your browser with the fields filled in, so the report text goes to GitHub when the link opens.",
      ),
    ).toBeInTheDocument();
  });

  test("sends every picked result, newest first", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    const [newest, older] = finishedRuns();
    daemon.benchRuns = [newest!, older!];
    await renderBench(daemon);

    const boxes = await screen.findAllByRole("checkbox");
    await user.click(boxes[1]!);
    await user.click(screen.getByRole("button", { name: "Make the report" }));

    await waitFor(() => expect(daemon.benchReportBodies).toEqual([{ runs: [newest!.id, older!.id] }]));
  });

  test("copies the report", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.benchRuns = [finishedRuns()[0]];
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    await renderBench(daemon);

    await user.click(await screen.findByRole("button", { name: "Make the report" }));
    await user.click(await screen.findByRole("button", { name: "Copy the report as text" }));

    expect(writeText).toHaveBeenCalledWith(daemon.benchReport.markdown);
    expect(await screen.findByRole("button", { name: "Copied" })).toBeInTheDocument();
  });

  test("selects the report when the browser refuses the clipboard", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.benchRuns = [finishedRuns()[0]];
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("denied"));
    await renderBench(daemon);

    await user.click(await screen.findByRole("button", { name: "Make the report" }));
    await user.click(await screen.findByRole("button", { name: "Copy the report as text" }));

    expect(await screen.findByText("Selected. Copy it with Ctrl+C.")).toBeInTheDocument();
  });

  test("says when the form cannot hold every field", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.benchRuns = [finishedRuns()[0]];
    daemon.benchReport.form_complete = false;
    await renderBench(daemon);

    await user.click(await screen.findByRole("button", { name: "Make the report" }));

    expect(await screen.findByText("Some fields are empty")).toBeInTheDocument();
  });

  test("shows the refusal of the report", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.benchRuns = [finishedRuns()[0]];
    daemon.benchReportRefused = true;
    await renderBench(daemon);

    await user.click(await screen.findByRole("button", { name: "Make the report" }));

    expect(await screen.findByText("The report could not be made.")).toBeInTheDocument();
    expect(screen.getByText(/did not finish, so a device report cannot hold it/)).toBeInTheDocument();
  });

  test("makes a report without finished results", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.benchRuns = [];
    await renderBench(daemon);

    expect(await screen.findByText("No benchmark has finished yet. The report then names the machine alone.")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Make the report" }));

    await waitFor(() => expect(daemon.benchReportBodies).toEqual([{ runs: [] }]));
  });

  test("drops an old report when a tick changes", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.benchRuns = [finishedRuns()[0]];
    await renderBench(daemon);

    await user.click(await screen.findByRole("button", { name: "Make the report" }));
    expect(await screen.findByLabelText("Device report text")).toBeInTheDocument();

    await user.click(screen.getByRole("checkbox"));

    await waitFor(() => expect(screen.queryByLabelText("Device report text")).not.toBeInTheDocument());
  });
});
