import { describe, expect, it } from "vitest";

import { ApiError } from "../../api/errors";
import { CodeBusy } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { isBusy, refusalText } from "./refusal";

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
