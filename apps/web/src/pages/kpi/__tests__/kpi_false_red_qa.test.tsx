import { fireEvent, screen, waitFor } from '@testing-library/react';
import type * as React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { KpiFalseRedResponse } from '@/schemas/kpi';
import { renderFullAppAt } from '@/test_utils/router';

vi.mock('@/contexts/auth_context', () => ({
  AuthProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useAuth: () => ({ user: null, isLoading: false, login: vi.fn(), logout: vi.fn() }),
}));

vi.mock('@/contexts/websocket_context', () => ({
  WebSocketProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useWebSocketStatus: () => ({ status: 'disconnected', reconnect: vi.fn() }),
  useWebSocketSubscribe: () => {},
  useOrchestrationSubscription: () => {},
}));

vi.mock('@/services/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/api')>();
  return {
    ...actual,
    useClientConfig: () => ({ data: { html_view_enabled: true, search_min_length: 2 } }),
    useServerInfo: () => ({ data: { version: 'test', commit: 'abc', build_time: 'now' } }),
    useReportRepositories: () => ({ data: { repositories: [] } }),
    useBranchFilters: () => ({ data: { options: [] } }),
    useGroupedReports: () => ({
      data: { total: 0, limit: 50, offset: 0, notices: [], groups: [] },
      isLoading: false,
      error: null,
    }),
    useIndividualReports: () => ({ data: undefined, isLoading: false, error: null }),
    useReportDetail: () => ({ data: undefined, isLoading: false, error: null }),
    useReportSuites: () => ({ data: { suites: [], reports: [] }, isLoading: false, error: null }),
  };
});

const useKpiFalseRedMock = vi.fn();

vi.mock('@/services/kpi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/kpi')>();
  return {
    ...actual,
    useKpiFalseRed: (...args: unknown[]) => useKpiFalseRedMock(...args),
  };
});

function makeFalseRedFixture(): KpiFalseRedResponse {
  return {
    filters: {
      app: '',
      repo: '',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'recent',
      window_days: 30,
      from: '2026-11-02T00:00:00Z',
      to: '2026-12-02T10:00:00Z',
    },
    notices: [],
    computed_at: '2026-12-02T10:00:00Z',
    sample_size: 28,
    window_days: 30,
    cause_filter: '',
    settled_after_hours: 24,
    unsettled_red_lanes: 0,
    is_lower_bound: true,
    rate_qualifier: 'at least',
    lane_coverage: {
      total_lanes: 1,
      orchestrated_lanes: 0,
      upload_only_lanes: 1,
      strict_supported_lanes: 0,
      total_runs: 28,
      orchestrated_runs: 0,
      upload_only_runs: 28,
      covered_lanes: ['desktop-pr'],
      upload_only_lane_names: ['desktop-pr'],
      notes: [],
    },
    hero: {
      false_red_rate: 3.6,
      grade: {
        status: 'on_track',
        label: 'On track',
        value: 3.6,
        target: 5,
        direction: 'lte',
        gap_text: 'Within target',
      },
      settled_red_lanes: 28,
      settled_false_red_lanes: 1,
      unsettled_red_lanes: 0,
      still_red_lanes: 23,
      prior_false_red_rate: null,
      comparison_text: 'Too few samples to compare',
      direction_label: 'unknown',
      target_label: 'Proposed target',
      definition:
        'Share of settled (>24h) red PR E2E lanes that went green on rerun of the same commit (lower bound).',
    },
    by_repo: [],
    reason_mix: {
      went_green_on_rerun: 1,
      failing_elsewhere: 0,
      other: 27,
      total: 28,
    },
    attribution: [
      {
        cause: 'flaky_rerun',
        reason: 'went_green_on_rerun',
        label: 'Flaky rerun',
        description: 'Passed on rerun with the same commit',
        count: 1,
        share: 3.6,
        reports_href: '/reports?event=pr&status=failed&cause=flaky_rerun',
      },
    ],
    false_reds: {
      items: [
        {
          report_group_id: 'rg-1',
          repository: 'mattermost/desktop',
          app: 'desktop',
          lane: 'desktop-pr',
          platform: null,
          branch: 'pr-1',
          commit_sha: 'abcdef123456',
          gh_pr_number: 101,
          gh_run_id: '701',
          gh_run_attempt: '1',
          framework: 'playwright',
          has_orchestration: false,
          orch_status: null,
          created_at: '2026-12-01T10:00:00Z',
          age_seconds: 86_400,
          settled: true,
          still_red: false,
          went_green_on_rerun: true,
          failing_on_main: false,
          other_prs_count: 0,
          all_signatures_failing_elsewhere: false,
          failed_signature_count: 1,
          tests_failed: 1,
          reason: 'went_green_on_rerun',
          cause: 'flaky_rerun',
          run_url: '/reports/desktop/pr-1/abcdef1/desktop-pr',
          flaky_tests: [],
        },
      ],
      total_count: 1,
      has_next: true,
      next_cursor: 'stale-cursor',
      prev_cursor: null,
    },
    tests_behind_false_reds: [],
  };
}

describe('KpiFalseRedPage QA fixes', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    useKpiFalseRedMock.mockReturnValue({
      data: makeFalseRedFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
  });

  it('hides KPIs breadcrumb (R1), hides filter toolbar with Clear scope (D6), removes unknown/lower-bound jargon (F1/F2), and disables Next on last page (C5)', async () => {
    const { router, unmount } = await renderFullAppAt(
      '/kpi/false-red?repo=mattermost/desktop&window=30d',
    );
    expect(await screen.findByRole('heading', { name: 'PR false-red rate' })).toBeInTheDocument();

    // R1: no KPIs breadcrumb
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).toBeNull();

    // D6: no repo/platform/lane filter controls; inline scope indicator with Clear scope
    expect(screen.queryByRole('group', { name: 'Repository filter' })).toBeNull();
    expect(screen.queryByLabelText('Filter by platform')).toBeNull();
    expect(screen.queryByLabelText('Filter by lane')).toBeNull();
    expect(screen.getByText(/Scoped to Desktop/)).toBeInTheDocument();

    // F1 & F2: no stray "unknown" and no "at least lower bound" jargon
    expect(screen.getByText('Too few samples to compare')).toBeInTheDocument();
    expect(screen.queryByText(/unknown/i)).toBeNull();
    expect(screen.queryByText(/lower bound/i)).toBeNull();
    expect(screen.getAllByText(/Minimum estimate/i).length).toBeGreaterThanOrEqual(1);

    // C5: Previous disabled on page 1 and Next disabled when all 1 of 1 items are shown
    expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled();

    // Clear scope clears repo param
    fireEvent.click(screen.getByRole('button', { name: 'Clear scope' }));
    await waitFor(() => {
      expect(router.state.location.search).not.toHaveProperty('repo');
    });

    unmount();
  });
});
