import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { SESSION_KEY } from "../../api/session";
import type { GatewayKey } from "../../api/types.gen";
import { PrefsProvider } from "../../app/prefs";
import { testApi, type TestApi } from "../../test/api";
import { FakeDaemon } from "../../test/fakeDaemon";
import { settleUntil } from "../../test/sessionEnv";
import { formatDate } from "../../ui/format";
import { KeysCard } from "./KeysCard";

function answer(status: number, value: unknown): Response {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}

interface Refusal {
  readonly status: number;
  readonly code: string;
  readonly message: string;
  readonly field?: string;
}

function refused(refusal: Refusal): Response {
  const detail = refusal.field === undefined ? {} : { field: refusal.field };
  return answer(refusal.status, { error: { code: refusal.code, message: refusal.message, detail } });
}

/** The key routes in front of the fake daemon. Invented values; the value of a new key is not a real key. */
class FakeKeys {
  readonly daemon = new FakeDaemon();
  keys: GatewayKey[] = [];
  unavailable = false;
  postRefusal: Refusal | null = null;
  deleteRefusal: Refusal | null = null;
  readonly posts: unknown[] = [];
  readonly deletes: string[] = [];

  readonly fetch = async (input: string, init: RequestInit): Promise<Response> => {
    const url = new URL(input, "http://workbench.invalid");
    const method = init.method ?? "GET";
    const revoke = /^\/api\/v1\/gateway\/keys\/([^/]+)$/.exec(url.pathname);
    if (url.pathname !== "/api/v1/gateway/keys" && revoke === null) {
      return this.daemon.fetch(input, init);
    }
    await Promise.resolve();
    if (this.unavailable) {
      return answer(503, {
        error: {
          code: "not_available",
          message: "This Spork runs without the service that this route needs: gateway_keys.",
          detail: { feature: "gateway_keys" },
        },
      });
    }
    if (revoke !== null) {
      const id = revoke[1] ?? "";
      this.deletes.push(id);
      if (this.deleteRefusal) {
        return refused(this.deleteRefusal);
      }
      const gone = this.keys.find((k) => k.id === id);
      this.keys = this.keys.filter((k) => k.id !== id);
      return answer(200, gone);
    }
    if (method === "GET") {
      return answer(200, { keys: this.keys });
    }
    const body = JSON.parse(typeof init.body === "string" ? init.body : "{}") as { name: string; scope: string };
    this.posts.push(body);
    if (this.postRefusal) {
      return refused(this.postRefusal);
    }
    const key: GatewayKey = {
      id: "a1b2c3d4e5f6",
      name: body.name,
      scope: body.scope as GatewayKey["scope"],
      created_at: "2031-03-04T05:06:07Z",
      last_used_at: null,
    };
    this.keys = [...this.keys, key];
    return answer(201, { key, value: "example-value-not-a-key" });
  };
}

const CREATED = "2031-03-04T05:06:07Z";
const USED = "2031-03-05T05:06:07Z";

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
});

async function renderKeys(fake = new FakeKeys()) {
  window.localStorage.setItem(SESSION_KEY, fake.daemon.newSession());
  const made = testApi(fake.daemon, { fetch: fake.fetch });
  made.api.start();
  await settleUntil(() => made.api.session.getState().kind === "signedIn" && made.api.stream.status() === "open");
  current = made;
  const { hook } = memoryLocation({ path: "/settings" });
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={made.api}>
          <KeysCard />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return fake;
}

const twoKeys: GatewayKey[] = [
  { id: "a1b2c3d4e5f6", name: "ci-runner", scope: "inference", created_at: CREATED, last_used_at: null },
  { id: "b2c3d4e5f6a1", name: "nightly", scope: "inference+models", created_at: CREATED, last_used_at: USED },
];

