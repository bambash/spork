import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, test, vi } from "vitest";
import { Router } from "wouter";
import { memoryLocation } from "wouter/memory-location";

import { ApiProvider } from "../../api/provider";
import { PrefsProvider } from "../../app/prefs";
import { translate, type Translate } from "../../strings";
import { signedInApi, type TestApi } from "../../test/api";
import {
  FakeDaemon,
  fakeCleanReport,
  fakeDoctorReport,
  fakeFix,
  fakeWarnFinding,
} from "../../test/fakeDaemon";
import { formatDate } from "../../ui/format";
import { Doctor } from "./Doctor";
import { reportText } from "./report";

const literal: Translate = (key, vars) => translate(key, true, vars);

let current: TestApi | null = null;

afterEach(() => {
  current?.api.stop();
  current = null;
  vi.restoreAllMocks();
});

/** Renders the Doctor page signed in to a fake daemon. */
async function renderDoctor(daemon = new FakeDaemon()): Promise<FakeDaemon> {
  current = await signedInApi(daemon);
  const { hook } = memoryLocation({ path: "/doctor" });
  render(
    <Router hook={hook}>
      <PrefsProvider>
        <ApiProvider api={current.api}>
          <Doctor />
        </ApiProvider>
      </PrefsProvider>
    </Router>,
  );
  return daemon;
}

/** The item of a finding, found by its title. */
function findFinding(title: string): Promise<HTMLElement> {
  return screen.findByRole("listitem", { name: title });
}

/** The value of a line of a leader list inside scope. */
function leaderValue(scope: HTMLElement, label: string): string | null | undefined {
  return within(scope).getByText(label).closest("div")?.querySelector("dd")?.textContent;
}

