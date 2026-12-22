// Ends a run of the daemon check. The daemon stops first, then the browser
// closes, each in its own try, so a failed close cannot leave the daemon
// running. The run passes only when the work passed, the daemon stopped
// cleanly and the browser closed. The verdict is decided after the stop, so no
// passed line prints before a good stop. The functions here take their
// dependencies, so a test can pass fakes.

export const BROWSER_CLOSE_MS = 15000;

export const PASSED_LINE = (pages) =>
  `csp-check passed: ${pages} page loads of a daemon that is not a demo, the sign-in states and the probes, with no violation and no error`;

/**
 * Closes the browser within a time limit. A close that does not answer in time
 * rejects, so the run goes on to its verdict.
 */
export async function closeWithin(close, ms = BROWSER_CLOSE_MS) {
  let timer;
  const limit = new Promise((_, fail) => {
    timer = setTimeout(() => fail(new Error(`the browser did not close within ${ms / 1000} seconds`)), ms);
  });
  try {
    await Promise.race([Promise.resolve().then(close), limit]);
  } finally {
    clearTimeout(timer);
  }
}

/**
 * Runs the work, then stops the daemon, then closes the browser. Each step has
 * its own try, and the work's failure is a failed run, not an exception. It
 * returns what the verdict needs. `log` gets one line per failure.
 */
export async function endRun({ work, stop, close, log }) {
  let outcome = { bad: 1, pages: 0 };
  let stopped = false;
  let closed = false;
  try {
    outcome = await work();
  } catch (error) {
    log(`FAIL daemon: the run stopped: ${error.message}`);
  }
  try {
    await stop();
    stopped = true;
  } catch (error) {
    log(`FAIL daemon: ${error.message}`);
  }
  try {
    await close();
    closed = true;
  } catch (error) {
    log(`FAIL browser: ${error.message}`);
  }
  return { ...outcome, stopped, closed };
}

/**
 * The exit code and the last line of a run. Code 0 only when every check
 * passed, the daemon stopped cleanly and the browser closed. The passed line
 * exists only for code 0.
 */
export function runVerdict(run) {
  if (!run.stopped) return { code: 1, line: "csp-check failed: the daemon did not stop cleanly" };
  if (!run.closed) return { code: 1, line: "csp-check failed: the browser did not close" };
  if (run.bad > 0) return { code: 1, line: `csp-check failed: ${run.bad} check(s) of ${run.pages} pages, the sign-in and the probes` };
  return { code: 0, line: PASSED_LINE(run.pages) };
}
