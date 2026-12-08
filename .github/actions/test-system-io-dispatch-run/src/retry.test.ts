import { test } from "node:test";
import * as assert from "node:assert/strict";
import {
  SERVER_ERROR_RETRY_BUDGET_MS,
  activeLeaseWaitMs,
  backoffMs,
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
