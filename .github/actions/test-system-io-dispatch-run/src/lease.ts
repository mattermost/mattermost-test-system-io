/**
 * Keeps a unit with hooks inside its lease. The server reclaims a lease at its deadline (checkout's
 * `deadline`, issued at now + the run's lease-timeout-ms) and hands the unit to another worker, with no
 * way to renew it; a unit still running then runs twice. So when pre-unit-command or post-unit-command
 * is set, the worker cuts each hook and the run short of the lease, keeping unit-hook-timeout-ms of it
 * for the post hook so cleanup still runs.
 */

/**
 * How long before the lease's deadline the unit must be done, for redaction and /complete. Screenshot
 * uploads stop at the start of it.
 */
export const LEASE_MARGIN_MS = 30_000;

/**
 * The local time by which the worker must be done with a lease: the checkout's deadline less
 * LEASE_MARGIN_MS, measured from the server's own clock (its Date header, which absorbs clock skew
 * between the runner and the server) and applied from when the request was sent, which is before the
 * server stamped its Date, so the end can only come early. Null when the checkout gave no deadline.
 */
export function leaseEndsAt(
  deadline: string | undefined,
  serverDate: string | null,
  sentAt: number,
): number | null {
  const end = deadline ? Date.parse(deadline) : NaN;
  if (Number.isNaN(end)) return null;
  const date = serverDate ? Date.parse(serverDate) : NaN;
  const serverNow = Number.isNaN(date) ? sentAt : date;
  // Date has whole seconds, so serverNow can read up to 1s early; LEASE_MARGIN_MS covers that.
  return sentAt + (end - serverNow) - LEASE_MARGIN_MS;
}

export interface LeaseBudget {
  timeoutMs: number;
  /** The lease, not ceilingMs, set timeoutMs. */
  byLease: boolean;
}

/**
 * ceilingMs, or what is left of the lease (less reserveMs, kept for what runs after) when that is
 * less. No lease end: ceilingMs.
 */
export function withinLease(
  ceilingMs: number,
  leaseEnd: number | null,
  now: number,
  reserveMs = 0,
): LeaseBudget {
  if (leaseEnd === null) return { timeoutMs: ceilingMs, byLease: false };
  const left = Math.max(0, leaseEnd - now - reserveMs);
  return left < ceilingMs
    ? { timeoutMs: left, byLease: true }
    : { timeoutMs: ceilingMs, byLease: false };
}

/** How a timeout the lease set is named in a unit's error. */
export const LEASE_TIMEOUT_LABEL = "the unit's lease, lease-timeout-ms";
