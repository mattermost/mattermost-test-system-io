/** Total time postJSON keeps retrying 5xx responses before giving up. */
export const SERVER_ERROR_RETRY_BUDGET_MS = 5 * 60_000;

/** Exponential backoff: base doubled per attempt, capped at max, plus up to jitterMs. */
export function backoffMs(
  attempt: number,
  baseMs: number,
  maxMs: number,
  jitterMs: number,
  random: () => number = Math.random,
): number {
  const exp = Math.min(maxMs, baseMs * 2 ** Math.max(0, attempt));
  return exp + Math.floor(random() * jitterMs);
}

/** Delay before retrying a 5xx (1s doubling, capped at 30s), or null once the budget is spent. */
export function serverErrorRetryDelay(
  attempt: number,
  elapsedMs: number,
  random: () => number = Math.random,
  budgetMs = SERVER_ERROR_RETRY_BUDGET_MS,
): number | null {
  if (elapsedMs >= budgetMs) return null;
  const ms = backoffMs(attempt, 1_000, 30_000, 500, random);
  return Math.min(ms, budgetMs - elapsedMs);
}

/** Wait between checkouts while the server still records this worker's lease (2s doubling, capped at 30s). */
export function activeLeaseWaitMs(attempt: number, random: () => number = Math.random): number {
  return backoffMs(attempt, 2_000, 30_000, 1_000, random);
}

/** Log the active-lease wait on the first attempt and then every 10th. */
export function shouldLogActiveLeaseWait(attempt: number): boolean {
  return attempt % 10 === 0;
}
