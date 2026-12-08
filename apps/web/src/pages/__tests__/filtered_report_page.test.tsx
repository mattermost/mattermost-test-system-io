/**
 * Component tests for `FilteredReportPage`.
 *
 * Mocks the React Query hooks the page consumes (`useConsolidatedResults`,
 * `useOrchestrationRun`, etc.) to drive the states the page can land in:
 * report-only, orchestration-only, both-empty (404-style), and explicit
 * `?tab=dispatch` URL override.
 *
 * The page reads URL params via `@tanstack/react-router`, so each render is
 * wrapped in a memory-backed TanStack Router at `/reports/$repo/$branch/$commit/$name`.
 */

import { fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import type { ConsolidatedResultsResponse, ReportDetail, TestSuiteListResponse } from '@/types';
import type { RunSnapshot } from '@/types/orchestration';
import { renderWithTestRouter } from '@/test_utils/router';

const useConsolidatedResultsMock = vi.fn();
const useReportDetailMock = vi.fn();
const useReportSuitesMock = vi.fn();
const useOrchestrationRunMock = vi.fn();
const useOrchestrationRunsMock = vi.fn();
const fetchReportDetailMock = vi.fn();
const fetchReportSuitesMock = vi.fn();
const globalOrchestrationListeners = new Set<(event: unknown) => void>();

vi.mock('@/services/websocket', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/websocket')>();
  return {
    ...actual,
    onGlobalOrchestrationEvent: (listener: (event: unknown) => void) => {
      globalOrchestrationListeners.add(listener);
      return () => {
        globalOrchestrationListeners.delete(listener);
      };
    },
  };
});

vi.mock('@/services/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/api')>();
  return {
    ...actual,
    useConsolidatedResults: (...args: unknown[]) => useConsolidatedResultsMock(...args),
    useReportDetail: (...args: unknown[]) => useReportDetailMock(...args),
    useReportSuites: (...args: unknown[]) => useReportSuitesMock(...args),
    useOrchestrationRun: (...args: unknown[]) => useOrchestrationRunMock(...args),
    useOrchestrationRuns: (...args: unknown[]) => useOrchestrationRunsMock(...args),
    fetchReportDetail: (...args: unknown[]) => fetchReportDetailMock(...args),
    fetchReportSuites: (...args: unknown[]) => fetchReportSuitesMock(...args),
    useClientConfig: () => ({ data: { search_min_length: 2 } }),
  };
});

vi.mock('@tanstack/react-query', async () => {
  const actual =
    await vi.importActual<typeof import('@tanstack/react-query')>('@tanstack/react-query');
  return {
    ...actual,
    useQueries: () => [],
  };
});

import { FilteredReportPage } from '../filtered_report_page';

function emptyConsolidated(): ConsolidatedResultsResponse {
  return {
    filters: {
      repository: 'mattermost/mattermost',
      target_name: 'playwright-e2e',
      commit_sha: 'abcdef0123456789abcdef0123456789abcdef01',
      tool_name: 'playwright',
    },
    overall_status: 'unknown',
    total_specs: 0,
    passed: 0,
    failed: 0,
    skipped: 0,
    flaky: 0,
    contributing_reports: [],
    latest_commit_sha: 'abcdef0123456789abcdef0123456789abcdef01',
    latest_run_attempt: 1,
    available_run_attempts: [1],
    specs: [],
  };
}

function populatedConsolidated(): ConsolidatedResultsResponse {
  return {
    ...emptyConsolidated(),
    overall_status: 'passed',
    total_specs: 5,
    passed: 5,
    contributing_reports: ['rep-1'],
    specs: [],
  };
}

function reportDetail(): ReportDetail {
  return {
    id: 'rep-1',
    short_id: 'rep1',
    name: 'playwright-e2e',
    framework: 'playwright',
    status: 'completed',
    repository: 'mattermost/mattermost',
    branch: 'main',
    commit: 'abcdef0123456789abcdef0123456789abcdef01',
    gh_run_id: '12345',
    gh_run_attempt: '1',
    created_at: '2026-04-25T10:00:00Z',
    reports: [],
  } as unknown as ReportDetail;
}

