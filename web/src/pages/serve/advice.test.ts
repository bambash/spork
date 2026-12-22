import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import { actionHref, isAdvice, refusalAdvice } from "./advice";

const NEW_ISSUE = "https://github.com/example/spork/issues/new";

const valid = {
  code: "setting_refused",
  certain: true,
  cause: "The engine refused the launch setting context.",
  next_step: "Open the launch settings and load again.",
  action: "launch_settings",
  field_note: "FN-37",
  setting: "context",
  harmless_lines: [],
};

describe("advice", () => {
  test("actionHref maps every action", () => {
    const cases: [string, string | undefined, string | null][] = [
      ["doctor", undefined, "/doctor"],
      ["engines", undefined, "/models/engines"],
      ["models", undefined, "/models"],
      ["report", NEW_ISSUE, NEW_ISSUE],
      ["report", "http://example.invalid/x", null],
      ["report", undefined, null],
      ["report", "", null],
      ["load_again", undefined, null],
      ["launch_settings", undefined, null],
      ["", undefined, null],
      ["reboot_machine", undefined, null],
    ];
    for (const [action, reportUrl, want] of cases) {
      expect(actionHref(action, reportUrl), `action ${action} with ${reportUrl}`).toBe(want);
    }
  });

  test("isAdvice accepts the advice of the daemon and rejects other shapes", () => {
    expect(isAdvice(valid)).toBe(true);
    expect(isAdvice(null)).toBe(false);
    expect(isAdvice([])).toBe(false);
    expect(isAdvice({ ...valid, code: 1 })).toBe(false);
    expect(isAdvice({ ...valid, certain: "yes" })).toBe(false);
    expect(isAdvice({ ...valid, harmless_lines: "0" })).toBe(false);
    expect(isAdvice({ ...valid, harmless_lines: [0, "1"] })).toBe(false);
    expect(isAdvice({ ...valid, report_url: 7 })).toBe(false);
  });

  test("refusalAdvice reads the advice of a refusal and gives none for a malformed one", () => {
    const ok = new ApiError(422, "launch_refused", "refused", { advice: valid });
    expect(refusalAdvice(ok)).toEqual(valid);

    const malformed = new ApiError(422, "launch_refused", "refused", { advice: { code: 1 } });
    expect(refusalAdvice(malformed)).toBeNull();

    const none = new ApiError(422, "launch_refused", "refused", {});
    expect(refusalAdvice(none)).toBeNull();
    expect(refusalAdvice(new Error("plain"))).toBeNull();
  });
});
