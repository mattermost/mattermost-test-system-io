/**
 * Component tests for `TestCasesList` / `TestCaseRow` SEC-11512 status parity.
 */

import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { buildSpecRows, TestCasesList } from '@/components/orchestration/orchestration_tab';
import type {
  SnapshotAttempt,
  SnapshotTestCase,
  SnapshotUnit,
  TestCaseStatus,
} from '@/types/orchestration';

function makeCase(
  title: string,
  status: string,
  extra: Partial<SnapshotTestCase> = {},
): SnapshotTestCase {
  return {
    title,
    full_title: title,
    status: status as TestCaseStatus,
    ...extra,
  };
}

function makeAttempt(id: string, testCases: SnapshotTestCase[]): SnapshotAttempt {
  return {
    id,
    lease_id: `lease-${id}`,
    spec_path: 'specs/sample.spec.ts',
    status: 'passed',
    actual_duration_ms: 100,
    error_message: null,
    reported_at: '2026-12-09T00:00:00Z',
    late_report: false,
    expired: false,
    created_at: '2026-12-09T00:00:00Z',
    gh_job_name: 'shard-1',
    gh_job_id: `job-${id}`,
    test_cases: testCases,
  };
}

function makeUnit(attempts: SnapshotAttempt[]): SnapshotUnit {
  return {
    id: 'unit-1',
    dispatch_seq: 0,
    spec_path: 'specs/sample.spec.ts',
    state: 'completed_fail',
    lease_count: attempts.length,
    fail_count: 1,
    outcome_set_at: '2026-12-09T00:00:00Z',
    current_lease: null,
    attempts,
  };
}

describe('TestCasesList & TestCaseRow (SEC-11512 parity)', () => {
  it('renders pending, blank, and unknown statuses without crashing and shows error for unknown status', () => {
    const unit = makeUnit([
      makeAttempt('1', [
        makeCase('pending case', 'pending'),
        makeCase('empty status case', ''),
        makeCase('unknown case', 'crashed', { error_message: 'boom unknown' }),
      ]),
    ]);
    const [row] = buildSpecRows([unit]);
    const { container } = render(<TestCasesList row={row!} rowNumber={1} searchQuery="" />);

    expect(screen.getByText('pending case')).toBeInTheDocument();
    expect(screen.getByText('empty status case')).toBeInTheDocument();
    const unknownTitle = screen.getByText('unknown case');
    expect(unknownTitle).toBeInTheDocument();

    // Unknown status fails closed (red icon) and reveals error_message on expand.
    fireEvent.click(unknownTitle.closest('[role="button"]')!);
    expect(screen.getByText('boom unknown')).toBeInTheDocument();
    expect(container.querySelectorAll('svg.text-gray-400').length).toBeGreaterThanOrEqual(2);
  });

  it('uses aggregateTestStatus for [passed, failed] (flaky) and [failed, skipped] (failed)', () => {
    const unit = makeUnit([
      makeAttempt('1', [
        makeCase('passed then failed', 'passed'),
        makeCase('failed then skipped', 'failed'),
      ]),
      makeAttempt('2', [
        makeCase('passed then failed', 'failed'),
        makeCase('failed then skipped', 'skipped'),
      ]),
    ]);
    const [row] = buildSpecRows([unit]);
    const { container } = render(<TestCasesList row={row!} rowNumber={1} searchQuery="" />);

    expect(screen.getByText('passed then failed')).toBeInTheDocument();
    expect(screen.getByText('failed then skipped')).toBeInTheDocument();
    // Yellow AlertTriangle for [passed, failed] (flaky) and red XCircle for [failed, skipped] (failed).
    expect(container.querySelectorAll('svg.text-yellow-500')).toHaveLength(1);
    expect(container.querySelectorAll('svg.text-red-500')).toHaveLength(1);
  });

  it('omits blank and whitespace-only full_title entries', () => {
    const unit = makeUnit([
      makeAttempt('1', [
        makeCase('blank title', 'failed', { full_title: '' }),
        makeCase('space title', 'failed', { full_title: '   ' }),
        makeCase('real title', 'passed'),
      ]),
    ]);
    const [row] = buildSpecRows([unit]);
    render(<TestCasesList row={row!} rowNumber={1} searchQuery="" />);

    expect(screen.queryByText('blank title')).not.toBeInTheDocument();
    expect(screen.queryByText('space title')).not.toBeInTheDocument();
    expect(screen.getByText('real title')).toBeInTheDocument();
  });
});
