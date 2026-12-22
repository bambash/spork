// The address of one Hugging Face repo on the Discover tab: `?repo=<owner>/<name>`.

/** The name of the query parameter that holds the repo. */
export const REPO_PARAMETER = "repo";

/**
 * The history state of a repo that the results opened. Back to the results
 * goes one step back when the state is on the entry.
 */
export const FROM_RESULTS = { from: "results" } as const;

/** Returns the repo that a query names, trimmed, or null when it names none. */
export function repoOf(search: string): string | null {
  const repo = new URLSearchParams(search).get(REPO_PARAMETER)?.trim() ?? "";
  return repo === "" ? null : repo;
}

/** The longest repo ID that the Hub allows. */
const MAX_REPO_ID_LENGTH = 96;
/** The owner or the name: a letter or a digit at each end. */
const REPO_PART = /^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?$/;

/**
 * Reports whether a text has the shape of a repo ID: owner/name, by the rule
 * of the daemon. The page shows only such a text as a name. The daemon still
 * decides whether it reads the repo.
 */
export function isRepoID(text: string): boolean {
  const parts = text.split("/");
  return (
    text.length <= MAX_REPO_ID_LENGTH &&
    parts.length === 2 &&
    parts.every((part) => REPO_PART.test(part) && !part.includes("--") && !part.includes(".."))
  );
}

/** Reports whether a history state says that the results opened the repo. */
export function isFromResults(state: unknown): boolean {
  return typeof state === "object" && state !== null && "from" in state && state.from === FROM_RESULTS.from;
}