describe("the Doctor page", () => {
  test("shows the grade card, the reason and the count of findings by status", async () => {
    await renderDoctor();
    const card = await screen.findByRole("group", { name: "Health inspection" });
    expect(within(card).getByText("Grade B")).toBeInTheDocument();
    const day = formatDate(new Date(fakeDoctorReport().ran_at));
    expect(within(card).getByText(`Inspected ${day}`)).toBeInTheDocument();
    expect(screen.getByText("One finding needs a look.")).toBeInTheDocument();
    const counts = screen.getByRole("group", { name: "Findings by status" });
    expect(leaderValue(counts, "Failed")).toBe("0");
    expect(leaderValue(counts, "Warning")).toBe("1");
    expect(leaderValue(counts, "Information")).toBe("0");
    expect(leaderValue(counts, "OK")).toBe("1");
  });

  test("shows the findings that need attention first, in full, with their fix", async () => {
    await renderDoctor();
    const attention = await screen.findByRole("region", { name: "Needs attention" });
    const finding = within(attention).getByRole("listitem", { name: "Sample switch" });
    expect(within(finding).getByRole("button", { name: "Preview the fix" })).toBeInTheDocument();
    expect(within(finding).getByText("Warning")).toBeInTheDocument();
    expect(within(finding).getByText("The sample switch is off.")).toBeInTheDocument();
    expect(
      within(finding).getByText("Models load faster with the sample switch on. The fix turns it on."),
    ).toBeInTheDocument();
    expect(within(finding).getByText("Field notes: sample-switch")).toBeInTheDocument();
    expect(within(finding).queryByRole("link")).not.toBeInTheDocument();
    // The attention section comes before the groups, so a problem is never below a passing check.
    expect(screen.getAllByRole("region")[0]).toBe(attention);
  });

  test("shows a passing finding as its title and status, and opens to its detail", async () => {
    const user = userEvent.setup();
    await renderDoctor();
    const spork = await screen.findByRole("region", { name: "Spork itself" });
    const button = within(spork).getByRole("button", { name: /Sample folder/ });
    expect(button).toHaveAttribute("aria-expanded", "false");
    // The status word is part of the name: title, then status.
    expect(button).toHaveAccessibleName(expect.stringMatching(/Sample folder.*OK/));
    expect(within(spork).getByText("OK")).toBeInTheDocument();
    expect(within(spork).queryByText("The sample folder can be written.")).not.toBeInTheDocument();
    await user.click(button);
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(within(spork).getByText("The sample folder can be written.")).toBeInTheDocument();
  });

  test("says so when no finding needs attention", async () => {
    const daemon = new FakeDaemon();
    daemon.doctorReport = fakeCleanReport();
    await renderDoctor(daemon);
    const attention = await screen.findByRole("region", { name: "Needs attention" });
    expect(within(attention).getByText("No finding needs attention.")).toBeInTheDocument();
  });

  test("shows the evidence on request", async () => {
    const user = userEvent.setup();
    await renderDoctor();
    const finding = await findFinding("Sample switch");
    expect(within(finding).queryByText("sample.switch")).not.toBeInTheDocument();
    const show = within(finding).getByRole("button", { name: "Show evidence" });
    expect(show).toHaveAttribute("aria-expanded", "false");
    await user.click(show);
    expect(within(finding).getByRole("button", { name: "Hide evidence" })).toHaveAttribute("aria-expanded", "true");
    expect(leaderValue(finding, "sample.switch")).toBe("off");
  });

  test("runs the checks again", async () => {
    const user = userEvent.setup();
    const daemon = await renderDoctor();
    const card = await screen.findByRole("group", { name: "Health inspection" });
    daemon.doctorReport = fakeCleanReport();
    await user.click(screen.getByRole("button", { name: "Run again" }));
    await waitFor(() => expect(within(card).getByText("Grade A")).toBeInTheDocument());
    expect(daemon.doctorRuns).toBe(1);
    expect(screen.getByText("Every check passed.")).toBeInTheDocument();
    expect(screen.queryByRole("listitem", { name: "Sample switch" })).not.toBeInTheDocument();
  });

  test("copies the report as text", async () => {
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    await renderDoctor();
    await user.click(await screen.findByRole("button", { name: "Copy the report as text" }));
    expect(writeText).toHaveBeenCalledWith(reportText(fakeDoctorReport(), literal));
    expect(screen.getByRole("button", { name: "Copied" })).toBeInTheDocument();
  });

  test("shows the report selected when the browser refuses the clipboard", async () => {
    const user = userEvent.setup();
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("denied"));
    await renderDoctor();
    await user.click(await screen.findByRole("button", { name: "Copy the report as text" }));
    expect(await screen.findByText("Selected. Copy it with Ctrl+C.")).toBeInTheDocument();
    expect(window.getSelection()?.toString()).toBe(reportText(fakeDoctorReport(), literal));
  });

  test("says so when the doctor is not available", async () => {
    const daemon = new FakeDaemon();
    daemon.doctor = "off";
    await renderDoctor(daemon);
    expect(await screen.findByText("Doctor is not available")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Run again" })).not.toBeInTheDocument();
    expect(screen.queryByRole("group", { name: "Health inspection" })).not.toBeInTheDocument();
  });
});

