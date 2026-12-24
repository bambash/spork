import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";

import {
  CodePrepModelLoaded,
  PrepFailureConverter,
  PrepJobDone,
  PrepJobFailed,
  PrepJobRunning,
  type PrepJob,
} from "../../../api/types.gen";
import { PrefsProvider } from "../../../app/prefs";
import { FinishedJob, RunningJob } from "./PrepJobView";

const GB = 1_073_741_824;
const STARTED = "2026-12-20T10:00:00Z";

/** A job of the fake daemon. Invented values. */
function job(overrides: Partial<PrepJob> = {}): PrepJob {
  return {
    id: "p-0a1b2c3d4e5f",
    model_id: "gguf-tern-9b-0a1b2c3d",
    source_title: "Tern 9B",
    recipe_id: "gguf-deepseek41",
    engine_version: "0.10.0",
    output_name: "tern-9b-basalt",
    output_path: "/models/main/tern-9b-basalt.basalt",
    state: PrepJobRunning,
    phase: "convert",
    done_bytes: 30 * GB,
    total_bytes: 100 * GB,
    section: "",
    log_tail: [],
    warnings: [],
    code: "",
    message: "",
    detail: "",
    pack_bytes: 0,
    started_at: STARTED,
    ended_at: null,
    ...overrides,
  };
}

/** Renders the running job with the speech preferences of the page. */
function renderJob(value: PrepJob) {
  return render(
    <PrefsProvider>
      <RunningJob job={value} onCancel={() => undefined} />
    </PrefsProvider>,
  );
}

const clock = (): HTMLElement => screen.getByText(/^Time since the start: /);

describe("FinishedJob", () => {
  test("renders the text of a job that a model load stopped", () => {
    render(
      <PrefsProvider>
        <FinishedJob live={false} job={job({ state: PrepJobFailed, code: CodePrepModelLoaded })} />
      </PrefsProvider>,
    );
    expect(
      screen.getByText(
        "A model was loaded before the converter started, so prep stopped. Unload the model on the Models page, then start prep again.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText("Spork could not finish prep. The daemon log has the cause.")).not.toBeInTheDocument();
  });

  test("shows the sentence that points at the line, and the line below it, but not the tail", () => {
    render(
      <PrefsProvider>
        <FinishedJob
          live={false}
          job={job({
            state: PrepJobFailed,
            code: PrepFailureConverter,
            message: "tensor blk.3 has an unknown type",
            detail: "a line of the tail",
          })}
        />
      </PrefsProvider>,
    );
    expect(
      screen.getByText(
        "The converter stopped with an error. If the text below names a model file, replace that file or use another download of the model. Then start prep again.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("tensor blk.3 has an unknown type")).toBeInTheDocument();
    expect(screen.queryByText("a line of the tail")).not.toBeInTheDocument();
  });
});

describe("RunningJob", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(STARTED));
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  test("counts the time up each second while the job runs", () => {
    renderJob(job());
    expect(clock().textContent).toBe("Time since the start: 0:00");
    act(() => {
      vi.advanceTimersByTime(65_000);
    });
    expect(clock().textContent).toBe("Time since the start: 1:05");
  });

  test("stops the time when the job ends", () => {
    const view = renderJob(job());
    act(() => {
      vi.advanceTimersByTime(10_000);
    });
    view.rerender(
      <PrefsProvider>
        <RunningJob job={job({ state: PrepJobDone, ended_at: "2026-12-20T10:00:10Z" })} onCancel={() => undefined} />
      </PrefsProvider>,
    );
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(clock().textContent).toBe("Time since the start: 0:10");
  });

  test("clears the timer when the view goes away", () => {
    const clear = vi.spyOn(window, "clearInterval");
    const view = renderJob(job());
    view.unmount();
    expect(clear).toHaveBeenCalled();
  });

  test("keeps the time out of a live region, so a reader is not told each second", () => {
    renderJob(job());
    expect(clock().closest('[aria-live], [role="status"], [role="alert"]')).toBeNull();
  });

  test("says that the conversion can take several minutes at a time with no visible progress", () => {
    renderJob(job());
    expect(
      screen.getByText("The conversion can take several minutes at a time with no visible progress."),
    ).toBeInTheDocument();
  });

  test("shows the patience line only while the conversion runs", () => {
    renderJob(job({ phase: "verify" }));
    expect(screen.queryByText(/The conversion can take several minutes/)).toBeNull();
  });

  test("shows 0:00 for a start in the future", () => {
    renderJob(job({ started_at: "2026-12-20T10:05:00Z" }));
    expect(clock().textContent).toBe("Time since the start: 0:00");
  });

  test("shows the total, not more, when the done bytes pass the total", () => {
    renderJob(job({ done_bytes: 250 * GB, total_bytes: 100 * GB }));
    expect(screen.getByText("100 GB of about 100 GB")).toBeInTheDocument();
    expect(screen.getByRole("meter")).toHaveAttribute("aria-valuenow", "99");
  });
});
