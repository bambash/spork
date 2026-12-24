import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import type { Fetch } from "../../api/client";
import { ApiProvider } from "../../api/provider";
import { SESSION_KEY } from "../../api/session";
import { PrefsProvider } from "../../app/prefs";
import { signedInApi, testApi, type TestApi } from "../../test/api";
import { FakeDaemon, fakeUsageHour, fakeUsageRequest } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { Usage } from "./Usage";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

/**
 * A fetch that answers a clear with the error of a clear that left a file of
 * the history. The other routes go to the fake daemon.
 */
function clearLeavesFiles(daemon: FakeDaemon, files: string[]): Fetch {
  return (input, init) => {
    if (init.method?.toUpperCase() === "POST" && new URL(input, "http://spork.test").pathname === "/api/v1/usage/clear") {
      const body = {
        error: {
          code: "usage_not_cleared",
          message:
            "Spork emptied the request log and deleted each day of the usage history that it could. " +
            `It could not delete the file ${files[0]} in its home folder. ` +
            "Another program may hold the file. Close that program, and clear the usage again.",
          detail: { files },
        },
      };
      return Promise.resolve(
        new Response(JSON.stringify(body), { status: 503, headers: { "Content-Type": "application/json" } }),
      );
    }
    return daemon.fetch(input, init);
  };
}

/** Renders the Usage page signed in to a fake daemon, with fetch when it is given. */
async function renderUsage(daemon = new FakeDaemon(), fetch?: Fetch) {
  if (fetch === undefined) {
    current = await signedInApi(daemon);
  } else {
    window.localStorage.setItem(SESSION_KEY, daemon.newSession());
    current = testApi(daemon, { fetch });
    current.api.start();
    await settleUntil(() => current?.api.session.getState().kind === "signedIn" && current.api.stream.status() === "open");
  }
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
    expect(log).toHaveTextContent("13 tok/s");
    expect(log).toHaveTextContent("12.5 s");
    expect(log).toHaveTextContent("team-key");
    expect(within(log).getAllByText("OpenAI chat")).toHaveLength(2);
    expect(screen.getByText(/Reply speed is the output tokens after the first/)).toBeInTheDocument();
    expect(within(log).getByRole("columnheader", { name: "Reply speed" })).toBeInTheDocument();
  });

  test("shows the code of a failed request under its status", async () => {
    const daemon = new FakeDaemon();
    daemon.usageHours = [fakeUsageHour()];
    daemon.usageRequests = [
      fakeUsageRequest({ status: 500, code: "engine_error" }),
      fakeUsageRequest({ at: "2026-01-01T00:08:00Z" }),
    ];
    await renderUsage(daemon);

    const log = await screen.findByRole("table", { name: "The request log keeps the last 500 requests. Newest first." });
    const rows = within(log).getAllByRole("row");
    // The status cell holds the status and, for a failed request, its code on a line of its own.
    expect(within(rows[1] as HTMLElement).getAllByRole("cell")[3]?.textContent).toBe("500 engine_error");
    expect(within(rows[2] as HTMLElement).getAllByRole("cell")[3]?.textContent).toBe("200");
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

  test("says that a clear left a file, and names it", async () => {
    const daemon = new FakeDaemon();
    daemon.usageRequests = [fakeUsageRequest()];
    const file = String.raw`history\usage-2031-03-04.jsonl`;
    await renderUsage(daemon, clearLeavesFiles(daemon, [file]));
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Clear usage" }));
    const dialog = screen.getByRole("alertdialog", { name: "Clear the usage history?" });
    await user.click(within(dialog).getByRole("button", { name: "Clear" }));

    expect(await screen.findByText("Spork did not clear all of the usage history.")).toBeInTheDocument();
    expect(screen.getByText(new RegExp(`could not delete the file ${file.replace(/\\/g, "\\\\")}`))).toBeInTheDocument();
    expect(screen.queryByText("Cleared. The request log and the usage history are empty.")).not.toBeInTheDocument();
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
