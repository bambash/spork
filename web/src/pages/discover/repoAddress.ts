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

/** Reports whether a history state says that the results opened the repo. */
export function isFromResults(state: unknown): boolean {
  return typeof state === "object" && state !== null && "from" in state && state.from === FROM_RESULTS.from;
}
