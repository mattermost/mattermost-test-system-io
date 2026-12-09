/**
 * Unit tests for canonical SEC-11512 status-rule parity in
 * `aggregateTestStatus` and `aggregateUnitTests`.
 */

import { describe, expect, it } from 'vitest';
import {
  aggregateTestStatus,
  aggregateUnitTests,
  mapAttemptStatusToUnitState,
} from '@/components/orchestration/orchestration_tab';
import type { SnapshotTestCase, SnapshotUnit, TestCaseStatus } from '@/types/orchestration';

function makeCase(status: string, fullTitle = 'suite > test'): SnapshotTestCase {
  return {
    title: fullTitle,
    full_title: fullTitle,
    status: status as TestCaseStatus,
  };
}

function makeUnit(testCases: SnapshotTestCase[]): SnapshotUnit {
  return {
    id: 'unit-1',
    dispatch_seq: 0,
    spec_path: 'specs/sample.spec.ts',
    state: 'completed_pass',
    lease_count: 1,
    fail_count: 0,
    outcome_set_at: '2026-12-09T00:00:00Z',
    current_lease: null,
    attempts: [
      {
        id: 'attempt-1',
        lease_id: 'lease-1',
        spec_path: 'specs/sample.spec.ts',
        status: 'passed',
        actual_duration_ms: 100,
        error_message: null,
        reported_at: '2026-12-09T00:00:00Z',
        late_report: false,
        expired: false,
        created_at: '2026-12-09T00:00:00Z',
        gh_job_name: 'shard-1',
        gh_job_id: 'job-1',
        test_cases: testCases,
      },
    ],
  };
}

describe('aggregateTestStatus (SEC-11512 parity)', () => {
  it('preserves explicit flaky status even on a single entry', () => {
    expect(aggregateTestStatus([makeCase('flaky')])).toBe('flaky');
  });

  it('returns flaky when passed is combined with failed, timedOut, or interrupted', () => {
    expect(aggregateTestStatus([makeCase('failed'), makeCase('passed')])).toBe('flaky');
    expect(aggregateTestStatus([makeCase('timedOut'), makeCase('passed')])).toBe('flaky');
    expect(aggregateTestStatus([makeCase('interrupted'), makeCase('passed')])).toBe('flaky');
  });

  it('treats unknown statuses as fail-closed', () => {
    expect(aggregateTestStatus([makeCase('passed'), makeCase('crashed')])).toBe('flaky');
    expect(aggregateTestStatus([makeCase('skipped'), makeCase('crashed')])).toBe('failed');
    expect(aggregateTestStatus([makeCase('crashed')])).toBe('failed');
  });

  it('treats pending and empty status as skipped', () => {
    expect(aggregateTestStatus([makeCase('pending')])).toBe('skipped');
    expect(aggregateTestStatus([makeCase('')])).toBe('skipped');
    expect(aggregateTestStatus([makeCase('skipped'), makeCase('pending')])).toBe('skipped');
  });
});

describe('aggregateUnitTests', () => {
  it('ignores entries with missing or whitespace-only full_title', () => {
    const out = aggregateUnitTests(
      makeUnit([
        makeCase('failed', ''),
        makeCase('failed', '   '),
        makeCase('passed', 'valid title'),
      ]),
    );

    expect(Array.from(out.entries())).toEqual([['valid title', 'passed']]);
  });
});

describe('mapAttemptStatusToUnitState', () => {
  it('maps pending and blank statuses to completed_skipped and fails closed on unknown', () => {
    expect(mapAttemptStatusToUnitState('pending')).toBe('completed_skipped');
    expect(mapAttemptStatusToUnitState('')).toBe('completed_skipped');
    expect(mapAttemptStatusToUnitState(null)).toBe('completed_skipped');
    expect(mapAttemptStatusToUnitState('crashed')).toBe('completed_fail');
  });
});
