import { describe, expect, test } from "vitest";

import { ApiError } from "../../api/errors";
import type { DoctorReport } from "../../api/types.gen";
import { translate, type Translate } from "../../strings";
import { fakeDoctorReport, fakeFix, fakeOkFinding, fakeWarnFinding } from "../../test/fakeDaemon";
import { attentionFindings, countByStatus, gradeOf, isTokenInvalid, reportText, statusView } from "./report";

const literal: Translate = (key, vars) => translate(key, true, vars);

describe("gradeOf", () => {
  test.each([
    ["A", "A"],
    ["B", "B"],
    ["C", "C"],
    ["D", null],
    ["", null],
  ])("reads %j as %j", (value, grade) => {
    expect(gradeOf(value)).toBe(grade);
  });
});

describe("statusView", () => {
  test.each([
    ["ok", "good", "OK"],
    ["info", "info", "Information"],
    ["warn", "caution", "Warning"],
    ["fail", "failure", "Failed"],
    ["later", "neutral", "Unknown status"],
  ])("shows %s with the tone %s and the word %s", (status, tone, word) => {
    const view = statusView(status);
    expect(view.tone).toBe(tone);
    expect(literal(view.text)).toBe(word);
  });
});

describe("countByStatus", () => {
  test("counts the findings of every group, with a zero for a status that has none", () => {
    expect(countByStatus(fakeDoctorReport())).toEqual({ fail: 0, warn: 1, info: 0, ok: 1 });
  });
});

describe("attentionFindings", () => {
  test("is empty without a report", () => {
    expect(attentionFindings(undefined)).toEqual([]);
  });

  test("lists the failures first, then the warnings, and leaves out ok and info", () => {
    const failed = { ...fakeWarnFinding, check: "sample.fail", status: "fail" };
    const noted = { ...fakeOkFinding, check: "sample.note", status: "info" };
    const report: DoctorReport = fakeDoctorReport({
      groups: [
        { id: "one", title: "One", findings: [fakeWarnFinding, fakeOkFinding] },
        { id: "two", title: "Two", findings: [noted, failed] },
      ],
    });
    expect(attentionFindings(report).map((finding) => finding.check)).toEqual(["sample.fail", "sample.switch"]);
  });
});

describe("isTokenInvalid", () => {
  test("is true only for the code fix_token_invalid", () => {
    expect(isTokenInvalid(new ApiError(400, "fix_token_invalid", "Preview the fix again.", {}))).toBe(true);
    expect(isTokenInvalid(new ApiError(500, "internal_error", "Spork could not apply the fix.", {}))).toBe(false);
    expect(isTokenInvalid(new Error("other"))).toBe(false);
  });
});

describe("reportText", () => {
  test("writes the report as plain text, with every detail of every finding", () => {
    expect(reportText(fakeDoctorReport(), literal)).toBe(
      [
        "Spork doctor report",
        "Ran at 2026-01-01T12:00:00Z",
        "Grade B: One finding needs a look.",
        "",
        "Spork itself",
        "  [OK] Sample folder: The sample folder can be written.",
        "    sample.folder: /home/sample/.spork",
        "",
        "This machine",
        "  [Warning] Sample switch: The sample switch is off.",
        "    Models load faster with the sample switch on. The fix turns it on.",
        "    sample.switch: off",
        "    Field notes: sample-switch",
        "    Fix: Turns the sample switch on.",
        "",
      ].join("\n"),
    );
  });

  test("says that a fix is applied", () => {
    const report = fakeDoctorReport({
      groups: [{ id: "system", title: "This machine", findings: [{ ...fakeWarnFinding, fix: { ...fakeFix, applied: true } }] }],
    });
    expect(reportText(report, literal)).toContain("    Fix, applied: Turns the sample switch on.\n");
  });
});