describe("Settings: API keys", () => {
  test("lists the keys with scope, created and last used", async () => {
    const fake = new FakeKeys();
    fake.keys = twoKeys;
    await renderKeys(fake);
    const table = await screen.findByRole("table", { name: "API keys of the gateway" });
    expect(within(table).getByText("ci-runner")).toBeInTheDocument();
    expect(within(table).getByText("nightly")).toBeInTheDocument();
    expect(within(table).getByText("Inference")).toBeInTheDocument();
    expect(within(table).getByText("Inference and models")).toBeInTheDocument();
    expect(within(table).getByText("Never")).toBeInTheDocument();
    const created = formatDate(new Date(CREATED));
    expect(created).not.toBeNull();
    expect(within(table).getAllByText(created ?? "")).toHaveLength(2);
    expect(within(table).getByText(formatDate(new Date(USED)) ?? "")).toBeInTheDocument();
  });

  test("the table is stacked, and its actions keep their names", async () => {
    const fake = new FakeKeys();
    fake.keys = twoKeys;
    await renderKeys(fake);
    const table = await screen.findByRole("table", { name: "API keys of the gateway" });
    const row = within(table).getByRole("row", { name: /ci-runner/ });
    const labels = Array.from(row.children, (cell) => cell.querySelector('[aria-hidden="true"]')?.textContent);
    expect(labels).toEqual(["Name", "Scope", "Created", "Last used", "Actions"]);
    expect(within(row).getByRole("cell", { name: "Inference" })).toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "Revoke ci-runner" })).toBeInTheDocument();
  });

  test("creates a key and shows its value once", async () => {
    const fake = await renderKeys();
    const user = userEvent.setup();
    await screen.findByText("No key yet. Programs on this machine can use the gateway without a key.");
    await user.type(screen.getByRole("textbox", { name: "Name" }), "ci-runner");
    await user.click(screen.getByRole("radio", { name: "Inference and models" }));
    await user.click(screen.getByRole("button", { name: "Create key" }));
    await waitFor(() => expect(fake.posts).toEqual([{ name: "ci-runner", scope: "inference+models" }]));
    expect(await screen.findByText("Key ci-runner created")).toBeInTheDocument();
    expect(screen.getByText("example-value-not-a-key")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy" })).toBeInTheDocument();
    expect(screen.getByText(/Spork does not show it again/)).toBeInTheDocument();
    expect(await screen.findByText("ci-runner")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByText("example-value-not-a-key")).not.toBeInTheDocument();
    expect(screen.getByText("ci-runner")).toBeInTheDocument();
  });

  test("refuses an empty name without a request", async () => {
    const fake = await renderKeys();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Create key" }));
    expect(await screen.findByText("Type a name for the key.")).toBeInTheDocument();
    expect(fake.posts).toEqual([]);
  });

  test("shows a name error beside the name", async () => {
    const fake = await renderKeys();
    fake.postRefusal = {
      status: 400,
      code: "key_name_invalid",
      message: "The name of a key must have 1 to 64 characters and no control characters.",
      field: "name",
    };
    const user = userEvent.setup();
    const name = await screen.findByRole("textbox", { name: "Name" });
    await user.type(name, "ci-runner");
    await user.click(screen.getByRole("button", { name: "Create key" }));
    await waitFor(() => expect(name).toHaveAttribute("aria-invalid", "true"));
    expect(name).toHaveAccessibleDescription(/must have 1 to 64 characters/);
  });

  test("revokes a key after a confirm", async () => {
    const fake = new FakeKeys();
    fake.keys = [twoKeys[0] as GatewayKey];
    await renderKeys(fake);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Revoke ci-runner" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Revoke ci-runner?" });
    await user.click(within(dialog).getByRole("button", { name: "Keep" }));
    expect(fake.deletes).toEqual([]);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();

    await user.click(await screen.findByRole("button", { name: "Revoke ci-runner" }));
    const again = await screen.findByRole("alertdialog", { name: "Revoke ci-runner?" });
    await user.click(within(again).getByRole("button", { name: "Revoke" }));
    await waitFor(() => expect(fake.deletes).toEqual(["a1b2c3d4e5f6"]));
    await waitFor(() => expect(screen.queryByText("ci-runner")).not.toBeInTheDocument());
  });

  test("says why a revoke was refused", async () => {
    const fake = new FakeKeys();
    fake.keys = [twoKeys[0] as GatewayKey];
    fake.deleteRefusal = {
      status: 409,
      code: "key_last_on_lan",
      message: "This is the last API key, and the gateway address is one that other machines can reach.",
    };
    await renderKeys(fake);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Revoke ci-runner" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Revoke ci-runner?" });
    await user.click(within(dialog).getByRole("button", { name: "Revoke" }));
    expect(await screen.findByText("The key was not revoked.")).toBeInTheDocument();
    expect(screen.getByText(/This is the last API key/)).toBeInTheDocument();
    expect(screen.getByText("ci-runner")).toBeInTheDocument();
  });

  test("says when this Spork has no API keys", async () => {
    const fake = new FakeKeys();
    fake.unavailable = true;
    await renderKeys(fake);
    expect(await screen.findByText("API keys are not available")).toBeInTheDocument();
  });
});
