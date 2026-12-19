import { describe, expect, test } from "vitest";

import { finishTest, markSecret, recordingFetch, setFetchHandler } from "./fetchLog";

// The record is what the checks after each test rely on. These tests show
// that it finds a leak, so a green run means something.
describe("the record of the test run", () => {
  test("finds a secret in the address of a fetch call", async () => {
    markSecret("fixture-secret-in-an-address");
    setFetchHandler(async () => new Response(null, { status: 204 }));
    await recordingFetch("/api/v1/meta?t=fixture-secret-in-an-address", { method: "GET" });
    expect(finishTest()).toEqual(["the address of a fetch call holds a secret: GET"]);
  });

  test("finds a secret in a console call, also inside an error", () => {
    markSecret("fixture-secret-in-the-console");
    console.error({ note: "fixture-secret-in-the-console" });
    console.warn(new Error("fixture-secret-in-the-console"));
    expect(finishTest()).toEqual(["a console call holds a secret", "a console call holds a secret"]);
  });

  test("fails a call without a handler, so no test reaches the network", async () => {
    await expect(recordingFetch("/api/v1/ping", { method: "GET" })).rejects.toThrow(/without a handler/);
  });

  test("finds nothing when the secret stays in the header", async () => {
    markSecret("fixture-secret-in-a-header");
    setFetchHandler(async () => new Response(null, { status: 204 }));
    await recordingFetch("/api/v1/meta", {
      method: "GET",
      headers: { Authorization: "Bearer fixture-secret-in-a-header" },
    });
    expect(finishTest()).toEqual([]);
  });
});
