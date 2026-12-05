/**
 * Unit tests for `buildSpecRows`'s effectiveState derivation.
 *
 * Covers the PR #156 review finding: a unit whose post-unit-command hook
 * failed is reported to /complete as `completed_fail`, but the hook can't
 * touch the test_cases JSON the worker already captured from the
 * framework's own report — so a passing Maestro flow with a failed config
 * restore still carries a "passed" test case. The row must still read
 * `completed_fail`, not `completed_pass`.
 */

import { describe, it, expect } from 'vitest';
import { buildSpecRows } from '@/components/orchestration/orchestration_tab';
import type { SnapshotAttempt, SnapshotUnit } from '@/types/orchestration';

function makeAttempt(overrides: Partial<SnapshotAttempt> = {}): SnapshotAttempt {
  return {
    id: 'attempt-1',
    lease_id: 'lease-1',
    spec_path: 'flows/checkout.yaml',
    status: 'passed',
    actual_duration_ms: 1000,
    error_message: null,
    reported_at: '2026-04-25T10:14:00Z',
    late_report: false,
    expired: false,
    created_at: '2026-04-25T10:13:00Z',
    gh_job_name: 'maestro-shard-1',
    gh_job_id: 'job-1',
    test_cases: [
      {
        title: 'checkout flow',
        full_title: 'checkout flow',
        status: 'passed',
      },
    ],
    ...overrides,
  };
}

function makeUnit(overrides: Partial<SnapshotUnit> = {}): SnapshotUnit {
  return {
    id: 'unit-1',
    dispatch_seq: 0,
    spec_path: 'flows/checkout.yaml',
    state: 'completed_pass',
    lease_count: 1,
    fail_count: 0,
    outcome_set_at: '2026-04-25T10:14:00Z',
    current_lease: null,
    attempts: [makeAttempt()],
    ...overrides,
  };
}

describe('buildSpecRows', () => {
  it('reads completed_pass for a unit whose test cases all passed', () => {
    const [row] = buildSpecRows([makeUnit()]);
    expect(row!.effectiveState).toBe('completed_pass');
    expect(row!.flaky).toBe(false);
  });

  it('reads completed_fail for a unit with a failed test case', () => {
    const unit = makeUnit({
      state: 'completed_fail',
      attempts: [
        makeAttempt({
          status: 'failed',
          test_cases: [{ title: 'checkout flow', full_title: 'checkout flow', status: 'failed' }],
        }),
      ],
    });
    const [row] = buildSpecRows([unit]);
    expect(row!.effectiveState).toBe('completed_fail');
  });

  it('reads completed_fail when a post-unit-command hook failed even though the test case reports passed', () => {
    // Mirrors applyPostHookFailure: the /complete SpecResult (and thus
    // unit.state) is failed, but the hook never touches test_cases, which
    // still shows the Maestro flow's own "passed" result.
    const unit = makeUnit({ state: 'completed_fail' });
    const [row] = buildSpecRows([unit]);
    expect(row!.effectiveState).toBe('completed_fail');
    expect(row!.flaky).toBe(false);
  });

  it('reads flaky completed_pass when a retry passed after an earlier attempt failed', () => {
    const unit = makeUnit({
      state: 'completed_pass',
      attempts: [
        makeAttempt({
          status: 'failed',
          test_cases: [{ title: 'checkout flow', full_title: 'checkout flow', status: 'failed' }],
        }),
        makeAttempt({ status: 'passed' }),
      ],
    });
    const [row] = buildSpecRows([unit]);
    expect(row!.effectiveState).toBe('completed_pass');
    expect(row!.flaky).toBe(true);
  });

  it('passes through the lifecycle state for pending/leased/abandoned units', () => {
    const unit = makeUnit({ state: 'leased', attempts: [] });
    const [row] = buildSpecRows([unit]);
    expect(row!.effectiveState).toBe('leased');
  });
});
