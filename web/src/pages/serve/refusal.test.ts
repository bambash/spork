import { describe, expect, it, test } from "vitest";

import { ApiError } from "../../api/errors";
import { BusyReasonStopUnconfirmed, CodeBusy, FailureStopFailed } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { fakeInstance } from "../../test/fakeDaemon";
import { failureText, holderOf, isBusy, refusalOver, refusalText } from "./refusal";
import type { LoadFailure } from "./swap";

const t: Translate = (key, vars) => translate(key, false, vars);

const advice = {
  code: "context_too_large",
  cause: "The context is larger than the model allows.",
  next_step: "Lower the context in the settings.",
  action: "",
  field_note: "",
  setting: "",
  certain: true,
  harmless_lines: [],
};

describe("refusal", () => {
  it("names a busy refusal", () => {
    expect(isBusy(new ApiError(409, CodeBusy, "busy", {}))).toBe(true);
    expect(isBusy(new ApiError(409, "other", "other", {}))).toBe(false);
    expect(isBusy(new Error("plain"))).toBe(false);
  });

  it("gives the cause and the next step of a refusal with advice", () => {
    const error = new ApiError(422, "refused", "The load was refused.", { advice });
    expect(refusalText(t, error)).toBe(
      `${advice.cause} ${t("serve.failed.nextStep")} ${advice.next_step}`,
    );
  });

  it("gives the message of the daemon for a refusal without advice", () => {
    expect(refusalText(t, new ApiError(422, "refused", "The load was refused.", {}))).toBe("The load was refused.");
  });

  it("gives the generic text for a plain error", () => {
    expect(refusalText(t, new Error("plain"))).toBe(t("request.unknownError"));
  });
});

describe("failureText", () => {
  const failed = (error: unknown, extra: Partial<LoadFailure> = {}): LoadFailure => ({
    model: "demo-chat-2",
    error,
    sentOptions: false,
    replaced: false,
    ...extra,
  });

  it("gives the busy title and the one-at-a-time text for a busy refusal", () => {
    expect(failureText(t, failed(new ApiError(409, CodeBusy, "busy", {})))).toEqual({
      title: t("serve.busy.title"),
      body: t("serve.oneAtATime"),
    });
  });

  it("names the load that runs when the daemon says which instance holds the engine", () => {
    const other = fakeInstance({ id: "i-other", state: "loading", model_name: "Other 2B" });
    const error = new ApiError(409, CodeBusy, "busy", { instance: "i-other" });
    expect(failureText(t, failed(error), [other])).toEqual({
      title: t("serve.busy.title"),
      body: t("models.load.busyLoading", { model: "Other 2B" }),
    });
  });

  it("keeps the one-at-a-time text when the named instance is ready", () => {
    const other = fakeInstance({ id: "i-other", state: "ready", model_name: "Other 2B" });
    const error = new ApiError(409, CodeBusy, "busy", { instance: "i-other" });
    expect(failureText(t, failed(error), [other])).toEqual({
      title: t("serve.busy.title"),
      body: t("serve.oneAtATime"),
    });
  });

  it("keeps the one-at-a-time text when the named instance is stopping", () => {
    const other = fakeInstance({ id: "i-other", state: "stopping", model_name: "Other 2B" });
    const error = new ApiError(409, CodeBusy, "busy", { instance: "i-other" });
    expect(failureText(t, failed(error), [other])).toEqual({
      title: t("serve.busy.title"),
      body: t("serve.oneAtATime"),
    });
  });

  it("does not name an unload as unconfirmed when the named instance is stopped without the failure stop_failed", () => {
    const other = fakeInstance({ id: "i-other", state: "stopped", model_name: "Other 2B", failure: null });
    const error = new ApiError(409, CodeBusy, "Invented reason.", { instance: "i-other" });
    const text = failureText(t, failed(error), [other]);
    expect(text.title).not.toBe(t("serve.stopFailed.title"));
    expect(text.body).not.toContain("could not confirm");
    expect(text.body).not.toBe(t("models.load.unloadFirst", { model: "Other 2B" }));
  });

  it("names the model whose unload is not confirmed", () => {
    const stuck = fakeInstance({
      id: "i-stuck",
      state: "stopped",
      model_name: "Stuck 1B",
      failure: { class: "stop", code: FailureStopFailed, message: "Invented.", log_tail: [], advice: null },
      stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
    });
    const error = new ApiError(409, CodeBusy, "busy", { instance: "i-stuck" });
    expect(failureText(t, failed(error), [stuck])).toEqual({
      title: t("serve.failed.load"),
      body: t("models.load.unloadFirstNoName", { model: "Stuck 1B" }),
    });
    // With the name of the model that was asked for, the text names it, and it differs from the notice's title.
    expect(failureText(t, failed(error), [stuck], "Tern 9B").body).toBe(
      t("models.load.unloadFirst", { model: "Stuck 1B", target: "Tern 9B" }),
    );
  });

  it("gives the reason of the daemon when the named instance has failed", () => {
    const failedOther = fakeInstance({ id: "i-other", state: "failed", model_name: "Other 2B" });
    const error = new ApiError(409, CodeBusy, "Invented reason.", { instance: "i-other" });
    expect(failureText(t, failed(error), [failedOther])).toEqual({
      title: t("serve.failed.load"),
      body: "Invented reason.",
    });
  });

  it("says to unload by hand for an older daemon that refuses the field replace", () => {
    const error = new ApiError(400, "invalid_json", "bad field", { field: "replace" });
    expect(failureText(t, failed(error, { replaced: true }))).toEqual({
      title: t("serve.failed.load"),
      body: t("models.load.olderDaemon"),
    });
  });

  it("uses the settings title for a refusal of a load with options", () => {
    const error = new ApiError(422, "refused", "The load was refused.", {});
    expect(failureText(t, failed(error, { sentOptions: true }))).toEqual({
      title: t("serve.settings.loadFailed"),
      body: "The load was refused.",
    });
  });
});

