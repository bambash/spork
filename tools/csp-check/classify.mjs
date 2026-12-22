// The decisions of the browser check, as pure functions. They read no browser
// and no file, so a Node test runs them. check.mjs calls them.
//
// A failure is one entry that the page reported: { kind, source, text, url }.
// The kind is "log", "exception" or "console". The source is the source of a
// log entry, such as "security" or "network".

// The modes of the check. "fake" is the default run with the fake daemon of
// the tests. "demo" is the --daemon run against a running demo. "daemon" is the
// --daemon-bin run against a daemon that is not a demo. A null status means
// that the mode accepts no note: every error of the API counts.
export const MODES = {
  fake: { label: "the fake daemon", status: null },
  demo: { label: "the demo daemon", status: 503 },
  daemon: { label: "the daemon", status: null },
};

const POLICY_TEXT = /Content Security Policy|violates the following/i;

/** True for a violation of the content security policy. A violation is never a note. */
export function isPolicyFailure(failure) {
  return failure.source === "security" || POLICY_TEXT.test(String(failure.text ?? ""));
}

/** True for an error that the browser logged for an answer of the API with the status. */
export function isApiAnswerError(failure, status) {
  return new RegExp(`status of ${status} `).test(String(failure.text ?? ""));
}

/** The route, without its query, of an answer of the API that the mode accepts as a note. Null for every other failure. */
export function noteRoute(failure, mode) {
  const accepted = MODES[mode];
  if (!accepted || accepted.status === null || isPolicyFailure(failure) || failure.kind !== "log") return null;
  if (!isApiAnswerError(failure, accepted.status)) return null;
  let path;
  try {
    path = new URL(String(failure.url ?? "")).pathname;
  } catch {
    return null;
  }
  return path.startsWith("/api/v1/") ? path : null;
}

/** Splits the failures into the ones that count and the notes, which the tally keeps by route. */
export function splitNotes(failures, mode, tally) {
  return failures.filter((failure) => {
    const route = noteRoute(failure, mode);
    if (route === null) return true;
    tally.count++;
    tally.routes.add(route);
    return false;
  });
}

/** The one line that names the routes of the notes, sorted, without queries. */
export function noteLine(tally, mode) {
  const { label, status } = MODES[mode];
  const routes = [...tally.routes].sort().join(", ");
  return `note: ${label} answered ${status} for ${tally.count} request(s) to routes that it does not model: ${routes}`;
}

/** Puts the policy violations first, so that a report starts with them. */
export function reportOrder(failures) {
  return [...failures].sort((a, b) => Number(isPolicyFailure(b)) - Number(isPolicyFailure(a)));
}

/**
 * The verdict of the discover page's search form. A demo has no Hub client,
 * so it shows a notice and no form: that is a note there, and a failure in
 * the default run, where the fake daemon reports the Hub. A daemon that is
 * not a demo has the form, and the check does not submit it: a search goes to
 * an outside service. So the form is "skip" there.
 */
export function formVerdict(mode, hasForm) {
  if (mode === "daemon") return hasForm ? "skip" : "fail";
  if (hasForm) return "ok";
  return mode === "demo" ? "note" : "fail";
}

/**
 * True when the policy header of the daemon is the policy of the Go source.
 * The comparison is exact: a header that differs in one directive, or that is
 * missing, does not match.
 */
export function policyMatches(served, expected) {
  return typeof served === "string" && served.length > 0 && served === expected;
}

/** True when the daemon refused the login code: some answer of the API was 401. */
export function loginRefused(failures) {
  return failures.some((failure) => isApiAnswerError(failure, 401) && /\/api\/v1\//.test(String(failure.url ?? "")));
}

/**
 * True for the one start failure that the check retries: the browser did not
 * open its debugging port. Every other failure is final.
 */
export function isStartFailure(error) {
  return /did not open its debugging port/.test(String(error?.message ?? ""));
}

/** True for the errors that a signed-out page raises as expected. The sign-in phase ignores them. */
export function isSignInPhaseFailure(failure) {
  return isPolicyFailure(failure) || failure.kind === "exception";
}