function emptySuites(): TestSuiteListResponse {
  return { suites: [], reports: [] } as unknown as TestSuiteListResponse;
}

function orchestrationSnapshot(): RunSnapshot {
  return {
    repository: 'mattermost/mattermost',
    commit_sha: 'abcdef0123456789abcdef0123456789abcdef01',
    gh_run_id: '12345',
    name: 'playwright-e2e',
    gh_run_attempt: '1',
    status: 'in_progress',
    total_units: 4,
    started_at: '2026-04-25T10:00:00Z',
    last_activity_at: '2026-04-25T10:00:00Z',
    idle_timeout_ms: 600000,
    counts: {
      pending: 4,
      leased: 0,
      completed_pass: 0,
      completed_fail: 0,
      completed_skipped: 0,
      abandoned: 0,
    },
  };
}

interface RenderOptions {
  search?: string;
}

async function renderPage({ search = '' }: RenderOptions = {}) {
  const initialEntry = `/reports/mattermost%2Fmattermost/main/abcdef0123456789abcdef0123456789abcdef01/playwright-e2e${search}`;
  return renderWithTestRouter(<FilteredReportPage />, {
    initialEntry,
    routePath: '/reports/$repo/$branch/$commit/$name',
  });
}

describe('FilteredReportPage', () => {
  beforeEach(() => {
    useConsolidatedResultsMock.mockReset();
    useReportDetailMock.mockReset();
    useReportSuitesMock.mockReset();
    useOrchestrationRunMock.mockReset();
    useOrchestrationRunsMock.mockReset();
    fetchReportDetailMock.mockReset();
    fetchReportSuitesMock.mockReset();
    globalOrchestrationListeners.clear();

    useReportDetailMock.mockReturnValue({ data: undefined });
    useReportSuitesMock.mockReturnValue({ data: emptySuites(), isLoading: false });
    useOrchestrationRunsMock.mockReturnValue({ data: undefined, refetch: vi.fn() });
  });

  it('hides tabs by default and renders the combine body when the report group has data', async () => {
    useConsolidatedResultsMock.mockReturnValue({
      data: populatedConsolidated(),
      isLoading: false,
      error: null,
    });
    useReportDetailMock.mockReturnValue({ data: reportDetail() });
    useOrchestrationRunMock.mockReturnValue({ data: null });

    await renderPage();

    expect(screen.queryByRole('tab', { name: /Combine/i })).toBeNull();
    expect(screen.queryByRole('tab', { name: /Dispatch/i })).toBeNull();
    expect(screen.queryByRole('tab', { name: /Reports/i })).toBeNull();
  });

  it('hides tabs by default when only the orchestration run has data', async () => {
    useConsolidatedResultsMock.mockReturnValue({
      data: emptyConsolidated(),
      isLoading: false,
      error: null,
    });
    useOrchestrationRunMock.mockReturnValue({ data: orchestrationSnapshot() });

    await renderPage();

    expect(screen.queryByRole('tab', { name: /Combine/i })).toBeNull();
    expect(screen.queryByRole('tab', { name: /Dispatch/i })).toBeNull();
  });

  it('shows tabs when ?compare=1 is set, with combine selected by default', async () => {
    useConsolidatedResultsMock.mockReturnValue({
      data: populatedConsolidated(),
      isLoading: false,
      error: null,
    });
    useReportDetailMock.mockReturnValue({ data: reportDetail() });
    useOrchestrationRunMock.mockReturnValue({ data: orchestrationSnapshot() });

    await renderPage({ search: '?compare=1' });

    const combineTab = screen.getByRole('tab', { name: /Combine/i });
    const dispatchTab = screen.getByRole('tab', { name: /Dispatch/i });
    const reportsTab = screen.getByRole('tab', { name: /Reports/i });
    expect(combineTab).toBeInTheDocument();
    expect(dispatchTab).toBeInTheDocument();
    expect(reportsTab).toBeInTheDocument();
    expect(combineTab.getAttribute('aria-selected')).toBe('true');
    expect(dispatchTab.getAttribute('aria-selected')).toBe('false');
    expect(reportsTab.getAttribute('aria-selected')).toBe('false');
  });

  it('renders the empty state when neither source has data', async () => {
    useConsolidatedResultsMock.mockReturnValue({
      data: emptyConsolidated(),
      isLoading: false,
      error: null,
    });
    useOrchestrationRunMock.mockReturnValue({ data: null });

    await renderPage();

    expect(screen.getByText('No matching reports')).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: /Combine/i })).toBeNull();
    expect(screen.queryByRole('tab', { name: /Dispatch/i })).toBeNull();
    expect(screen.queryByRole('tab', { name: /Reports/i })).toBeNull();
  });

  it('honours ?tab=dispatch in the URL and reveals the tabs implicitly', async () => {
    useConsolidatedResultsMock.mockReturnValue({
      data: populatedConsolidated(),
      isLoading: false,
      error: null,
    });
    useReportDetailMock.mockReturnValue({ data: reportDetail() });
    useOrchestrationRunMock.mockReturnValue({ data: orchestrationSnapshot() });

    await renderPage({ search: '?tab=dispatch' });

    const dispatchTab = screen.getByRole('tab', { name: /Dispatch/i });
    expect(dispatchTab.getAttribute('aria-selected')).toBe('true');
  });

  it('falls back to uploaded reports when a terminal orchestration run has zero units', async () => {
    useConsolidatedResultsMock.mockReturnValue({
      data: populatedConsolidated(),
      isLoading: false,
      error: null,
    });
    useReportDetailMock.mockReturnValue({ data: reportDetail() });
    useOrchestrationRunMock.mockReturnValue({
      data: {
        ...orchestrationSnapshot(),
        status: 'timed_out',
        total_units: 421,
        units: [],
      },
    });

    await renderPage();

    expect(screen.getAllByText('playwright-e2e').length).toBeGreaterThanOrEqual(2);
    expect(screen.queryByText(/No spec files dispatched/i)).toBeNull();
  });

  it('derives Failed verdict from uploaded results on completed zero-unit fallback and forwards gh_run_attempt', async () => {
    useConsolidatedResultsMock.mockReturnValue({
      data: {
        ...populatedConsolidated(),
        overall_status: 'failed',
        passed: 4,
        failed: 1,
        latest_run_attempt: 2,
        available_run_attempts: [1, 2],
      },
      isLoading: false,
      error: null,
    });
    useReportDetailMock.mockReturnValue({ data: reportDetail() });
    useOrchestrationRunMock.mockReturnValue({
      data: {
        ...orchestrationSnapshot(),
        status: 'completed',
        total_units: 0,
        units: [],
      },
    });

    await renderPage({ search: '?gh_run_id=45847818582&gh_run_attempt=2' });

    expect(useConsolidatedResultsMock).toHaveBeenCalledWith(
      'mattermost/mattermost',
      'main',
      'abcdef0123456789abcdef0123456789abcdef01',
      'playwright-e2e',
      2,
      undefined,
      '45847818582',
    );
    expect(screen.getByText('Failed')).toBeInTheDocument();
    expect(screen.queryByText('Passed')).toBeNull();

    // Clicking "Latest" clears both run_attempt and gh_run_attempt so attempt 2 is not re-applied.
    fireEvent.click(screen.getByRole('button', { name: 'Latest' }));
    await waitFor(() => {
      expect(useConsolidatedResultsMock).toHaveBeenLastCalledWith(
        'mattermost/mattermost',
        'main',
        'abcdef0123456789abcdef0123456789abcdef01',
        'playwright-e2e',
        undefined,
        undefined,
        '45847818582',
      );
    });
    // Orchestration follows the attempt the results show, not a hard-coded attempt 1.
    const lastOrchestrationAttempt = () =>
      useOrchestrationRunMock.mock.lastCall?.[0]?.gh_run_attempt;
    await waitFor(() => expect(lastOrchestrationAttempt()).toBe('2'));
    fireEvent.click(screen.getByRole('button', { name: '#1' }));
    await waitFor(() => expect(lastOrchestrationAttempt()).toBe('1'));
    fireEvent.click(screen.getByRole('button', { name: '#2' }));
    await waitFor(() => expect(lastOrchestrationAttempt()).toBe('2'));
  });

  it('preserves orchestration units and failure verdict when completed snapshot omits units array', async () => {
    useConsolidatedResultsMock.mockReturnValue({
      data: populatedConsolidated(),
      isLoading: false,
      error: null,
    });
    useReportDetailMock.mockReturnValue({ data: reportDetail() });
    useOrchestrationRunMock.mockReturnValue({
      data: {
        ...orchestrationSnapshot(),
        status: 'completed',
        total_units: 4,
        counts: {
          ...orchestrationSnapshot().counts,
          pending: 0,
          completed_pass: 3,
          completed_fail: 1,
        },
        units: undefined,
      },
    });

    const combine = await renderPage();
    expect(screen.getByText(/No spec files dispatched/i)).toBeInTheDocument();
    combine.unmount();

    await renderPage({ search: '?tab=reports' });
    expect(screen.getByText('Failed')).toBeInTheDocument();
    expect(screen.queryByText('Passed')).toBeNull();
  });

  it('disables useOrchestrationRun when report detail has no orchestration summary (prevents 404s)', async () => {
    useConsolidatedResultsMock.mockReturnValue({
      data: populatedConsolidated(),
      isLoading: false,
      error: null,
    });
    useReportDetailMock.mockReturnValue({ data: reportDetail() });
    useOrchestrationRunMock.mockReturnValue({ data: null });

    const nonOrch = await renderPage({ search: '?gh_run_id=12345&gh_run_attempt=1' });
    expect(useOrchestrationRunMock).toHaveBeenLastCalledWith(expect.anything(), {
      enabled: false,
    });
    nonOrch.unmount();

    useReportDetailMock.mockReturnValue({
      data: {
        ...reportDetail(),
        orchestration: { status: 'completed', total_units: 4 },
      },
    });
    await renderPage({ search: '?gh_run_id=12345&gh_run_attempt=1' });
    expect(useOrchestrationRunMock).toHaveBeenLastCalledWith(expect.anything(), {
      enabled: true,
    });
  });

  it('polls candidate runs and refreshes on matching orchestration WS events when opened with explicit gh_run_id and no reports yet', async () => {
    const refetchMock = vi.fn();
    useConsolidatedResultsMock.mockReturnValue({
      data: emptyConsolidated(),
      isLoading: false,
      error: null,
    });
    useOrchestrationRunsMock.mockReturnValue({ data: [], refetch: refetchMock });
    useOrchestrationRunMock.mockReturnValue({ data: null });

    await renderPage({ search: '?gh_run_id=99999' });

    expect(screen.getByText('No matching reports')).toBeInTheDocument();
    expect(useOrchestrationRunMock).toHaveBeenLastCalledWith(expect.anything(), {
      enabled: false,
    });

    // Non-matching WS event should not trigger refetch.
    for (const listener of globalOrchestrationListeners) {
      listener({
        type: 'orchestration.run.started',
        identity: {
          repository: 'mattermost/mattermost',
          commit_sha: 'abcdef0123456789abcdef0123456789abcdef01',
          gh_run_id: '11111',
          name: 'playwright-e2e',
        },
      });
    }
    expect(refetchMock).not.toHaveBeenCalled();

    // Matching WS event triggers immediate refetch.
    for (const listener of globalOrchestrationListeners) {
      listener({
        type: 'orchestration.run.started',
        identity: {
          repository: 'mattermost/mattermost',
          commit_sha: 'abcdef0123456789abcdef0123456789abcdef01',
          gh_run_id: '99999',
          name: 'playwright-e2e',
        },
      });
    }
    expect(refetchMock).toHaveBeenCalledTimes(1);

    // Bounded 5s polling also refreshes candidate runs when waiting for explicit gh_run_id.
    refetchMock.mockClear();
    vi.useFakeTimers();
    try {
      const { unmount } = await renderPage({ search: '?gh_run_id=99999' });
      vi.advanceTimersByTime(5000);
      expect(refetchMock).toHaveBeenCalledTimes(1);
      vi.advanceTimersByTime(5000 * 12);
      expect(refetchMock).toHaveBeenCalledTimes(12);
      unmount();
    } finally {
      vi.useRealTimers();
    }
  });
});
