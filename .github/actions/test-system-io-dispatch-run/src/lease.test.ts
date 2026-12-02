import { test } from "node:test";
import * as assert from "node:assert/strict";
import { LEASE_MARGIN_MS, leaseEndsAt, withinLease } from "./lease.ts";

test("leaseEndsAt: the deadline less the margin, on the server's clock, from when the checkout was sent", () => {
  // The runner's clock is 1h ahead of the server's; the lease has 10 minutes left on the server.
  const sentAt = Date.parse("2026-01-01T13:00:00Z");
  const end = leaseEndsAt("2026-01-01T12:10:00Z", "Thu, 01 Jan 2026 12:00:00 GMT", sentAt);
  assert.equal(end, sentAt + 600_000 - LEASE_MARGIN_MS);
  // No Date header: the runner's clock.
  assert.equal(
    leaseEndsAt("2026-01-01T13:10:00Z", null, sentAt),
    sentAt + 600_000 - LEASE_MARGIN_MS,
  );
  assert.equal(leaseEndsAt(undefined, null, sentAt), null);
  assert.equal(leaseEndsAt("not a time", null, sentAt), null);
});

test("withinLease: the ceiling unless the lease, less what's reserved after, ends first", () => {
  assert.deepEqual(withinLease(60_000, 1_000_000, 0, 100_000), {
    timeoutMs: 60_000,
    byLease: false,
  });
  assert.deepEqual(withinLease(60_000, 150_000, 100_000, 20_000), {
    timeoutMs: 30_000,
    byLease: true,
  });
  assert.deepEqual(withinLease(60_000, 150_000, 200_000), { timeoutMs: 0, byLease: true });
  assert.deepEqual(withinLease(60_000, null, 0, 1e9), { timeoutMs: 60_000, byLease: false });
  assert.deepEqual(withinLease(Infinity, 150_000, 100_000), { timeoutMs: 50_000, byLease: true });
});
