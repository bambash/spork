import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeUsageHour, fakeUsageRequest } from "../../test/fakeDaemon";
import { Usage } from "./Usage";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/** Renders the Usage page signed in to a fake daemon. */
async function renderUsage(daemon = new FakeDaemon()) {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/usage" });
  return render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Usage />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
}

/** The cell text of a table row, with the no-break spaces read as spaces. */
function cellsOf(row: HTMLElement): string[] {
  return within(row)
    .getAllByRole("cell", { hidden: true })
    .map((cell) => (cell.textContent ?? "").replaceAll("\u00a0", " "));
}

describe("Usage page", () => {
  test("shows the totals, the tokens by model and the request log", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHours = [
      fakeUsageHour(),
      fakeUsageHour({
        hour: "2026-01-01T01:00:00Z", model: "other-chat", requests: 1, errors: 0,
        prompt_tokens: 20, cached_tokens: 0, output_tokens: 80, seconds: 3,
        decode_requests: 0, decode_tokens: 0, decode_seconds: 0,
      }),
    ];
    daemon.usageRequests = [
      fakeUsageRequest(),
      fakeUsageRequest({
        at: "2026-01-01T00:08:00Z", first_token_seconds: null, decode_tokens_per_second: null,
        load_wait_seconds: 12.5, key_name: "team-key",
      }),
    ];
    await renderUsage(daemon);

    const totals = await screen.findByRole("region", { name: "Totals" });
    expect(within(totals).getByText("Requests").closest("div")?.querySelector("dd")?.textContent).toBe("5");
    expect(within(totals).getByText("Prompt tokens").closest("div")?.querySelector("dd")?.textContent).toBe("500");
    expect(within(totals).getByText("Output tokens").closest("div")?.querySelector("dd")?.textContent).toBe("200");
    expect(within(totals).getByText("Cache efficiency").closest("div")?.querySelector("dd")?.textContent).toBe("48%");
    // The one model with a streamed reply has 98 tokens over 2.45 seconds; the total is the same speed.
    expect(within(totals).getByText("Reply speed").closest("div")?.querySelector("dd")?.textContent?.replaceAll("\u00a0", " ")).toBe("40 tok/s");

    const models = screen.getByRole("table", { name: "Tokens by model in the chosen span" });
    const rows = within(models).getAllByRole("row");
    expect(cellsOf(rows[1] as HTMLElement)).toContain("85%");
    expect(rows[1]).toHaveTextContent("demo-chat");
    expect(rows[2]).toHaveTextContent("other-chat");
    expect(rows[2]).toHaveTextContent("14%");
    // The column is the reply speed of each model: a model with no streamed reply shows None.
    expect(within(models).getByRole("columnheader", { name: "Reply speed" })).toBeInTheDocument();
    expect(cellsOf(rows[1] as HTMLElement)).toContain("40 tok/s");
    expect(cellsOf(rows[2] as HTMLElement)).toContain("None");

    const log = screen.getByRole("table", { name: "The request log keeps the last 500 requests. Newest first." });
    expect(log).toHaveTextContent("12.5 tok/s");
    expect(log).toHaveTextContent("12.5 s");
    expect(log).toHaveTextContent("team-key");
    expect(within(log).getAllByText("OpenAI chat")).toHaveLength(2);
    expect(screen.getByText(/Reply speed is the output tokens after the first/)).toBeInTheDocument();
    expect(within(log).getByRole("columnheader", { name: "Reply speed" })).toBeInTheDocument();
  });

  test("reads the chosen span", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHours = [fakeUsageHour()];
    await renderUsage(daemon);
    await screen.findByRole("region", { name: "Totals" });

    const spanOf = (params: URLSearchParams) =>
      Date.parse(params.get("to") ?? "") - Date.parse(params.get("from") ?? "");
    const day = 24 * 60 * 60 * 1000;
    expect(spanOf(daemon.usageHistoryQueries[0] as URLSearchParams)).toBeLessThanOrEqual(day);

    const user = userEvent.setup();
    await user.click(screen.getByRole("radio", { name: "7 days" }));
    await waitFor(() => {
      const last = daemon.usageHistoryQueries[daemon.usageHistoryQueries.length - 1];
      expect(last && spanOf(last)).toBeGreaterThan(6 * day);
    });
  });

  test("shows the empty state when there is nothing", async () => {
    await renderUsage(new FakeDaemon());
    expect(await screen.findByText("No requests yet")).toBeInTheDocument();
  });

  test("says when the history is off", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHistoryEnabled = false;
    daemon.usageRequests = [fakeUsageRequest()];
    await renderUsage(daemon);
    expect(await screen.findByText("The usage history is off")).toBeInTheDocument();
    expect(screen.getByText("spork config set history.enabled true")).toBeInTheDocument();
  });

  test("clears after the confirm", async () => {
    const daemon = new FakeDaemon();
    daemon.usageRequests = [fakeUsageRequest()];
    await renderUsage(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Clear usage" }));
    const dialog = screen.getByRole("alertdialog", { name: "Clear the usage history?" });
    await user.click(within(dialog).getByRole("button", { name: "Clear" }));

    expect(await screen.findByText("No requests yet")).toBeInTheDocument();
    expect(daemon.usageClears).toBe(1);
    expect(screen.getByText("Cleared. The request log and the usage history are empty.")).toBeInTheDocument();
  });

  test("keeps everything after Cancel", async () => {
    const daemon = new FakeDaemon();
    daemon.usageRequests = [fakeUsageRequest()];
    await renderUsage(daemon);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Clear usage" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Cancel" }));

    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(daemon.usageClears).toBe(0);
  });

  test("says when the service is not available", async () => {
    const daemon = new FakeDaemon();
    daemon.usageService = "off";
    await renderUsage(daemon);
    expect(await screen.findByText("Usage is not available")).toBeInTheDocument();
  });
});
