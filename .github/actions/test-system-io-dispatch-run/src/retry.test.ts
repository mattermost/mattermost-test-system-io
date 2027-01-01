import { test } from "node:test";
import * as assert from "node:assert/strict";
import {
  MIN_SERVER_ERROR_RETRY_BUDGET_MS,
  SERVER_ERROR_RETRY_BUDGET_MS,
  isRetryableServerStatus,
  serverErrorRetryBudget,
  activeLeaseWaitMs,
  backoffMs,
  clampToDeadline,
  serverErrorRetryDelay,
  shouldLogActiveLeaseWait,
} from "./retry.ts";

const noJitter = () => 0;

test("backoffMs: doubles from the base and caps at the max, plus jitter", () => {
  assert.equal(backoffMs(0, 1_000, 30_000, 500, noJitter), 1_000);
  assert.equal(backoffMs(3, 1_000, 30_000, 500, noJitter), 8_000);
  assert.equal(backoffMs(10, 1_000, 30_000, 500, noJitter), 30_000);
  assert.equal(
    backoffMs(0, 1_000, 30_000, 500, () => 0.5),
    1_250,
  );
});

test("serverErrorRetryDelay: backs off until the budget is spent", () => {
  assert.equal(serverErrorRetryDelay(0, 0, noJitter), 1_000);
  assert.equal(serverErrorRetryDelay(6, 60_000, noJitter), 30_000);
  // Never sleeps past the budget.
  assert.equal(serverErrorRetryDelay(9, SERVER_ERROR_RETRY_BUDGET_MS - 2_000, noJitter), 2_000);
  assert.equal(serverErrorRetryDelay(9, SERVER_ERROR_RETRY_BUDGET_MS, noJitter), null);
});

test("serverErrorRetryDelay: retries for the whole budget, not a handful of attempts", () => {
  let elapsed = 0;
  let attempts = 0;
  for (;;) {
    const ms = serverErrorRetryDelay(attempts, elapsed, noJitter);
    if (ms === null) break;
    elapsed += ms;
    attempts += 1;
  }
  assert.equal(elapsed, SERVER_ERROR_RETRY_BUDGET_MS);
  assert.ok(attempts > 10);
});

test("activeLeaseWaitMs: 2s growing to 30s", () => {
  assert.equal(activeLeaseWaitMs(0, noJitter), 2_000);
  assert.equal(activeLeaseWaitMs(2, noJitter), 8_000);
  assert.equal(activeLeaseWaitMs(20, noJitter), 30_000);
});

test("shouldLogActiveLeaseWait: first wait and every 10th", () => {
  assert.equal(shouldLogActiveLeaseWait(0), true);
  assert.equal(shouldLogActiveLeaseWait(1), false);
  assert.equal(shouldLogActiveLeaseWait(10), true);
});

test("isRetryableServerStatus: retries transient 5xx, not 501/505 or non-5xx", () => {
  for (const s of [500, 502, 503, 504]) assert.equal(isRetryableServerStatus(s), true, String(s));
  for (const s of [200, 409, 501, 505, 600])
    assert.equal(isRetryableServerStatus(s), false, String(s));
});

test("serverErrorRetryBudget: capped by the drain deadline, never below the minimum", () => {
  assert.equal(serverErrorRetryBudget(0, null), SERVER_ERROR_RETRY_BUDGET_MS);
  assert.equal(serverErrorRetryBudget(0, undefined), SERVER_ERROR_RETRY_BUDGET_MS);
  assert.equal(serverErrorRetryBudget(0, 60_000), 60_000);
  assert.equal(serverErrorRetryBudget(0, 60 * 60_000), SERVER_ERROR_RETRY_BUDGET_MS);
  assert.equal(serverErrorRetryBudget(100_000, 50_000), MIN_SERVER_ERROR_RETRY_BUDGET_MS);
});

test("serverErrorRetryBudget: with no minimum, nothing is retried past the deadline", () => {
  assert.equal(serverErrorRetryBudget(0, 60_000, 0), 60_000);
  assert.equal(
    serverErrorRetryDelay(0, 0, noJitter, serverErrorRetryBudget(100_000, 50_000, 0)),
    null,
  );
  assert.equal(
    serverErrorRetryDelay(0, 0, noJitter, serverErrorRetryBudget(50_000, 50_000, 0)),
    null,
  );
});

test("clampToDeadline: cuts a wait to the time left, 0 once past", () => {
  assert.equal(clampToDeadline(30_000, 0, null), 30_000);
  assert.equal(clampToDeadline(30_000, 0, 10_000), 10_000);
  assert.equal(clampToDeadline(5_000, 0, 10_000), 5_000);
  assert.equal(clampToDeadline(5_000, 20_000, 10_000), 0);
});

test("serverErrorRetryDelay: with stopAtDeadline, returns null instead of sleeping until the deadline", () => {
  assert.equal(serverErrorRetryDelay(0, 59_500, noJitter, 60_000, true), null);
  assert.equal(serverErrorRetryDelay(0, 58_000, noJitter, 60_000, true), 1_000);
});
