/** Total time postJSON keeps retrying 5xx responses before giving up. */
export const SERVER_ERROR_RETRY_BUDGET_MS = 5 * 60_000;

/** Retry budget always allowed, even at or past the drain deadline. */
export const MIN_SERVER_ERROR_RETRY_BUDGET_MS = 10_000;

/** 5xx worth retrying: 501/505 mean the server will never handle the request. */
export function isRetryableServerStatus(status: number): boolean {
  return status >= 500 && status < 600 && status !== 501 && status !== 505;
}

/** 5xx retry budget: the full budget, cut to the time left before the deadline (never below minMs). */
export function serverErrorRetryBudget(
  now: number,
  deadlineAt: number | null | undefined,
  minMs = MIN_SERVER_ERROR_RETRY_BUDGET_MS,
): number {
  if (deadlineAt === null || deadlineAt === undefined) return SERVER_ERROR_RETRY_BUDGET_MS;
  const left = deadlineAt - now;
  return Math.max(minMs, Math.min(SERVER_ERROR_RETRY_BUDGET_MS, left));
}

/** ms cut to the time left before the deadline (0 once it has passed). */
export function clampToDeadline(
  ms: number,
  now: number,
  deadlineAt: number | null | undefined,
): number {
  if (deadlineAt === null || deadlineAt === undefined) return ms;
  return Math.max(0, Math.min(ms, deadlineAt - now));
}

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
  stopAtDeadline = false,
): number | null {
  if (elapsedMs >= budgetMs) return null;
  const ms = Math.min(backoffMs(attempt, 1_000, 30_000, 500, random), budgetMs - elapsedMs);
  if (stopAtDeadline && elapsedMs + ms >= budgetMs) return null;
  return ms;
}

/** Wait between checkouts while the server still records this worker's lease (2s doubling, capped at 30s). */
export function activeLeaseWaitMs(attempt: number, random: () => number = Math.random): number {
  return backoffMs(attempt, 2_000, 30_000, 1_000, random);
}

/** Log the active-lease wait on the first attempt and then every 10th. */
export function shouldLogActiveLeaseWait(attempt: number): boolean {
  return attempt % 10 === 0;
}
