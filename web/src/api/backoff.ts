/** The first pause before a new attempt, in milliseconds. */
export const FIRST_PAUSE_MS = 500;
/** The longest pause before a new attempt, in milliseconds. */
export const LONGEST_PAUSE_MS = 10_000;
/** The part of a pause that the jitter can take away. */
const JITTER = 0.25;

/**
 * Returns the pause before the attempt with the given number, counted from 0:
 * 0.5 s, doubled for each attempt, 10 s at most, less up to a quarter at
 * random. The jitter keeps many tabs from asking the daemon at the same
 * moment.
 *
 * @param random A number from 0 up to 1, as Math.random gives.
 */
export function pauseBefore(attempt: number, random: number): number {
  const full = Math.min(LONGEST_PAUSE_MS, FIRST_PAUSE_MS * 2 ** Math.max(0, Math.min(attempt, 20)));
  return Math.round(full * (1 - JITTER * Math.min(Math.max(random, 0), 1)));
}