describe("a refusal for an unconfirmed stop", () => {
  const failed = (error: unknown): LoadFailure => ({ model: "demo-chat-2", error, sentOptions: false, replaced: false });
  const stuck = fakeInstance({
    id: "i-stuck",
    state: "stopped",
    model_name: "Stuck 1B",
    failure: { class: "stop", code: FailureStopFailed, message: "Invented.", log_tail: [], advice: null },
    stop_unconfirmed: { retrying: false, message: "The engine did not stop." },
  });
  const busy = new ApiError(409, CodeBusy, "Spork could not confirm the end.", {
    instance: "i-stuck",
    reason: BusyReasonStopUnconfirmed,
  });
  const failureOf = { class: "unknown", code: "load_failed", message: "The load failed.", log_tail: [], advice: null };

  it("asks to unload the model again, and does not offer a process", () => {
    const text = failureText(t, failed(busy), [stuck]);
    expect(text.title).toBe(t("serve.failed.load"));
    expect(text.title).not.toBe(t("serve.stopFailed.title"));
    expect(text.body).toBe(t("models.load.unloadFirstNoName", { model: "Stuck 1B" }));
    expect(text.body).toContain("Unload again");
    expect(text.body).not.toMatch(/kill|process|end it/i);
  });

  it("gives the message of the daemon when the stuck instance is no longer listed", () => {
    expect(failureText(t, failed(busy), [])).toEqual({
      title: t("serve.stopFailed.title"),
      body: "Spork could not confirm the end.",
    });
  });

  test.each([
    ["stopped cleanly", fakeInstance({ id: "i-stuck", state: "stopped", failure: null }), false, true],
    ["still stuck", stuck, false, false],
    ["active", fakeInstance({ id: "i-stuck", state: "ready" }), false, false],
    ["failed without the reason", fakeInstance({ id: "i-stuck", state: "failed", failure: failureOf }), false, false],
    ["failed with the reason", fakeInstance({ id: "i-stuck", state: "failed", failure: failureOf }), true, true],
  ])("refusalOver for an instance that is %s", (_name, instance, withReason, expected) => {
    const error = withReason ? busy : new ApiError(409, CodeBusy, "Invented reason.", { instance: "i-stuck" });
    expect(refusalOver(failed(error), [instance])).toBe(expected);
  });

  it("is not over when the named instance is not listed", () => {
    expect(refusalOver(failed(busy), [])).toBe(false);
  });

  it("is not over when the error is not busy", () => {
    expect(refusalOver(failed(new Error("plain")), [fakeInstance({ id: "i-stuck", state: "stopped" })])).toBe(false);
  });

  it("holds the instance that is stuck or active, and no other", () => {
    expect(holderOf(failed(busy), [stuck])).toBe(stuck);
    expect(holderOf(failed(busy), [fakeInstance({ id: "i-stuck", state: "ready" })])?.state).toBe("ready");
    expect(holderOf(failed(busy), [fakeInstance({ id: "i-stuck", state: "failed" })])).toBeNull();
    expect(holderOf(failed(new Error("plain")), [stuck])).toBeNull();
  });
});