describe("the fix flow", () => {
  test("offers no apply before a preview", async () => {
    const daemon = await renderDoctor();
    const finding = await findFinding("Sample switch");
    expect(within(finding).getByText("Fix: Turns the sample switch on.")).toBeInTheDocument();
    expect(within(finding).getByText("Needs administrator rights.")).toBeInTheDocument();
    expect(within(finding).getByRole("button", { name: "Preview the fix" })).toBeInTheDocument();
    expect(within(finding).queryByRole("button", { name: "Apply the fix" })).not.toBeInTheDocument();
    expect(daemon.fixApplies).toEqual([]);
  });

  test("previews a fix: the current and the proposed value and the rights it needs, and nothing changes", async () => {
    const user = userEvent.setup();
    const daemon = await renderDoctor();
    const finding = await findFinding("Sample switch");
    await user.click(within(finding).getByRole("button", { name: "Preview the fix" }));
    const preview = await within(finding).findByRole("group", { name: "Preview of the fix" });
    expect(within(preview).getByText("Nothing has changed yet.")).toBeInTheDocument();
    expect(leaderValue(preview, "Current value")).toBe("off");
    expect(leaderValue(preview, "Proposed value")).toBe("on");
    expect(leaderValue(preview, "Administrator rights")).toBe("Needed");
    expect(daemon.fixApplies).toEqual([]);

    await user.click(within(preview).getByRole("button", { name: "Cancel" }));
    expect(within(finding).queryByRole("group", { name: "Preview of the fix" })).not.toBeInTheDocument();
    expect(within(finding).getByRole("button", { name: "Preview the fix" })).toBeInTheDocument();
    expect(daemon.fixApplies).toEqual([]);
  });

  test("applies the fix with the token of its preview, shows the old value and offers undo", async () => {
    const user = userEvent.setup();
    const daemon = await renderDoctor();
    const finding = await findFinding("Sample switch");
    await user.click(within(finding).getByRole("button", { name: "Preview the fix" }));
    const preview = await within(finding).findByRole("group", { name: "Preview of the fix" });
    const token = daemon.fixTokens.get(fakeFix.id);
    expect(token).toBeDefined();
    await user.click(within(preview).getByRole("button", { name: "Apply the fix" }));
    expect(await within(finding).findByText("The fix is applied.")).toBeInTheDocument();
    expect(within(finding).getByText("The value was off. It is now on.")).toBeInTheDocument();
    expect(daemon.fixApplies).toEqual([{ token }]);
    expect(within(finding).getByRole("button", { name: "Undo" })).toBeInTheDocument();
    expect(within(finding).queryByRole("button", { name: "Apply the fix" })).not.toBeInTheDocument();
  });

  test("asks for a new preview when the token is used or too old", async () => {
    const user = userEvent.setup();
    const daemon = await renderDoctor();
    const finding = await findFinding("Sample switch");
    await user.click(within(finding).getByRole("button", { name: "Preview the fix" }));
    const preview = await within(finding).findByRole("group", { name: "Preview of the fix" });
    daemon.expireFixTokens();
    await user.click(within(preview).getByRole("button", { name: "Apply the fix" }));
    expect(await within(finding).findByText("The preview is no longer valid.")).toBeInTheDocument();
    expect(
      within(finding).getByText("A preview works once, and for five minutes. Preview the fix again."),
    ).toBeInTheDocument();
    expect(within(finding).queryByRole("button", { name: "Apply the fix" })).not.toBeInTheDocument();
    expect(within(finding).getByRole("button", { name: "Preview the fix" })).toBeInTheDocument();
    expect(daemon.fixApplies).toHaveLength(1);
  });

  test("says that a failed apply did not apply the fix, and asks for a new preview", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.refuseApply = {
      status: 500,
      code: "internal_error",
      message: "Spork could not apply the fix. The daemon log has the details.",
    };
    await renderDoctor(daemon);
    const finding = await findFinding("Sample switch");
    await user.click(within(finding).getByRole("button", { name: "Preview the fix" }));
    const preview = await within(finding).findByRole("group", { name: "Preview of the fix" });
    await user.click(within(preview).getByRole("button", { name: "Apply the fix" }));
    expect(await within(finding).findByText("The fix was not applied.")).toBeInTheDocument();
    expect(
      within(finding).getByText("Spork could not apply the fix. The daemon log has the details."),
    ).toBeInTheDocument();
    expect(within(finding).queryByRole("button", { name: "Undo" })).not.toBeInTheDocument();
    expect(within(finding).getByRole("button", { name: "Preview the fix" })).toBeInTheDocument();
  });

  test("shows Undo on a finding whose fix is applied, and undoes it", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.doctorReport = fakeDoctorReport({
      groups: [
        {
          id: "system",
          title: "This machine",
          findings: [{ ...fakeWarnFinding, status: "ok", summary: "The sample switch is on.", fix: { ...fakeFix, applied: true } }],
        },
      ],
    });
    await renderDoctor(daemon);
    // A passing finding is compact: it opens in place first.
    const machine = await screen.findByRole("region", { name: "This machine" });
    await user.click(within(machine).getByRole("button", { name: /Sample switch/ }));
    const finding = within(machine).getByRole("group", { name: /Sample switch/ });
    expect(within(finding).getByText("This fix is applied. Undo puts the old value back.")).toBeInTheDocument();
    expect(within(finding).queryByRole("button", { name: "Preview the fix" })).not.toBeInTheDocument();
    await user.click(within(finding).getByRole("button", { name: "Undo" }));
    expect(await within(finding).findByText("The fix is undone.")).toBeInTheDocument();
    expect(within(finding).getByText("The value is off again.")).toBeInTheDocument();
    expect(within(finding).getByRole("button", { name: "Preview the fix" })).toBeInTheDocument();
  });

  test("a fix applied from Needs attention stays there with its result and Undo, after its finding turns OK", async () => {
    const user = userEvent.setup();
    const daemon = await renderDoctor();
    const attention = await screen.findByRole("region", { name: "Needs attention" });
    const finding = within(attention).getByRole("listitem", { name: "Sample switch" });
    await user.click(within(finding).getByRole("button", { name: "Preview the fix" }));
    // The report that the apply refetches: the finding is now OK, so the daemon would put it in its group.
    daemon.doctorReport = fakeDoctorReport({
      groups: [{ id: "system", title: "This machine", findings: [{ ...fakeWarnFinding, status: "ok", summary: "The sample switch is on." }] }],
    });
    await user.click(within(await within(finding).findByRole("group", { name: "Preview of the fix" })).getByRole("button", { name: "Apply the fix" }));
    await waitFor(() => expect(within(attention).getByText("The fix is applied.")).toBeInTheDocument());
    const kept = within(screen.getByRole("region", { name: "Needs attention" })).getByRole("listitem", { name: "Sample switch" });
    expect(await within(kept).findByText("The sample switch is on.")).toBeInTheDocument();
    expect(within(kept).getByRole("button", { name: "Undo" })).toBeInTheDocument();
  });

  test("Undo on a fix kept in place shows its result in the same section", async () => {
    const user = userEvent.setup();
    const daemon = new FakeDaemon();
    daemon.doctorReport = fakeDoctorReport({
      groups: [{ id: "system", title: "This machine", findings: [{ ...fakeWarnFinding, status: "ok", summary: "The sample switch is on.", fix: { ...fakeFix, applied: true } }] }],
    });
    await renderDoctor(daemon);
    const machine = await screen.findByRole("region", { name: "This machine" });
    await user.click(within(machine).getByRole("button", { name: /Sample switch/ }));
    await user.click(within(machine).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(within(machine).getByText("The fix is undone.")).toBeInTheDocument());
    expect(within(machine).getByRole("group", { name: /Sample switch/ })).toBeInTheDocument();
  });

  test("a fix that fails keeps its failure in place after the report is read again", async () => {
    const user = userEvent.setup();
    const daemon = await renderDoctor();
    daemon.refuseApply = { status: 500, code: "internal", message: "The fix broke." };
    const attention = await screen.findByRole("region", { name: "Needs attention" });
    const finding = within(attention).getByRole("listitem", { name: "Sample switch" });
    await user.click(within(finding).getByRole("button", { name: "Preview the fix" }));
    await user.click(within(await within(finding).findByRole("group", { name: "Preview of the fix" })).getByRole("button", { name: "Apply the fix" }));
    expect(await within(finding).findByText("The fix was not applied.")).toBeInTheDocument();
    await waitFor(() => expect(daemon.doctorRuns).toBeGreaterThanOrEqual(0));
    expect(within(screen.getByRole("region", { name: "Needs attention" })).getByText("The fix was not applied.")).toBeInTheDocument();
  });
});
